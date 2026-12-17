// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

func newUserPropertiesTestApp(t *testing.T) (*App, *nsgotest.App) {
	t.Helper()
	rid := id.RoomID("!userprops:example.org")
	t0 := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "PropsRoom"}
		s.Members[rid] = []state.Member{
			{UserID: "@alice:example.org", DisplayName: "Alice", Abbr: "AL"},
		}
		s.UpsertMessageLocked(rid, &state.Message{
			EventID:    "$propsmsg",
			RoomID:     rid,
			Sender:     "@alice:example.org",
			SenderName: "Alice",
			MsgType:    "m.text",
			Body:       "Inspect user properties",
			Timestamp:  t0,
		})
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	app.Advance(0)
	return a, app
}

func TestUserPropertiesMenuAndDialog(t *testing.T) {
	a, app := newUserPropertiesTestApp(t)
	const source = "{\n  \"displayname\": \"Alice\"\n}"
	var requested id.UserID
	a.getUserPropertiesFn = func(_ context.Context, uid id.UserID) (string, error) {
		requested = uid
		return source, nil
	}

	a.setDeveloperMode(true)
	a.setShowProperties(false)
	app.Advance(0)
	app.RightClick("label:View user details >> nth=0")
	app.Advance(0)
	if len(app.Query("label:Properties")) != 0 {
		t.Fatalf("expected Properties hidden when properties toggle is off")
	}
	app.Key("escape")
	app.Advance(0)

	a.setShowProperties(true)
	app.Advance(0)
	app.RightClick("label:View user details >> nth=0")
	app.Advance(0)
	if len(app.Query("label:User Details")) != 1 || len(app.Query("label:Properties")) != 1 {
		t.Fatalf("expected Properties in user context menu when developer mode and properties toggle are on")
	}
	app.Press("label:Properties")
	app.Advance(0)
	waitUntil(t, app, "user properties shown", func() bool {
		return len(app.Query("text:User Properties")) == 1 && slices.Contains(app.Texts(), source)
	})
	if requested != "@alice:example.org" {
		t.Fatalf("properties requested for %q, want @alice:example.org", requested)
	}

	app.Press("text:Copy Source")
	app.Advance(0)
	if app.Clipboard != source {
		t.Fatalf("clipboard = %q, want %q", app.Clipboard, source)
	}
	app.Press("text:Close")
	app.Advance(0)
	if a.userPropsID.Get() != "" {
		t.Fatalf("user properties dialog still open after Close: %q", a.userPropsID.Get())
	}

	a.setDeveloperMode(false)
	app.Advance(0)
	app.RightClick("label:View user details >> nth=0")
	app.Advance(0)
	if len(app.Query("label:Properties")) != 0 {
		t.Fatalf("expected Properties hidden when developer mode is off")
	}
	app.Key("escape")
	app.Advance(0)

	a.setDeveloperMode(true)
	app.Advance(0)
	app.RightClick("label:View user details >> nth=1")
	app.Advance(0)
	if len(app.Query("label:Properties")) != 1 {
		t.Fatalf("expected Properties in sender name context menu")
	}
	app.Key("escape")
	app.Advance(0)
}

func TestUserDetailsPropertiesRow(t *testing.T) {
	a, app := newUserPropertiesTestApp(t)
	const source = "{\n  \"displayname\": \"Alice\"\n}"
	a.getUserPropertiesFn = func(_ context.Context, uid id.UserID) (string, error) {
		if uid != "@alice:example.org" {
			t.Errorf("properties requested for %q, want @alice:example.org", uid)
		}
		return source, nil
	}

	openTestUserDetails(a, app, &matrix.UserDetails{
		UserID:      "@alice:example.org",
		DisplayName: "Alice",
		Abbr:        "AL",
	})

	a.setDeveloperMode(true)
	a.setShowProperties(false)
	app.Advance(0)
	if slices.Contains(app.Texts(), "Properties") {
		t.Fatalf("expected Properties row hidden when properties toggle is off: %v", app.Texts())
	}

	a.setShowProperties(true)
	app.Advance(0)
	if len(app.Query("text:Properties")) != 1 {
		t.Fatalf("expected Properties row in Profile section")
	}

	a.setDeveloperMode(false)
	app.Advance(0)
	if slices.Contains(app.Texts(), "Properties") {
		t.Fatalf("expected Properties row hidden when developer mode is off: %v", app.Texts())
	}

	a.setDeveloperMode(true)
	app.Advance(0)
	if len(app.Query("text:Properties")) != 1 {
		t.Fatalf("expected Properties row in Profile section")
	}
	app.Press("text:Properties")
	app.Advance(0)
	waitUntil(t, app, "user properties shown", func() bool {
		return len(app.Query("text:User Properties")) == 1 && slices.Contains(app.Texts(), source)
	})
	if a.userPropsID.Get() != "@alice:example.org" || a.userDetailsID.Get() != "" {
		t.Fatalf("properties=%q details=%q, want properties open and details replaced", a.userPropsID.Get(), a.userDetailsID.Get())
	}

	app.Key("escape")
	app.Advance(0)
	if a.userPropsID.Get() != "" || a.userDetailsID.Get() != "" {
		t.Fatalf("escape: properties=%q details=%q, want both closed", a.userPropsID.Get(), a.userDetailsID.Get())
	}
}

func TestUserPropertiesDialogError(t *testing.T) {
	a, app := newUserPropertiesTestApp(t)
	a.setDeveloperMode(true)
	a.setShowProperties(true)
	a.getUserPropertiesFn = func(context.Context, id.UserID) (string, error) {
		return "", matrix.ErrClientUnavailable
	}
	app.RightClick("label:View user details >> nth=0")
	app.Advance(0)
	app.Press("label:Properties")
	app.Advance(0)
	waitUntil(t, app, "user properties error", func() bool {
		return len(app.Query("text:User Properties")) == 1 && slices.Contains(app.Texts(), "Client unavailable")
	})
	app.Press("text:Close")
	app.Advance(0)
	if a.userPropsID.Get() != "" {
		t.Fatalf("user properties dialog still open after Close: %q", a.userPropsID.Get())
	}
}
