// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

func TestBioErrorI18n(t *testing.T) {
	en := locales.In("en")
	zh := locales.In("zh-Hans")
	if got := formatMatrixError(en, matrix.ErrBioUnsupported); got != en.ErrBioUnsupported() {
		t.Fatalf("en unsupported bio err = %q, want %q", got, en.ErrBioUnsupported())
	}
	if got := formatMatrixError(zh, matrix.ErrBioUnsupported); got != zh.ErrBioUnsupported() {
		t.Fatalf("zh unsupported bio err = %q, want %q", got, zh.ErrBioUnsupported())
	}
}

func TestUserDetailsDialogBioDisplay(t *testing.T) {
	st := loggedInStoreForI18nTest()
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)

	ready := make(chan struct{})
	a.getUserBioFn = func(_ context.Context, userID id.UserID) (matrix.UserBio, error) {
		switch userID {
		case "@bob:example.org":
			defer close(ready)
			return matrix.UserBio{
				HTML:      "<p>Hello <b>Matrix</b></p>",
				PlainText: "Hello Matrix",
			}, nil
		default:
			return matrix.UserBio{}, nil
		}
	}

	app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 680), nsgotest.Environment(core.Environment{Locale: "en-US"}))
	a.userDetailsData.Set(&matrix.UserDetails{
		UserID:      "@bob:example.org",
		DisplayName: "Bob",
		Abbr:        "B",
	})
	a.userDetailsID.Set("@bob:example.org")
	app.Advance(0)
	select {
	case <-ready:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for async GetUserBio")
	}
	for range 10 {
		app.Advance(10 * time.Millisecond)
		if len(app.Query("id:user-details-bio")) > 0 {
			break
		}
	}
	app.Find("id:user-details-bio")
	requireTexts(t, app, "Hello Matrix")

	// Switching to a user with an empty bio hides the bio row.
	a.userDetailsData.Set(&matrix.UserDetails{
		UserID:      "@empty:example.org",
		DisplayName: "Empty",
		Abbr:        "E",
	})
	a.userDetailsID.Set("@empty:example.org")
	for range 5 {
		app.Advance(10 * time.Millisecond)
	}
	if len(app.Query("id:user-details-bio")) != 0 {
		t.Fatal("expected bio row hidden for empty bio")
	}
}

func TestUserDetailsProfileUnavailableNotice(t *testing.T) {
	st := loggedInStoreForI18nTest()
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.getUserBioFn = func(_ context.Context, _ id.UserID) (matrix.UserBio, error) {
		return matrix.UserBio{}, errors.New("M_NOT_FOUND")
	}

	app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 680), nsgotest.Environment(core.Environment{Locale: "en-US"}))

	// Unknown user with no local profile shows the muted Profile unavailable note.
	a.userDetailsData.Set(&matrix.UserDetails{
		UserID:      "@ghost:dead.invalid",
		DisplayName: "@ghost:dead.invalid",
		Abbr:        "G",
	})
	a.userDetailsID.Set("@ghost:dead.invalid")
	waitUntil(t, app, "profile unavailable note shown", func() bool {
		return app.Exists("id:user-details-profile-unavailable")
	})
	requireTexts(t, app, "Profile unavailable")

	// Known room member with local profile hides the note even if remote profile lookup fails.
	a.userDetailsData.Set(&matrix.UserDetails{
		UserID:      "@bob:example.org",
		DisplayName: "Bob",
		Abbr:        "B",
		InRoom:      true,
	})
	a.userDetailsID.Set("@bob:example.org")
	app.Settle()
	if app.Exists("id:user-details-profile-unavailable") {
		t.Fatal("expected Profile unavailable hidden for known room member")
	}
}

func TestAccountSettingsBioCapabilitiesAndEditFlow(t *testing.T) {
	t.Run("hidden when capability disabled", func(t *testing.T) {
		st := loggedInStoreForI18nTest()
		a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
		a.serverCapsFn = func() matrix.ServerCapabilities {
			return matrix.ServerCapabilities{Loaded: true, CanSetDisplayName: true, CanSetAvatar: true, CanSetBio: false}
		}
		app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 680), nsgotest.Environment(core.Environment{Locale: "en-US"}))
		a.openSettingsTab("profile")
		app.Advance(0)
		if len(app.Query("id:settings-bio-input")) != 0 {
			t.Fatal("expected bio input hidden when CanSetBio is false")
		}
	})

	t.Run("read-only when capability disabled with existing bio", func(t *testing.T) {
		st := loggedInStoreForI18nTest()
		st.WithLock(func(s *state.Store) { s.Account.Bio = "Read-only bio text" })
		a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
		a.serverCapsFn = func() matrix.ServerCapabilities {
			return matrix.ServerCapabilities{Loaded: true, CanSetDisplayName: true, CanSetAvatar: true, CanSetBio: false}
		}
		app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 680), nsgotest.Environment(core.Environment{Locale: "en-US"}))
		a.openSettingsTab("profile")
		app.Advance(0)
		if len(app.Query("id:settings-bio-input")) != 0 {
			t.Fatal("expected bio input hidden when CanSetBio is false")
		}
		app.Find("text:Read-only bio text")
	})

	t.Run("editable flow and zero layout shift on error", func(t *testing.T) {
		st := loggedInStoreForI18nTest()
		a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
		a.serverCapsFn = func() matrix.ServerCapabilities {
			return matrix.ServerCapabilities{Loaded: true, CanSetDisplayName: true, CanSetAvatar: true, CanSetBio: true}
		}

		var mu sync.Mutex
		var nextErr error
		doneCh := make(chan string, 4)
		a.setOwnBioFn = func(_ context.Context, bio string) error {
			mu.Lock()
			err := nextErr
			mu.Unlock()
			if err == nil {
				st.WithLock(func(s *state.Store) { s.Account.Bio = bio })
				a.NotifyStateChanged()
			}
			doneCh <- bio
			return err
		}

		app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 680), nsgotest.Environment(core.Environment{Locale: "en-US"}))
		a.openSettingsTab("profile")
		app.Advance(0)

		app.Find("id:settings-bio-input")

		app.Type("id:settings-bio-input", "Building Crychic")
		app.Advance(0)
		app.Press("label:Save bio")
		select {
		case got := <-doneCh:
			if got != "Building Crychic" {
				t.Fatalf("saved bio = %q, want %q", got, "Building Crychic")
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for save bio")
		}
		for range 10 {
			app.Advance(10 * time.Millisecond)
			if a.toastText.Get() == "Bio updated" {
				break
			}
		}
		if got := a.toastText.Get(); got != "Bio updated" {
			t.Fatalf("save toast = %q, want Bio updated", got)
		}

		// Clear bio sends empty string.
		app.Press("label:Clear bio")
		select {
		case got := <-doneCh:
			if got != "" {
				t.Fatalf("clear bio = %q, want empty", got)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for clear bio")
		}
		for range 10 {
			app.Advance(10 * time.Millisecond)
			if a.toastText.Get() == "Bio cleared" {
				break
			}
		}

		// Unsupported homeserver error displays inline without shifting layout.
		mu.Lock()
		nextErr = matrix.ErrBioUnsupported
		mu.Unlock()
		app.Type("id:settings-bio-input", "Retry bio")
		app.Advance(0)
		matrixIDBeforeErr := app.Find("text:Matrix ID").WindowFrame()
		app.Press("label:Save bio")
		select {
		case <-doneCh:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for unsupported bio error")
		}
		for range 10 {
			app.Advance(10 * time.Millisecond)
			if len(app.Query("id:settings-bio-error")) > 0 {
				break
			}
		}
		if got := app.Find("id:settings-bio-error").Text; !strings.Contains(got, "does not support profile bios") {
			t.Fatalf("bio error text = %q", got)
		}
		matrixIDAfterErr := app.Find("text:Matrix ID").WindowFrame()
		if matrixIDBeforeErr.Origin.Y != matrixIDAfterErr.Origin.Y {
			t.Fatalf("layout shifted when bio error appeared: before=%.1f after=%.1f", matrixIDBeforeErr.Origin.Y, matrixIDAfterErr.Origin.Y)
		}
	})
}
