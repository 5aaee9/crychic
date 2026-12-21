// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"math"
	"slices"
	"strconv"
	"sync"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

func TestFormatUserRoomRole(t *testing.T) {
	msgs := locales.In("en")
	if got := formatUserRoomRole(msgs, math.MaxInt, true, false); got != "Creator" {
		t.Fatalf("creator role = %q, want Creator", got)
	}
	if got := formatUserRoomRole(msgs, -1, false, true); got != "Muted (-1)" {
		t.Fatalf("muted role = %q, want Muted (-1)", got)
	}
	if got := formatUserRoomRole(msgs, 50, false, false); got != "Moderator (50)" {
		t.Fatalf("mod role = %q, want Moderator (50)", got)
	}
	if got := formatUserRoomRole(msgs, 100, false, false); got != "Admin (100)" {
		t.Fatalf("admin role = %q, want Admin (100)", got)
	}
}

func TestPowerLevelDialogShowsPillAndSelfWarning(t *testing.T) {
	a, app := newReportTestApp(t)
	a.openPowerLevelDialog("!r1:example.org", "@alice:example.org", "Alice", 100, 50, true)
	app.Advance(0)

	app.Find("id:powerlevel-user-pill")
	texts := app.Texts()
	if !slices.Contains(texts, "Change Power Level") {
		t.Fatalf("dialog title missing from %q", texts)
	}
	if !slices.Contains(texts, "Lowering your own power level cannot be undone unless another admin restores it.") {
		t.Fatalf("self-demotion warning missing from %q", texts)
	}
}

func TestMemberListShowsMutedBadgeForNonDM(t *testing.T) {
	const room = id.RoomID("!muted:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Account.DisplayName = "Me"
		s.Account.SyncStatus = "ok"
		s.Rooms[room] = &state.Room{
			ID:          room,
			Name:        "General",
			Abbr:        "G",
			MemberCount: 2,
		}
		s.Members[room] = []state.Member{
			{UserID: "@me:example.org", DisplayName: "Me", Abbr: "M", PowerLevel: 100},
			{UserID: "@bob:example.org", DisplayName: "Bob", Abbr: "B", PowerLevel: -1, IsMuted: true},
		}
		s.MembersRev[room] = 1
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1280, 760))
	app.Advance(0)

	a.postToRoot(func(*core.Scope) {
		a.selectedRoom.Set(room)
		a.rightPane.Set("members")
	})
	app.Settle()

	if len(app.Query("label:Muted")) == 0 {
		t.Fatalf("expected Muted badge in member list for muted member, texts=%q", app.Texts())
	}

	// Unmuting and bumping MembersRev clears the badge.
	st.WithLock(func(s *state.Store) {
		s.Members[room][1].PowerLevel = 0
		s.Members[room][1].IsMuted = false
		s.MembersRev[room] = 2
	})
	a.NotifyStateChanged()
	app.Settle()

	if len(app.Query("label:Muted")) != 0 {
		t.Fatalf("expected Muted badge removed after unmute")
	}
}
func TestRoomPermissionsSubpageReadOnly(t *testing.T) {
	const room = id.RoomID("!perm-ro:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@member:example.org"
		s.Rooms[room] = &state.Room{ID: room, Name: "ReadOnly"}
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.roomSettingsHooks = &roomSettingsTestHooks{
		getPowerLevels: func(id.RoomID) matrix.RoomPowerLevelsSnapshot {
			return matrix.RoomPowerLevelsSnapshot{
				UsersDefault:  0,
				EventsDefault: 0,
				StateDefault:  50,
				Invite:        50,
				Kick:          50,
				Ban:           50,
				Redact:        50,
				NotifyRoom:    50,
				Events:        map[string]int{"m.room.name": 50},
				Users:         map[id.UserID]int{"@admin:example.org": 100},
				OwnUserID:     "@member:example.org",
				OwnPowerLevel: 0,
				CanEdit:       false,
			}
		},
	}

	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 700))
	app.Advance(0)
	a.postToRoot(func(cx *core.Scope) {
		a.openDetailsPage(cx, room, detailsPageMain)
		a.detailsData.Set(&matrix.RoomDetails{ID: room, Name: "ReadOnly", Abbr: "R", HasYourRole: true, YourPowerLevel: 0})
	})
	app.Settle()

	app.Press("role:dialog >> text:Permissions")
	app.Settle()

	app.Find("role:dialog >> text:Actions")
	app.Find("role:dialog >> text:Defaults")
	app.Find("role:dialog >> text:Per-Event Levels")
	app.Find("role:dialog >> text:User Overrides")
	if len(app.Query("id:perm-save-btn")) != 0 {
		t.Fatal("expected no Save button for read-only member")
	}
}

func TestRoomPermissionsSubpageDraftDiscardAndAtomicSave(t *testing.T) {
	const room = id.RoomID("!perm-edit:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@admin:example.org"
		s.Rooms[room] = &state.Room{ID: room, Name: "AdminRoom"}
		s.Members[room] = []state.Member{
			{UserID: "@admin:example.org", DisplayName: "Admin", Abbr: "A", PowerLevel: 100},
			{UserID: "@bob:example.org", DisplayName: "Bob", Abbr: "B", PowerLevel: 0},
		}
		s.MembersRev[room] = 1
	})

	var mu sync.Mutex
	snap := matrix.RoomPowerLevelsSnapshot{
		UsersDefault:  0,
		EventsDefault: 0,
		StateDefault:  50,
		Invite:        0,
		Kick:          50,
		Ban:           50,
		Redact:        50,
		NotifyRoom:    50,
		Events:        map[string]int{"m.room.name": 50},
		Users:         map[id.UserID]int{"@admin:example.org": 100},
		OwnUserID:     "@admin:example.org",
		OwnPowerLevel: 100,
		CanEdit:       true,
	}
	var savedPatches []matrix.RoomPowerLevelsPatch

	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.roomSettingsHooks = &roomSettingsTestHooks{
		getPowerLevels: func(id.RoomID) matrix.RoomPowerLevelsSnapshot {
			mu.Lock()
			defer mu.Unlock()
			return snap
		},
		updatePowerLevels: func(_ context.Context, _ id.RoomID, patch matrix.RoomPowerLevelsPatch) error {
			mu.Lock()
			defer mu.Unlock()
			savedPatches = append(savedPatches, patch)
			snap.Invite = patch.Invite
			snap.EventsDefault = patch.EventsDefault
			snap.Events = patch.Events
			snap.Users = patch.Users
			return nil
		},
	}

	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 760))
	app.Advance(0)
	a.postToRoot(func(cx *core.Scope) {
		a.openDetailsPage(cx, room, detailsPagePermissions)
		a.detailsData.Set(&matrix.RoomDetails{ID: room, Name: "AdminRoom", Abbr: "A", HasYourRole: true, YourPowerLevel: 100})
	})
	app.Settle()

	// Subpage hides the main page's Leave Room footer so only Permissions Save/Discard is shown.
	if app.Exists("role:dialog >> text:Leave Room") {
		t.Fatal("expected outer Leave Room footer hidden on Permissions subpage")
	}

	// Edit Invite from 0 to 50 by replacing value (Type appends; backspace first).
	app.Focus("id:perm-invite")
	app.Key("Backspace")
	app.Type("id:perm-invite", "50")
	app.Settle()

	// Discard restores original value.
	app.Press("id:perm-discard-btn")
	app.Settle()
	if got := app.Find("id:perm-invite").Text; got != "0" {
		t.Fatalf("invite after discard = %q, want 0", got)
	}

	// Edit Invite to 25 and EventsDefault to 10, then Save atomically.
	app.Focus("id:perm-invite")
	app.Key("Backspace")
	app.Type("id:perm-invite", "25")
	app.Focus("id:perm-events-default")
	app.Key("Backspace")
	app.Type("id:perm-events-default", "10")
	app.Settle()

	app.Press("id:perm-save-btn")
	waitUntil(t, app, "permissions saved", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(savedPatches) == 1
	})

	mu.Lock()
	defer mu.Unlock()
	got := savedPatches[0]
	if got.Invite != 25 || got.EventsDefault != 10 || got.Kick != 50 || got.Events["m.room.name"] != 50 || got.Users["@admin:example.org"] != 100 {
		t.Fatalf("unexpected saved patch: %+v", got)
	}
}
func TestRoomPermissionsSubpageEventAndUserOverridesAndLocale(t *testing.T) {
	const room = id.RoomID("!perm-overrides:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@admin:example.org"
		s.Rooms[room] = &state.Room{ID: room, Name: "Overrides"}
		s.Members[room] = []state.Member{
			{UserID: "@admin:example.org", DisplayName: "Admin", Abbr: "A", PowerLevel: 100},
			{UserID: "@bob:example.org", DisplayName: "Bob", Abbr: "B", PowerLevel: 0},
		}
		s.MembersRev[room] = 1
	})

	var mu sync.Mutex
	snap := matrix.RoomPowerLevelsSnapshot{
		UsersDefault:  0,
		EventsDefault: 0,
		StateDefault:  50,
		Invite:        0,
		Kick:          50,
		Ban:           50,
		Redact:        50,
		NotifyRoom:    50,
		Events:        map[string]int{},
		Users:         map[id.UserID]int{"@admin:example.org": 100},
		OwnUserID:     "@admin:example.org",
		OwnPowerLevel: 100,
		CanEdit:       true,
	}
	var saved matrix.RoomPowerLevelsPatch
	savedCount := 0

	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.roomSettingsHooks = &roomSettingsTestHooks{
		getPowerLevels: func(id.RoomID) matrix.RoomPowerLevelsSnapshot {
			mu.Lock()
			defer mu.Unlock()
			return snap
		},
		updatePowerLevels: func(_ context.Context, _ id.RoomID, patch matrix.RoomPowerLevelsPatch) error {
			mu.Lock()
			defer mu.Unlock()
			saved = patch
			savedCount++
			snap.Events = patch.Events
			snap.Users = patch.Users
			return nil
		},
	}

	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 760))
	app.Advance(0)
	a.postToRoot(func(cx *core.Scope) {
		a.openDetailsPage(cx, room, detailsPagePermissions)
		a.detailsData.Set(&matrix.RoomDetails{ID: room, Name: "Overrides", Abbr: "O", HasYourRole: true, YourPowerLevel: 100})
	})
	app.Settle()

	// Add a custom event override and set its level to 25 (input index 8 is after 5 Actions + 3 Defaults).
	app.Type("role:dialog >> role:textbox >> nth=8", "im.ponies.room_emotes")
	app.Press("id:perm-add-event-btn")
	app.Settle()
	app.Focus("id:perm-event-im.ponies.room_emotes")
	app.Key("Backspace")
	app.Type("id:perm-event-im.ponies.room_emotes", "25")

	// Add a user override for Bob and mute him (-1) (last textbox in dialog).
	boxes := app.Query("role:dialog >> role:textbox")
	app.Type("role:dialog >> role:textbox >> nth="+strconv.Itoa(len(boxes)-1), "@bob:example.org")
	app.Press("id:perm-add-user-btn")
	app.Settle()
	app.Focus("id:perm-user-@bob:example.org")
	app.Key("Backspace")
	app.Type("id:perm-user-@bob:example.org", "-1")
	app.Settle()

	// Live muted suffix appears on Bob's row.
	app.Find("role:dialog >> text:@bob:example.org · Muted")

	app.Press("id:perm-save-btn")
	waitUntil(t, app, "overrides saved", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return savedCount == 1
	})

	mu.Lock()
	if saved.Events["im.ponies.room_emotes"] != 25 {
		t.Fatalf("saved event override = %v, want 25", saved.Events)
	}
	if saved.Users["@bob:example.org"] != -1 {
		t.Fatalf("saved user override = %v, want -1", saved.Users)
	}
	mu.Unlock()
}

func TestUserContextMenuFoldsModerationIntoManage(t *testing.T) {
	const (
		room  = id.RoomID("!mod:example.org")
		alice = id.UserID("@alice:example.org")
	)
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), state.NewStore())
	canEditPL := true
	canKick := true
	canBan := true
	rev := 0
	var bump func()

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		sig := core.NewSignal(cx, 0)
		bump = func() {
			rev++
			sig.Set(rev)
		}
		return core.View{
			Style: core.Style{Width: core.Pt(600), Height: core.Pt(400), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
			Children: []core.Node{
				a.adwContextMenu(
					core.Style{},
					nil,
					core.View{
						TestID:   "user-menu-trigger",
						Style:    core.Style{Width: core.Pt(120), Height: core.Pt(36)},
						Children: []core.Node{core.Text{Content: "Alice"}},
					},
					a.adwContextMenuItemFunc(nil, func() string { return locales.UserDetails(cx) }, func() {}),
					core.Dynamic(func(cx *core.Scope) core.Node {
						_ = sig.Get()
						return a.adwUserModerationMenuItems(cx, room, alice, canEditPL, canKick, canBan, false, func() string { return "Alice" })
					}),
				),
			},
		}
	}, nsgotest.Size(600, 400), nsgotest.Environment(core.Environment{Locale: "en-US"}))
	app.Settle()

	// Multiple moderation actions -> folded into Manage submenu.
	app.RightClick("id:user-menu-trigger")
	app.Settle()
	app.Find("label:Manage")
	for _, folded := range []string{"Mute in Room", "Change Power Level...", "Kick from Room", "Ban from Room"} {
		if app.Exists("label:" + folded) {
			t.Fatalf("%q should be folded into Manage submenu", folded)
		}
	}
	app.Press("label:Manage")
	app.Settle()
	app.Find("label:Mute in Room")
	app.Find("label:Change Power Level...")
	app.Find("label:Kick from Room")
	app.Find("label:Ban from Room")
	app.Key("escape")
	app.Settle()
	app.Key("escape")
	app.Settle()

	// Single moderation action (kick only) stays inline without a 1-item Manage submenu.
	canEditPL = false
	canBan = false
	bump()
	app.Settle()

	app.RightClick("id:user-menu-trigger")
	app.Settle()
	if app.Exists("label:Manage") {
		t.Fatal("single moderation action should not be wrapped in Manage submenu")
	}
	app.Find("label:Kick from Room")
}
