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

	// Tags, Addresses, and Room Version / Your Role are shown inline on the main page.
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
