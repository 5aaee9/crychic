// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

func TestUserDetailsPronounsDisplayAndLongName(t *testing.T) {
	st := loggedInStoreForI18nTest()
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.getUserPronounsFn = func(_ context.Context, userID id.UserID, roomID id.RoomID) (string, error) {
		switch userID {
		case "@long:example.org":
			return "she/her", nil
		case "@room:example.org":
			if roomID == "!room:example.org" {
				return "he/him", nil
			}
			return "she/her", nil
		default:
			return "", nil
		}
	}
	app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 680), nsgotest.Environment(core.Environment{Locale: "en-US"}))

	longName := strings.Repeat("LongDisplayName", 12)
	a.userDetailsData.Set(&matrix.UserDetails{
		UserID:      "@long:example.org",
		DisplayName: longName,
		Abbr:        "L",
	})
	a.userDetailsID.Set("@long:example.org")
	waitUntil(t, app, "pronouns shown", func() bool { return app.Exists("id:profile-pronouns") })
	if got := app.Find("id:profile-pronouns").Text; got != "she/her" {
		t.Fatalf("pronouns = %q, want she/her", got)
	}

	nameBox := app.Find("id:profile-name").WindowFrame()
	pronounsBox := app.Find("id:profile-pronouns").WindowFrame()
	if pronounsBox.Size.Width <= 0 || pronounsBox.Size.Height <= 0 {
		t.Fatalf("pronouns collapsed: %+v", pronounsBox)
	}
	if boundsOverlap(nameBox, pronounsBox) {
		t.Fatalf("pronouns overlap name: name=%+v pronouns=%+v", nameBox, pronounsBox)
	}
	dialogs := app.Query("role:dialog")
	if len(dialogs) == 0 {
		t.Fatal("user details dialog missing")
	}
	dialogBox := dialogs[len(dialogs)-1].WindowFrame()
	if nameBox.Origin.X < dialogBox.Origin.X || nameBox.Origin.X+nameBox.Size.Width > dialogBox.Origin.X+dialogBox.Size.Width+0.5 {
		t.Fatalf("name outside card: name=%+v dialog=%+v", nameBox, dialogBox)
	}
	if pronounsBox.Origin.X < dialogBox.Origin.X || pronounsBox.Origin.X+pronounsBox.Size.Width > dialogBox.Origin.X+dialogBox.Size.Width+0.5 {
		t.Fatalf("pronouns outside card: pronouns=%+v dialog=%+v", pronounsBox, dialogBox)
	}

	// A room member's pronouns override the account profile inside that room.
	a.userDetailsData.Set(&matrix.UserDetails{
		UserID:      "@room:example.org",
		RoomID:      "!room:example.org",
		DisplayName: "Bob",
		Abbr:        "B",
	})
	a.userDetailsID.Set("@room:example.org")
	app.Advance(0)
	waitUntil(t, app, "room pronouns shown", func() bool {
		return app.Find("id:profile-pronouns").Text == "he/him"
	})

	// No name and no pronouns hides the pronoun row.
	a.getUserPronounsFn = func(context.Context, id.UserID, id.RoomID) (string, error) { return "", nil }
	a.userDetailsData.Set(&matrix.UserDetails{
		UserID:      "@plain:example.org",
		DisplayName: "@plain:example.org",
		Abbr:        "P",
	})
	a.userDetailsID.Set("@plain:example.org")
	waitUntil(t, app, "empty pronouns hidden", func() bool { return !app.Exists("id:profile-pronouns") })
}

func boundsOverlap(a, b core.Bounds) bool {
	return a.Origin.X < b.Origin.X+b.Size.Width && b.Origin.X < a.Origin.X+a.Size.Width &&
		a.Origin.Y < b.Origin.Y+b.Size.Height && b.Origin.Y < a.Origin.Y+a.Size.Height
}

func TestAccountSettingsPronounsCapabilitiesAndEditFlow(t *testing.T) {
	t.Run("hidden when capability disabled", func(t *testing.T) {
		st := loggedInStoreForI18nTest()
		a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
		a.serverCapsFn = func() matrix.ServerCapabilities {
			return matrix.ServerCapabilities{Loaded: true, CanSetDisplayName: true, CanSetAvatar: true, CanSetPronouns: false}
		}
		app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 680), nsgotest.Environment(core.Environment{Locale: "en-US"}))
		a.openSettingsTab("profile")
		app.Advance(0)
		if len(app.Query("id:settings-pronouns-input")) != 0 {
			t.Fatal("expected pronouns input hidden when CanSetPronouns is false")
		}
	})

	t.Run("read-only when capability disabled with existing pronouns", func(t *testing.T) {
		st := loggedInStoreForI18nTest()
		st.WithLock(func(s *state.Store) { s.Account.Pronouns = "they/them" })
		a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
		a.serverCapsFn = func() matrix.ServerCapabilities {
			return matrix.ServerCapabilities{Loaded: true, CanSetDisplayName: true, CanSetAvatar: true, CanSetPronouns: false}
		}
		app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 680), nsgotest.Environment(core.Environment{Locale: "en-US"}))
		a.openSettingsTab("profile")
		app.Advance(0)
		if len(app.Query("id:settings-pronouns-input")) != 0 {
			t.Fatal("expected pronouns input hidden when CanSetPronouns is false")
		}
		app.Find("text:Pronouns")
		requireTexts(t, app, "they/them")
	})

	t.Run("editable flow", func(t *testing.T) {
		st := loggedInStoreForI18nTest()
		a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
		a.serverCapsFn = func() matrix.ServerCapabilities {
			return matrix.ServerCapabilities{Loaded: true, CanSetDisplayName: true, CanSetAvatar: true, CanSetPronouns: true}
		}

		var mu sync.Mutex
		var nextErr error
		doneCh := make(chan string, 8)
		a.setOwnPronounsFn = func(_ context.Context, summary string) error {
			mu.Lock()
			err := nextErr
			mu.Unlock()
			if err == nil {
				st.WithLock(func(s *state.Store) { s.Account.Pronouns = summary })
				a.NotifyStateChanged()
			}
			doneCh <- summary
			return err
		}

		app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 680), nsgotest.Environment(core.Environment{Locale: "en-US"}))
		a.openSettingsTab("profile")
		app.Advance(0)
		app.Find("id:settings-pronouns-input")

		// Overlong input stays inline and does not call the server.
		app.Type("id:settings-pronouns-input", strings.Repeat("a", matrix.MaxPronounsLength+1))
		app.Submit("id:settings-pronouns-input")
		app.Advance(0)
		app.Find("id:settings-pronouns-error")
		select {
		case got := <-doneCh:
			t.Fatalf("overlong input reached server with %q", got)
		default:
		}
		if got := app.Find("id:settings-pronouns-error").Text; !strings.Contains(got, "40") {
			t.Fatalf("pronouns error = %q, want length message", got)
		}

		app.Clear("id:settings-pronouns-input")
		app.Type("id:settings-pronouns-input", "she/her")
		app.Advance(0)
		app.Press("label:Save pronouns")
		select {
		case got := <-doneCh:
			if got != "she/her" {
				t.Fatalf("saved pronouns = %q, want she/her", got)
			}
		case <-time.After(uiWaitLimit):
			t.Fatal("timed out waiting for pronouns save")
		}
		waitUntil(t, app, "pronouns saved toast", func() bool { return a.toastText.Get() == "Pronouns updated" })
		if got := app.Find("id:settings-pronouns-input").Text; got != "she/her" {
			t.Fatalf("pronouns input = %q, want she/her", got)
		}
		if app.Exists("id:profile-pronouns") {
			t.Fatal("settings profile card should not repeat pronouns next to the name")
		}

		app.Press("label:Clear pronouns")
		select {
		case got := <-doneCh:
			if got != "" {
				t.Fatalf("clear pronouns = %q, want empty", got)
			}
		case <-time.After(uiWaitLimit):
			t.Fatal("timed out waiting for pronouns clear")
		}
		waitUntil(t, app, "pronouns cleared toast", func() bool { return a.toastText.Get() == "Pronouns cleared" })

		// Unsupported homeserver error displays inline without shifting the rows below.
		mu.Lock()
		nextErr = matrix.ErrPronounsUnsupported
		mu.Unlock()
		app.Type("id:settings-pronouns-input", "retry/retry")
		app.Advance(0)
		matrixIDBefore := app.Find("text:Matrix ID").WindowFrame()
		app.Press("label:Save pronouns")
		select {
		case <-doneCh:
		case <-time.After(uiWaitLimit):
			t.Fatal("timed out waiting for unsupported pronouns error")
		}
		waitUntil(t, app, "pronouns error", func() bool { return app.Exists("id:settings-pronouns-error") })
		if got := app.Find("id:settings-pronouns-error").Text; !strings.Contains(got, "does not support profile pronouns") {
			t.Fatalf("pronouns error text = %q", got)
		}
		matrixIDAfter := app.Find("text:Matrix ID").WindowFrame()
		if matrixIDBefore.Origin.Y != matrixIDAfter.Origin.Y {
			t.Fatalf("layout shifted when pronouns error appeared: before=%.1f after=%.1f", matrixIDBefore.Origin.Y, matrixIDAfter.Origin.Y)
		}

	})

	t.Run("saving unchanged pronouns still writes", func(t *testing.T) {
		st := loggedInStoreForI18nTest()
		st.WithLock(func(s *state.Store) { s.Account.Pronouns = "he/him" })
		a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
		a.serverCapsFn = func() matrix.ServerCapabilities {
			return matrix.ServerCapabilities{Loaded: true, CanSetDisplayName: true, CanSetAvatar: true, CanSetPronouns: true}
		}
		doneCh := make(chan string, 1)
		a.setOwnPronounsFn = func(_ context.Context, summary string) error {
			st.WithLock(func(s *state.Store) { s.Account.Pronouns = summary })
			a.NotifyStateChanged()
			doneCh <- summary
			return nil
		}
		app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 680), nsgotest.Environment(core.Environment{Locale: "en-US"}))
		a.openSettingsTab("profile")
		app.Advance(0)
		if got := app.Find("id:settings-pronouns-input").Text; got != "he/him" {
			t.Fatalf("pronouns input = %q, want he/him", got)
		}
		app.Press("label:Save pronouns")
		select {
		case got := <-doneCh:
			if got != "he/him" {
				t.Fatalf("unchanged save sent %q, want he/him", got)
			}
		case <-time.After(uiWaitLimit):
			t.Fatal("timed out waiting for unchanged pronouns save")
		}
	})
}
