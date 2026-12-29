// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/matrix"
	"crychic/internal/matrix/mxerr"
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
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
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
	if len(app.Query("label:Inspect Source")) != 0 {
		t.Fatalf("expected Inspect Source hidden when properties toggle is off")
	}
	app.Key("escape")
	app.Advance(0)

	a.setShowProperties(true)
	app.Advance(0)
	app.RightClick("label:View user details >> nth=0")
	app.Advance(0)
	if len(app.Query("label:User Details")) != 1 || len(app.Query("label:Inspect Source")) != 1 {
		t.Fatalf("expected Inspect Source in user context menu when developer mode and properties toggle are on")
	}
	app.Press("label:Inspect Source")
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
	if uid, ok := modalPayload[id.UserID](a, "user-props"); ok {
		t.Fatalf("user properties dialog still open after Close: %q", uid)
	}

	a.setDeveloperMode(false)
	app.Advance(0)
	app.RightClick("label:View user details >> nth=0")
	app.Advance(0)
	if len(app.Query("label:Inspect Source")) != 0 {
		t.Fatalf("expected Inspect Source hidden when developer mode is off")
	}
	app.Key("escape")
	app.Advance(0)

	a.setDeveloperMode(true)
	app.Advance(0)
	app.RightClick("label:View user details >> nth=1")
	app.Advance(0)
	if len(app.Query("label:Inspect Source")) != 1 {
		t.Fatalf("expected Inspect Source in sender name context menu")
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
	if slices.Contains(app.Texts(), "Inspect Source") {
		t.Fatalf("expected Inspect Source row hidden when properties toggle is off: %v", app.Texts())
	}

	a.setShowProperties(true)
	app.Advance(0)
	if len(app.Query("text:Inspect Source")) != 1 {
		t.Fatalf("expected Inspect Source row in Profile section")
	}

	a.setDeveloperMode(false)
	app.Advance(0)
	if slices.Contains(app.Texts(), "Inspect Source") {
		t.Fatalf("expected Inspect Source row hidden when developer mode is off: %v", app.Texts())
	}

	a.setDeveloperMode(true)
	app.Advance(0)
	if len(app.Query("text:Inspect Source")) != 1 {
		t.Fatalf("expected Inspect Source row in Profile section")
	}
	app.Press("text:Inspect Source")
	app.Advance(0)
	waitUntil(t, app, "user properties shown", func() bool {
		return len(app.Query("text:User Properties")) == 1 && slices.Contains(app.Texts(), source)
	})
	if dialogs := app.Query("role:dialog User Properties"); len(dialogs) == 0 {
		t.Fatal("user properties dialog missing")
	} else if h := dialogs[len(dialogs)-1].Bounds().Size.Height; h >= 400 {
		t.Fatalf("user properties dialog height = %.1fpt, want collapsed to content", h)
	}
	if uid, _ := modalPayload[id.UserID](a, "user-props"); uid != "@alice:example.org" || a.userDetailsID.Get() != "" {
		t.Fatalf("properties=%q details=%q, want properties open and details replaced", uid, a.userDetailsID.Get())
	}

	app.Key("escape")
	app.Advance(0)
	if uid, ok := modalPayload[id.UserID](a, "user-props"); ok || a.userDetailsID.Get() != "" {
		t.Fatalf("escape: properties=%q details=%q, want both closed", uid, a.userDetailsID.Get())
	}
}

func TestUserPropertiesDialogHeightCaps(t *testing.T) {
	a, app := newUserPropertiesTestApp(t)
	app.Resize(900, 900)
	source := "{\n" + strings.Repeat("  \"key\": \"value\",\n", 100) + "  \"last\": true\n}"
	a.getUserPropertiesFn = func(context.Context, id.UserID) (string, error) { return source, nil }
	a.openUserProperties("@alice:example.org")
	app.Advance(0)
	waitUntil(t, app, "user properties shown", func() bool {
		return len(app.Query("text:User Properties")) == 1 && slices.Contains(app.Texts(), source)
	})
	dialogs := app.Query("role:dialog User Properties")
	if len(dialogs) == 0 {
		t.Fatal("user properties dialog missing")
	}
	if h := dialogs[len(dialogs)-1].Bounds().Size.Height; h > 560.5 {
		t.Fatalf("user properties dialog height = %.1fpt, want at most 560pt", h)
	}
}

func TestUserPropertiesDialogError(t *testing.T) {
	a, app := newUserPropertiesTestApp(t)
	a.setDeveloperMode(true)
	a.setShowProperties(true)
	a.getUserPropertiesFn = func(context.Context, id.UserID) (string, error) {
		return "", mxerr.ErrClientUnavailable
	}
	app.RightClick("label:View user details >> nth=0")
	app.Advance(0)
	app.Press("label:Inspect Source")
	app.Advance(0)
	waitUntil(t, app, "user properties error", func() bool {
		return len(app.Query("text:User Properties")) == 1 && slices.Contains(app.Texts(), "Client unavailable")
	})
	app.Press("text:Close")
	app.Advance(0)
	if uid, ok := modalPayload[id.UserID](a, "user-props"); ok {
		t.Fatalf("user properties dialog still open after Close: %q", uid)
	}
}
