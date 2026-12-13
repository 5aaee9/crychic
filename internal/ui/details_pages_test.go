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
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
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

	// The main page lists the subpages instead of their rows.
	for _, hidden := range []string{"text:#d:example.org", "text:History Visibility", "text:Room Version"} {
		if app.Exists("role:dialog >> " + hidden) {
			t.Fatalf("%s shown on the main page", hidden)
		}
	}
	app.Find("role:dialog >> text:Public")

	// Every address is listed without a fold.
	app.Press("role:dialog >> text:Addresses")
	app.Settle()
	app.Find("role:dialog >> text:#d:example.org")
	app.Find("role:dialog >> text:" + string(room))

	app.Press("role:dialog >> label:Back")
	app.Settle()
	app.Press("role:dialog >> text:Access & Privacy")
	app.Settle()
	app.Find("role:dialog >> text:History Visibility")

	// Opening details on a page starts there.
	a.detailsRoom.Set("")
	app.Settle()
	a.postToRoot(func(cx *core.Scope) {
		a.openDetailsPage(cx, room, detailsPageAdvanced)
		a.detailsData.Set(details)
	})
	app.Settle()
	app.Find("role:dialog >> text:Room Version")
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
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 700))
	app.Advance(0)
	a.postToRoot(func(cx *core.Scope) {
		a.openDetailsPage(cx, room, detailsPageMain)
		a.detailsData.Set(&matrix.RoomDetails{ID: room, Name: "Desk", Abbr: "D"})
	})
	app.Settle()

	// The nav row summarises the room's own tags.
	app.Find("role:dialog >> text:work")
	app.Press("role:dialog >> text:Tags")
	app.Settle()
	// Every tag in use is offered, including ones on other rooms.
	app.Find("role:dialog >> text:art")
	app.Find("role:dialog >> text:New Tag")
}
