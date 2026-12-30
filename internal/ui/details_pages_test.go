// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

func TestDetailsAvatarFollowsRoomList(t *testing.T) {
	const room = id.RoomID("!avatar:example.org")
	a, app := newDetailsNavTestApp(t, &state.Room{ID: room, Name: "Lounge"})
	a.showRoomDetails(a.rootCx, room, detailsPageMain, &matrix.RoomDetails{ID: room, Name: "Lounge"})
	app.Settle()
	update := func(mxc id.ContentURIString) {
		a.store.WithLock(func(st *state.Store) { st.Rooms[room].AvatarMXC = mxc })
		a.NotifyStateChanged()
		app.Settle()
	}
	page := app.Find("id:room-details-scroll").ID
	if app.Find("id:profile-avatar").Props.Role == core.RoleButton {
		t.Fatal("placeholder avatar has a button role")
	}
	update("mxc://example.org/first")
	avatar := app.Find("id:profile-avatar")
	if avatar.Props.Role != core.RoleButton {
		t.Fatal("uploaded avatar is not a button")
	}
	update("mxc://example.org/second")
	if app.Find("id:profile-avatar").ID != avatar.ID {
		t.Fatal("replacing an image remounted the avatar button")
	}
	app.Press("id:profile-avatar")
	app.Settle()
	if target := a.profileLightbox.Get(); target == nil || target.MXC != "mxc://example.org/second" {
		t.Fatalf("avatar preview = %+v", target)
	}
	app.Key("escape")
	app.Settle()
	update("")
	if app.Find("id:profile-avatar").Props.Role == core.RoleButton || app.Find("id:room-details-scroll").ID != page {
		t.Fatal("clearing the avatar kept a button or remounted the page")
	}
}

func TestDetailsAvatarOpensReadOnlyLightbox(t *testing.T) {
	for _, tc := range []struct {
		name    string
		isSpace bool
		label   string
	}{
		{"space", true, "Guild"},
		{"room", false, "Lounge"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			idStr := "!" + tc.name + "-avatar:example.org"
			roomID := id.RoomID(idStr)
			avatarMXC := id.ContentURIString("mxc://example.org/" + tc.name + "-avatar")
			st := state.NewStore()
			st.WithLock(func(s *state.Store) {
				s.Account.LoggedIn = true
				s.Account.Verified = true
				s.Account.UserID = "@me:example.org"
				s.Rooms[roomID] = &state.Room{ID: roomID, Name: tc.label, Abbr: tc.label[:1], IsSpace: tc.isSpace, AvatarMXC: avatarMXC}
			})
			a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
			app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 700))
			app.Advance(0)
			a.postToRoot(func(cx *core.Scope) {
				a.openDetailsPage(cx, roomID, detailsPageMain)
				a.detailsData.Set(&matrix.RoomDetails{ID: roomID, Name: tc.label, Abbr: tc.label[:1], IsSpace: tc.isSpace, AvatarMXC: avatarMXC})
			})
			app.Settle()

			if got := app.Find("id:profile-avatar").Props.Role; got != core.RoleButton {
				t.Fatalf("%s details avatar role = %v, want RoleButton", tc.name, got)
			}
			app.Press("id:profile-avatar")
			app.Advance(0)

			got := a.profileLightbox.Get()
			if got == nil {
				t.Fatalf("expected pressing %s details avatar to open the lightbox", tc.name)
			}
			if string(got.MXC) != string(avatarMXC) {
				t.Fatalf("%s lightbox MXC = %q, want %q", tc.name, got.MXC, avatarMXC)
			}
			if !got.ReadOnly {
				t.Fatalf("expected %s details avatar lightbox to be read-only", tc.name)
			}
			if got.Caption != tc.label {
				t.Fatalf("%s lightbox caption = %q, want %q", tc.name, got.Caption, tc.label)
			}
			if a.detailsRoom.Get() != roomID {
				t.Fatalf("%s details closed after opening avatar lightbox: %q", tc.name, a.detailsRoom.Get())
			}

			app.Key("escape")
			app.Advance(0)
			if a.profileLightbox.Get() != nil {
				t.Fatalf("expected escape to close the %s avatar lightbox", tc.name)
			}
			if a.detailsRoom.Get() != roomID {
				t.Fatalf("escape closed %s details with the avatar lightbox: %q", tc.name, a.detailsRoom.Get())
			}
		})
	}
}

func TestRoomDetailsSubpages(t *testing.T) {
	const room = id.RoomID("!pages:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[room] = &state.Room{ID: room, Name: "Pages"}
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 700))
	app.Advance(0)

	details := &matrix.RoomDetails{
		ID:                room,
		Name:              "Pages",
		Abbr:              "P",
		CanonicalAlias:    "#pages:example.org",
		AltAliases:        []id.RoomAlias{"#a:example.org", "#b:example.org", "#c:example.org", "#d:example.org"},
		JoinRule:          event.JoinRulePublic,
		HistoryVisibility: event.HistoryVisibilityShared,
		RoomVersion:       "11",
	}
	// Without a Matrix service openDetailsPage loads no details, so the test
	// supplies them.
	a.postToRoot(func(cx *core.Scope) {
		a.openDetailsPage(cx, room, detailsPageMain)
		a.detailsData.Set(details)
	})
	app.Settle()

	// Tags, Addresses, and Room Version are shown inline on the main page.
	app.Find("role:dialog >> text:#d:example.org")
	app.Find("role:dialog >> text:" + string(room))
	app.Find("role:dialog >> text:Room Version")
	app.Find("role:dialog >> text:Public")

	// Access & Privacy stays in a subpage; Advanced is hidden while developer mode is off.
	a.setDeveloperMode(false)
	app.Settle()
	for _, hidden := range []string{"text:History Visibility", "text:Advanced"} {
		if app.Exists("role:dialog >> " + hidden) {
			t.Fatalf("%s shown on the main page", hidden)
		}
	}

	app.Press("role:dialog >> text:Access & Privacy")
	app.Settle()
	app.Find("role:dialog >> text:History Visibility")

	app.Press("role:dialog >> label:Back")
	app.Settle()
	app.Find("role:dialog >> text:Room Version")

	// Enabling developer mode exposes Advanced with the developer source rows.
	a.setDeveloperMode(true)
	app.Settle()
	app.Press("role:dialog >> text:Advanced")
	app.Settle()
	app.Find("role:dialog >> text:Servers")
	app.Find("role:dialog >> text:Room State")
	app.Find("role:dialog >> text:Sticky Events")
	if app.Exists("role:dialog >> text:Room Version") {
		t.Fatal("Room Version should stay outside of Advanced")
	}

	// Opening details on a page starts there.
	a.detailsRoom.Set("")
	app.Settle()
	a.postToRoot(func(cx *core.Scope) {
		a.openDetailsPage(cx, room, detailsPageAdvanced)
		a.detailsData.Set(details)
	})
	app.Settle()
	app.Find("role:dialog >> text:Room State")
}

func TestRoomDetailsTagsPage(t *testing.T) {
	const room = id.RoomID("!tags:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[room] = &state.Room{ID: room, Name: "Desk", Tags: event.Tags{"u.work": {}, event.RoomTagFavourite: {}}}
		s.Rooms["!other:example.org"] = &state.Room{ID: "!other:example.org", Name: "Other", Tags: event.Tags{"u.art": {}}}
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 700))
	app.Advance(0)
	a.postToRoot(func(cx *core.Scope) {
		a.openDetailsPage(cx, room, detailsPageMain)
		a.detailsData.Set(&matrix.RoomDetails{ID: room, Name: "Desk", Abbr: "D"})
	})
	app.Settle()

	// Every tag in use (including ones on other rooms) and New Tag are shown inline on the main page.
	app.Find("role:dialog >> text:Tags")
	app.Find("role:dialog >> text:work")
	app.Find("role:dialog >> text:art")
	app.Find("role:dialog >> text:New Tag")
}

func TestRoomDetailsDeduplicatesYourRole(t *testing.T) {
	const room = id.RoomID("!role:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[room] = &state.Room{ID: room, Name: "Role Room"}
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 700))
	app.Advance(0)

	details := &matrix.RoomDetails{
		ID:             room,
		Name:           "Role Room",
		Abbr:           "RR",
		HasYourRole:    true,
		YourPowerLevel: 50,
	}

	// Without a Permissions subpage, Your Role still appears in the details metadata.
	a.postToRoot(func(cx *core.Scope) {
		a.openDetailsPage(cx, room, detailsPageMain)
		a.detailsData.Set(details)
	})
	app.Settle()
	app.Find("role:dialog >> text:Your Role")
	app.Find("role:dialog >> text:Moderator")

	// With a Permissions subpage, Permissions shows the role and Your Role is not repeated.
	a.roomSettingsHooks = &roomSettingsTestHooks{
		getPowerLevels: func(id.RoomID) matrix.RoomPowerLevelsSnapshot {
			return matrix.RoomPowerLevelsSnapshot{}
		},
	}
	a.postToRoot(func(cx *core.Scope) {
		a.detailsData.Set(&matrix.RoomDetails{
			ID:             room,
			Name:           "Role Room",
			Abbr:           "RR",
			HasYourRole:    true,
			YourPowerLevel: 50,
		})
	})
	app.Settle()
	app.Find("role:dialog >> text:Permissions")
	app.Find("role:dialog >> text:Moderator")
	if app.Exists("role:dialog >> text:Your Role") {
		t.Fatal("Your Role duplicated alongside Permissions row")
	}
}

func TestRoomDetailsDeduplicatesSingleReadOnlyPrimaryAlias(t *testing.T) {
	const room = id.RoomID("!single-alias:example.org")
	const alias = id.RoomAlias("#only:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[room] = &state.Room{ID: room, Name: "Only"}
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 700))
	app.Advance(0)

	a.postToRoot(func(cx *core.Scope) {
		a.openDetailsPage(cx, room, detailsPageMain)
		a.detailsData.Set(&matrix.RoomDetails{
			ID:             room,
			Name:           "Only",
			Abbr:           "O",
			CanonicalAlias: alias,
		})
	})
	app.Settle()

	if got := len(app.Query("role:dialog >> text:" + string(alias))); got != 1 {
		t.Fatalf("primary alias occurrences = %d, want 1 (hero only)", got)
	}
	if app.Exists("role:dialog >> text:Primary") {
		t.Fatal("Primary badge shown when single read-only alias is in the hero")
	}
	app.Find(`role:dialog >> label:"Copy address"`)
}
