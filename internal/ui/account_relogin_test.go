// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"slices"
	"sync"
	"testing"

	"crychic/internal/hicli"
	"crychic/internal/matrix"
)

type fakeRelogin struct {
	mu        sync.Mutex
	info      *matrix.LoginInfo
	passwords []string
	err       error
}

func (f *fakeRelogin) ReloginInfo(context.Context) (*matrix.LoginInfo, error) {
	return f.info, nil
}

func (f *fakeRelogin) ReloginPassword(_ context.Context, password string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.passwords = append(f.passwords, password)
	return f.err
}

func (f *fakeRelogin) ReloginBrowser(context.Context, *matrix.LoginInfo, func(string) matrix.AuthCallbackCopy, func(string)) error {
	return nil
}

func (f *fakeRelogin) tried() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.passwords)
}

const reloginDialogSel = "role:dialog Sign In Again"

func TestReloginWithPassword(t *testing.T) {
	fake := &fakeRelogin{
		info: &matrix.LoginInfo{SupportsPassword: true, SupportsSSO: true},
		err:  hicli.ErrReloginOtherDevice,
	}
	a, app := newAccountTestApp(t, func(a *App) { a.reloginOverride = fake })
	a.reloginOpen.Set(true)
	app.Settle()
	waitUntil(t, app, "methods shown", func() bool { return slices.Contains(app.Texts(), "Continue in Browser") })

	app.Type(reloginDialogSel+" >> role:textbox >> nth=0", "secret")
	app.Press("id:relogin-password")
	waitUntil(t, app, "refusal explained", func() bool {
		return slices.Contains(app.Texts(), "The server opened a new device instead of this one, so this device cannot be restored. Remove the account and add it again.")
	})
	if !a.reloginOpen.Get() {
		t.Fatal("dialog closed after a failed sign-in")
	}

	fake.mu.Lock()
	fake.err = nil
	fake.mu.Unlock()
	app.Press("id:relogin-password")
	waitUntil(t, app, "signed in", func() bool { return !a.reloginOpen.Get() })
	if got := fake.tried(); !slices.Equal(got, []string{"secret", "secret"}) {
		t.Fatalf("passwords tried = %q", got)
	}
	if got := a.toastText.Get(); got != "Signed in" {
		t.Fatalf("toast = %q", got)
	}
}

func TestReloginBrowserOnly(t *testing.T) {
	fake := &fakeRelogin{info: &matrix.LoginInfo{SupportsOAuth: true}}
	a, app := newAccountTestApp(t, func(a *App) { a.reloginOverride = fake })
	a.reloginOpen.Set(true)
	app.Settle()
	waitUntil(t, app, "browser offered", func() bool { return slices.Contains(app.Texts(), "Continue in Browser") })
	if app.Exists("id:relogin-password") || app.Exists(reloginDialogSel+" >> role:textbox") {
		t.Fatal("password offered by a server that only signs in through the browser")
	}
	app.Press("id:relogin-browser")
	waitUntil(t, app, "signed in", func() bool { return !a.reloginOpen.Get() })
}
