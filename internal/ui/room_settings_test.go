// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"sync"
	"testing"

	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/matrix"
	"crychic/internal/mxrich"
	"crychic/internal/state"
)

func TestRoomDetailsBannerKeepsDrafts(t *testing.T) {
	const room = id.RoomID("!banner:example.org")
	const banner = id.ContentURIString("mxc://example.org/banner")
	a, app := newDetailsNavTestApp(t, &state.Room{ID: room, Name: "Room"})
	a.matrix = matrix.NewLocalService(a.store)
	t.Cleanup(func() { a.matrix = nil })
	a.roomSettingsHooks = &roomSettingsTestHooks{
		caps: func(id.RoomID) matrix.RoomSettingsCaps {
			return matrix.RoomSettingsCaps{CanEditBanner: true, CanEditName: true, CanEditTopic: true}
		},
		setRoomBanner:   func(id.RoomID, core.File) (id.ContentURIString, error) { return banner, nil },
		clearRoomBanner: func(id.RoomID) error { return nil },
	}
	app.PickFiles = func(nsgotest.FilePick) []core.File {
		return []core.File{{Path: "banner.png", Name: "banner.png", MIME: "image/png"}}
	}
	a.showRoomDetails(a.rootCx, room, detailsPageEdit, &matrix.RoomDetails{ID: room, Name: "Room", Topic: "Topic"})
	app.Settle()
	const name = "role:dialog Details >> role:textbox >> nth=0"
	const topic = "role:dialog Details >> role:textbox >> nth=1"
	app.Type(name, " draft")
	app.Type(topic, " draft")
	app.Settle()
	page := app.Find("id:details-page-edit").ID
	checkDrafts := func(wantTopic string) {
		t.Helper()
		current, nameDraft, topicDraft := app.Find("id:details-page-edit").ID, app.Find(name).Text, app.Find(topic).Text
		if current != page || nameDraft != "Room draft" || topicDraft != wantTopic {
			t.Fatalf("edit page %v -> %v, name %q, topic %q", page, current, nameDraft, topicDraft)
		}
	}
	checkDrafts("Topic draft")
	app.Press("label:Change banner")
	waitUntil(t, app, "banner set", func() bool { return app.Exists("label:Remove banner") })
	checkDrafts("Topic draft")
	app.Back()
	app.Settle()
	app.Press("id:profile-banner")
	app.Settle()
	if target := a.profileLightbox.Get(); target == nil || target.MXC != banner {
		t.Fatalf("banner preview = %+v", target)
	}
	app.Key("escape")
	app.Settle()
	app.Press("id:profile-edit-button")
	app.Settle()
	page = app.Find("id:details-page-edit").ID
	app.Type(topic, " 2")
	app.Settle()
	checkDrafts("Topic draft 2")
	app.Press("label:Remove banner")
	waitUntil(t, app, "banner removed", func() bool { return app.Exists("label:Change banner") && !app.Exists("label:Remove banner") })
	checkDrafts("Topic draft 2")
	app.Back()
	app.Settle()
	app.Press("id:profile-banner")
	app.Settle()
	if a.profileLightbox.Get() != nil {
		t.Fatal("cleared banner still opens the image viewer")
	}
}

func TestRoomDetailsJoinRuleUpdatesSummary(t *testing.T) {
	const room = id.RoomID("!access:example.org")
	a, app := newDetailsNavTestApp(t, &state.Room{ID: room, Name: "Room"})
	a.matrix = matrix.NewLocalService(a.store)
	t.Cleanup(func() { a.matrix = nil })
	a.roomSettingsHooks = &roomSettingsTestHooks{
		caps:        func(id.RoomID) matrix.RoomSettingsCaps { return matrix.RoomSettingsCaps{CanEditJoinRule: true} },
		setJoinRule: func(id.RoomID, event.JoinRule) error { return nil },
	}
	details := &matrix.RoomDetails{ID: room, Name: "Room", JoinRule: event.JoinRuleInvite}
	a.showRoomDetails(a.rootCx, room, detailsPageMain, details)
	app.Settle()
	app.Find("id:details-page-main >> text:Invite only")
	page := app.Find("id:room-details-scroll").ID
	app.Press("role:dialog >> text:Access & Privacy")
	app.Settle()
	app.Press(`role:dialog >> text:"Public"`)
	waitUntil(t, app, "public join rule saved", func() bool { return details.JoinRule == event.JoinRulePublic })
	app.Back()
	app.Settle()
	if app.Find("id:room-details-scroll").ID != page {
		t.Fatal("changing access remounted the main page")
	}
	app.Find("id:details-page-main >> text:Public (anyone can join)")
}

func TestRoomDetailsNameAndTopicSaveInPlaceWithoutFooterButton(t *testing.T) {
	const room = id.RoomID("!room:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@alice:example.org"
		s.Account.DisplayName = "Alice"
		s.Account.SyncStatus = "ok"
		s.Rooms[room] = &state.Room{
			ID:    room,
			Name:  "Old Name",
			Abbr:  "ON",
			Topic: "Old Topic",
		}
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	var mu sync.Mutex
	var savedNames []string
	var savedTopics []string
	a.roomSettingsHooks = &roomSettingsTestHooks{
		caps: func(id.RoomID) matrix.RoomSettingsCaps {
			return matrix.RoomSettingsCaps{CanEditName: true, CanEditTopic: true}
		},
		setRoomName: func(_ context.Context, roomID id.RoomID, name string) error {
			mu.Lock()
			savedNames = append(savedNames, name)
			mu.Unlock()
			st.WithLock(func(s *state.Store) {
				s.Rooms[roomID].Name = name
				s.Rooms[roomID].Abbr = state.AbbrFor(name)
			})
			a.NotifyStateChanged()
			return nil
		},
		setRoomTopic: func(_ context.Context, roomID id.RoomID, topic mxrich.Draft) error {
			md := topic.MarkdownText()
			mu.Lock()
			savedTopics = append(savedTopics, md)
			mu.Unlock()
			st.WithLock(func(s *state.Store) {
				s.Rooms[roomID].Topic = md
			})
			a.NotifyStateChanged()
			return nil
		},
	}

	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 700))
	app.Advance(0)

	a.postToRoot(func(*core.Scope) {
		a.detailsData.Set(&matrix.RoomDetails{
			ID:    room,
			Name:  "Old Name",
			Abbr:  "ON",
			Topic: "Old Topic",
		})
		a.detailsRoom.Set(room)
	})
	app.Settle()

	// No global footer "Save Changes" button text should be present.
	if got := app.Query("role:dialog Details >> text:Save Changes"); len(got) != 0 {
		t.Fatalf("expected no footer Save Changes button, found %d", len(got))
	}
	// Neither inline save button is shown before editing.
	if len(app.Query("id:room-settings-save-name")) != 0 || len(app.Query("id:room-settings-save-topic")) != 0 {
		t.Fatalf("expected inline save buttons hidden before edits")
	}

	// Name and Topic are edited on their own page, behind the header's Edit button.
	app.Find("role:dialog Details >> text:Old Topic")
	if app.Exists("role:dialog Details >> text:Room Name") {
		t.Fatal("expected no Name/Topic edit fields on the main details page")
	}
	app.Press("role:dialog Details >> label:Edit Room")
	app.Settle()

	// Edit both Name and Topic drafts (Type appends to existing input value).
	app.Type("role:dialog Details >> role:textbox >> nth=0", " 2")
	app.Type("role:dialog Details >> role:textbox >> nth=1", " 2")
	app.Settle()

	if len(app.Query("id:room-settings-save-name")) != 1 || len(app.Query("id:room-settings-save-topic")) != 1 {
		t.Fatalf("expected both inline save buttons visible after edits")
	}

	// Saving Name updates the room name in place without clobbering the unsaved Topic draft.
	app.Press("id:room-settings-save-name")
	waitUntil(t, app, "room name saved", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(savedNames) == 1 && len(app.Query("id:room-settings-save-name")) == 0
	})
	if len(app.Query("id:room-settings-save-topic")) != 1 {
		t.Fatalf("saving Name unexpectedly cleared Topic inline save button / draft")
	}
	if topicBox := app.Find("role:dialog Details >> role:textbox >> nth=1"); topicBox.Text != "Old Topic 2" {
		t.Fatalf("topic draft after saving name = %q, want %q", topicBox.Text, "Old Topic 2")
	}

	// Now save Topic independently.
	app.Press("id:room-settings-save-topic")
	waitUntil(t, app, "room topic saved", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(savedTopics) == 1 && len(app.Query("id:room-settings-save-topic")) == 0
	})
	mu.Lock()
	if savedNames[0] != "Old Name 2" || savedTopics[0] != "Old Topic 2" {
		t.Fatalf("saved = (%v, %v), want ([Old Name 2], [Old Topic 2])", savedNames, savedTopics)
	}
	mu.Unlock()

	// The header shows the saved name and topic.
	app.Press("role:dialog Details >> label:Back")
	app.Settle()
	// The collapsed header repeats the name, hidden until scrolled.
	if len(app.Query("role:dialog Details >> text:Old Name 2")) == 0 {
		t.Fatal("expected the header to show the saved name")
	}
	app.Find("role:dialog Details >> text:Old Topic 2")
}

func TestOneToOneDMHidesRoomEditWhileGroupDMAllowsIt(t *testing.T) {
	const dmRoom = id.RoomID("!dm:example.org")
	const groupDMRoom = id.RoomID("!groupdm:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@alice:example.org"
		s.Account.DisplayName = "Alice"
		s.Account.SyncStatus = "ok"
		s.Rooms[dmRoom] = &state.Room{
			ID:          dmRoom,
			Name:        "Bob",
			Abbr:        "B",
			DMUserID:    "@bob:example.org",
			MemberCount: 2,
		}
		s.Rooms[groupDMRoom] = &state.Room{
			ID:          groupDMRoom,
			Name:        "Bob, Carol",
			Abbr:        "BC",
			DMUserID:    "@bob:example.org",
			MemberCount: 3,
		}
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.roomSettingsHooks = &roomSettingsTestHooks{
		caps: func(id.RoomID) matrix.RoomSettingsCaps {
			return matrix.RoomSettingsCaps{
				CanEditAvatar:   true,
				CanEditName:     true,
				CanEditTopic:    true,
				CanEditJoinRule: true,
			}
		},
	}

	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 700))
	app.Advance(0)

	// 1-to-1 DM hides the Edit Room entry even when power levels allow editing.
	a.postToRoot(func(*core.Scope) {
		a.detailsData.Set(&matrix.RoomDetails{
			ID:            dmRoom,
			Name:          "Bob",
			Abbr:          "B",
			DMUserID:      "@bob:example.org",
			JoinedMembers: 2,
		})
		a.detailsRoom.Set(dmRoom)
	})
	app.Settle()

	if got := app.Query("role:dialog Details >> label:Edit Room"); len(got) != 0 {
		t.Fatalf("expected 1-to-1 DM to hide Edit Room button, found %d", len(got))
	}
	// Non-identity room settings (Access & Privacy) remain accessible.
	app.Find("role:dialog Details >> text:Access & Privacy")

	// Group DM (> 2 members) keeps the Edit Room entry.
	a.postToRoot(func(*core.Scope) {
		a.detailsData.Set(&matrix.RoomDetails{
			ID:            groupDMRoom,
			Name:          "Bob, Carol",
			Abbr:          "BC",
			DMUserID:      "@bob:example.org",
			JoinedMembers: 3,
		})
		a.detailsRoom.Set(groupDMRoom)
	})
	app.Settle()

	app.Find("role:dialog Details >> label:Edit Room")
	app.Press("role:dialog Details >> label:Edit Room")
	app.Settle()
	app.Find("role:dialog Details >> text:Avatar")
	app.Find("role:dialog Details >> text:Name")
	app.Find("role:dialog Details >> text:Topic")
}

func TestRoomDetailsGuestAccessToggle(t *testing.T) {
	const room = id.RoomID("!guest-toggle:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@alice:example.org"
		s.Account.DisplayName = "Alice"
		s.Account.SyncStatus = "ok"
		s.Rooms[room] = &state.Room{ID: room, Name: "Lobby", Abbr: "L"}
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	var mu sync.Mutex
	var saved []event.GuestAccess
	a.roomSettingsHooks = &roomSettingsTestHooks{
		caps: func(id.RoomID) matrix.RoomSettingsCaps {
			return matrix.RoomSettingsCaps{CanEditGuestAccess: true}
		},
		getGuestAccess: func(id.RoomID) event.GuestAccess {
			return event.GuestAccessForbidden
		},
		setGuestAccess: func(_ context.Context, _ id.RoomID, access event.GuestAccess) error {
			mu.Lock()
			saved = append(saved, access)
			mu.Unlock()
			return nil
		},
	}

	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 700))
	app.Advance(0)

	a.postToRoot(func(*core.Scope) {
		a.detailsData.Set(&matrix.RoomDetails{
			ID:          room,
			Name:        "Lobby",
			Abbr:        "L",
			GuestAccess: event.GuestAccessForbidden,
		})
		a.detailsRoom.Set(room)
	})
	app.Settle()

	app.Press("role:dialog Details >> text:Access & Privacy")
	app.Settle()

	app.Find("id:room-settings-guest-access")
	app.Press("id:room-settings-guest-access >> text:Allowed")
	waitUntil(t, app, "guest access allowed", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(saved) == 1 && saved[0] == event.GuestAccessCanJoin
	})

	app.Press("id:room-settings-guest-access >> text:Not allowed")
	waitUntil(t, app, "guest access forbidden", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(saved) == 2 && saved[1] == event.GuestAccessForbidden
	})
}

func TestRoomDetailsRichTopicMSC3765(t *testing.T) {
	// Verify MSC3765 heading and list flattening produces plain paragraphs.
	doc := normalizeTopicDocument(textview.ParseHTML(`<h1>Big</h1><ul><li>One</li><li>Two</li></ul><p>All about <b>pizza</b> | <a href="https://recipes.pizza.net">Recipes</a></p>`))
	for _, blk := range doc.Blocks {
		switch blk.(type) {
		case textview.Heading, textview.List:
			t.Fatalf("expected heading/list to be flattened, got %T", blk)
		}
	}

	room := id.RoomID("!richtopic:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@alice:example.org"
		s.Account.DisplayName = "Alice"
		s.Account.SyncStatus = "ok"
		s.Rooms[room] = &state.Room{
			ID:        room,
			Name:      "Pizza",
			Abbr:      "P",
			Topic:     "All about **pizza** | [Recipes](https://recipes.pizza.net)",
			TopicHTML: `All about <b>pizza</b> | <a href="https://recipes.pizza.net">Recipes</a>`,
		}
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.SetInitialRoom(room)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 700))
	app.Advance(0)

	// Chat header subtitle strips HTML instead of showing raw Markdown.
	app.Find("text:All about pizza | Recipes")

	a.postToRoot(func(*core.Scope) {
		a.detailsData.Set(&matrix.RoomDetails{
			ID:        room,
			Name:      "Pizza",
			Abbr:      "P",
			Topic:     "All about **pizza** | [Recipes](https://recipes.pizza.net)",
			TopicHTML: `All about <b>pizza</b> | <a href="https://recipes.pizza.net">Recipes</a>`,
		})
		a.detailsRoom.Set(room)
	})
	app.Settle()

	app.Find("id:details-topic")
	app.Find("role:dialog Details >> text:Recipes")
}

func TestRoomSettingsMultilineTopicEditAndClear(t *testing.T) {
	room := id.RoomID("!multiline:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@alice:example.org"
		s.Account.DisplayName = "Alice"
		s.Account.SyncStatus = "ok"
		s.Rooms[room] = &state.Room{ID: room, Name: "Lounge", Abbr: "L", Topic: "Line 1"}
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	var mu sync.Mutex
	var savedTopics []string
	a.roomSettingsHooks = &roomSettingsTestHooks{
		caps: func(id.RoomID) matrix.RoomSettingsCaps {
			return matrix.RoomSettingsCaps{CanEditTopic: true}
		},
		setRoomTopic: func(_ context.Context, _ id.RoomID, topic mxrich.Draft) error {
			mu.Lock()
			savedTopics = append(savedTopics, topic.MarkdownText())
			mu.Unlock()
			preview := matrix.RoomTopicFromInput(topic)
			st.WithLock(func(s *state.Store) {
				if r := s.Rooms[room]; r != nil {
					r.Topic = preview.Plain
					r.TopicHTML = preview.HTML
				}
			})
			return nil
		},
	}

	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 700))
	app.Advance(0)

	a.postToRoot(func(*core.Scope) {
		a.detailsData.Set(&matrix.RoomDetails{ID: room, Name: "Lounge", Abbr: "L", Topic: "Line 1"})
		a.detailsRoom.Set(room)
	})
	app.Settle()

	app.Press("role:dialog Details >> label:Edit Room")
	app.Settle()

	app.Find("id:room-settings-topic-input")
	app.Type("id:room-settings-topic-input", "\nLine 2")
	app.Settle()

	app.Press("id:room-settings-save-topic")
	waitUntil(t, app, "multiline topic saved", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(savedTopics) == 1 && savedTopics[0] == "Line 1\nLine 2"
	})

	// Clear button clears the saved topic.
	app.Press("id:room-settings-clear-topic")
	waitUntil(t, app, "topic cleared", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(savedTopics) == 2 && savedTopics[1] == ""
	})
}

func TestPrivateMessageHeaderOpensUserCardWithManageRoomEntry(t *testing.T) {
	dm := id.RoomID("!dm:example.org")
	groupDM := id.RoomID("!groupdm:example.org")
	bob := id.UserID("@bob:example.org")

	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@alice:example.org"
		s.Account.DisplayName = "Alice"
		s.Account.SyncStatus = "ok"
		s.Rooms[dm] = &state.Room{ID: dm, Name: "Bob", Abbr: "B", DMUserID: bob, MemberCount: 2}
		s.Rooms[groupDM] = &state.Room{ID: groupDM, Name: "Bob & Carol", Abbr: "B", DMUserID: bob, MemberCount: 3}
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.SetInitialRoom(dm)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 700))
	app.Advance(0)

	// Clicking the header title in a 2-person DM opens the peer's user card.
	app.Press("label:User Details")
	app.Settle()
	if got := a.userDetailsID.Get(); got != bob {
		t.Fatalf("userDetailsID = %q, want %q", got, bob)
	}
	if got := a.detailsRoom.Get(); got != "" {
		t.Fatalf("detailsRoom = %q, want empty while user card is open", got)
	}

	// Populate user details (no matrix service in unit test) and verify the
	// "Manage room with <pill>" entry sits above Profile and opens Room Details.
	a.postToRoot(func(*core.Scope) {
		a.userDetailsData.Set(&matrix.UserDetails{
			UserID:      bob,
			RoomID:      dm,
			DisplayName: "Bob",
			Abbr:        "B",
			HasRoomRole: true,
		})
	})
	app.Settle()

	manageRow := app.Find("id:user-details-manage-dm-room")
	profileHeading := app.Find(`role:dialog "User Details" >> text:Profile`)
	if manageRow.WindowFrame().Origin.Y >= profileHeading.WindowFrame().Origin.Y {
		t.Fatalf("expected Manage room row (y=%.1f) above Profile (y=%.1f)", manageRow.WindowFrame().Origin.Y, profileHeading.WindowFrame().Origin.Y)
	}

	app.Press("id:user-details-manage-dm-room")
	app.Settle()
	if got := a.userDetailsID.Get(); got != "" {
		t.Fatalf("userDetailsID = %q, want empty after opening room details", got)
	}
	if got := a.detailsRoom.Get(); got != dm {
		t.Fatalf("detailsRoom = %q, want %q", got, dm)
	}

	// A room with 3 members (even if tagged in m.direct) opens Room Details directly.
	app.Key("escape")
	app.Settle()
	a.postToRoot(func(*core.Scope) {
		a.openRoom(groupDM)
	})
	app.Settle()
	app.Press("label:Room details")
	app.Settle()
	if got := a.userDetailsID.Get(); got != "" {
		t.Fatalf("3-member room should not open user card, got %q", got)
	}
	if got := a.detailsRoom.Get(); got != groupDM {
		t.Fatalf("detailsRoom = %q, want %q", got, groupDM)
	}
}

// Who Can Join shares a phone-width row between four segments; with large
// text each label must stay inside its own segment instead of overlapping.
func TestRoomDetailsJoinRuleLabelsStayInSegmentsOnNarrowLargeText(t *testing.T) {
	const room = id.RoomID("!narrow:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[room] = &state.Room{ID: room, Name: "Room"}
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(360, 760), nsgotest.Environment(core.Environment{Locale: "en-US", FontScale: 1.6}))
	app.Advance(0)
	a.roomSettingsHooks = &roomSettingsTestHooks{
		caps:        func(id.RoomID) matrix.RoomSettingsCaps { return matrix.RoomSettingsCaps{CanEditJoinRule: true} },
		setJoinRule: func(id.RoomID, event.JoinRule) error { return nil },
	}
	a.showRoomDetails(a.rootCx, room, detailsPageAccess, &matrix.RoomDetails{ID: room, Name: "Room", JoinRule: event.JoinRuleInvite})
	app.Settle()

	labels := []string{"Invite only", "Knock", "Public", "Restricted"}
	var frames []core.Bounds
	for _, label := range labels {
		text := app.Find(`role:dialog >> role:radio >> text:"` + label + `"`)
		if text.Parent == nil {
			t.Fatalf("%q label has no segment", label)
		}
		segment, frame := text.Parent.WindowFrame(), text.WindowFrame()
		if frame.Origin.X < segment.Origin.X-0.5 || frame.Origin.X+frame.Size.Width > segment.Origin.X+segment.Size.Width+0.5 {
			t.Fatalf("%q label %+v spills out of its segment %+v", label, frame, segment)
		}
		frames = append(frames, frame)
	}
	for i := range frames {
		for j := i + 1; j < len(frames); j++ {
			if boundsOverlap(frames[i], frames[j]) {
				t.Fatalf("%q %+v overlaps %q %+v", labels[i], frames[i], labels[j], frames[j])
			}
		}
	}
}
