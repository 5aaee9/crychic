// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/matrix/identity"
	"crychic/internal/state"
)

type fakeIdentityServerAPI struct {
	mu              sync.Mutex
	cfg             state.IdentityServerState
	requireTerms    bool
	policies        []identity.IdentityPolicy
	connectErr      error
	acceptErr       error
	disconnectErr   error
	connectCalls    []string
	acceptedURLs    []string
	disconnectCalls int
}

func (f *fakeIdentityServerAPI) IdentityServerState() state.IdentityServerState {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.cfg
}

func (f *fakeIdentityServerAPI) ConnectIdentityServer(_ context.Context, rawURL, _ string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.connectCalls = append(f.connectCalls, rawURL)
	if f.connectErr != nil {
		return "", f.connectErr
	}
	base, err := identity.NormalizeIdentityServerURL(rawURL)
	if err != nil {
		return "", err
	}
	if f.requireTerms {
		return "", &identity.IdentityTermsRequiredError{
			ServerURL: base,
			Policies:  slices.Clone(f.policies),
		}
	}
	f.cfg.Mode = state.IdentityServerConfigured
	f.cfg.BaseURL = base
	return base, nil
}

func (f *fakeIdentityServerAPI) AcceptIdentityTerms(_ context.Context, _ string, urls []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.acceptErr != nil {
		return f.acceptErr
	}
	f.acceptedURLs = append(f.acceptedURLs, urls...)
	f.requireTerms = false
	return nil
}

func (f *fakeIdentityServerAPI) DisconnectIdentityServer(_ context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.disconnectCalls++
	if f.disconnectErr != nil {
		return f.disconnectErr
	}
	f.cfg.Mode = state.IdentityServerDisabled
	f.cfg.BaseURL = ""
	return nil
}

func newIdentitySettingsTestApp(t *testing.T, api *fakeIdentityServerAPI) (*App, *nsgotest.App) {
	t.Helper()
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account = state.AccountState{
			Initialized: true,
			LoggedIn:    true,
			Verified:    true,
			UserID:      "@alice:example.org",
			DisplayName: "Alice",
			SyncStatus:  "ok",
		}
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.identityServerAPI = api
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 760))
	app.Advance(0)
	a.openSettingsTab("privacy")
	app.Settle()
	return a, app
}

func TestIdentityServerSettingsConnectTermsAndDisconnect(t *testing.T) {
	api := &fakeIdentityServerAPI{
		cfg: state.IdentityServerState{
			Mode:         state.IdentityServerUnset,
			SuggestedURL: "https://vector.im",
		},
		requireTerms: true,
		policies: []identity.IdentityPolicy{
			{ID: "privacy_policy", Version: "1.0", Name: "Privacy Policy", URL: "https://vector.im/privacy"},
		},
	}
	a, app := newIdentitySettingsTestApp(t, api)

	requireTexts(t, app, "Identity Server", "Suggested by Your Server", "https://vector.im", "Use", "Connect Identity Server")

	// Clicking Use triggers terms prompt without connecting yet.
	app.Press("id:identity-server-use-suggested")
	waitUntil(t, app, "terms dialog opens", func() bool {
		return slices.Contains(app.Texts(), "Identity Server Terms")
	})
	requireTexts(t, app, "Privacy Policy", "https://vector.im/privacy", "Agree")

	// Cancel leaves server disconnected.
	app.Press("role:dialog Identity Server Terms >> text:Cancel")
	app.Settle()
	if api.IdentityServerState().Mode == state.IdentityServerConfigured {
		t.Fatal("server should remain disconnected after canceling terms")
	}

	// Re-open terms via manual connect dialog and accept.
	app.Press("id:identity-server-open-connect")
	app.Settle()
	app.Type("id:identity-server-entry >> role:textbox >> nth=0", "vector.im")
	app.Settle()
	app.Press("id:identity-server-connect")
	waitUntil(t, app, "terms dialog opens again", func() bool {
		return slices.Contains(app.Texts(), "Identity Server Terms")
	})
	app.Press("id:identity-terms-agree")
	waitUntil(t, app, "connected after agreeing", func() bool {
		return slices.Contains(app.Texts(), "Connected Server") && slices.Contains(app.Texts(), "Disconnect")
	})
	if len(api.acceptedURLs) != 1 || api.acceptedURLs[0] != "https://vector.im/privacy" {
		t.Fatalf("acceptedURLs = %v", api.acceptedURLs)
	}

	// Locale switch updates labels cleanly.
	app.SetEnvironment(core.Environment{Locale: "zh-Hans"})
	app.Settle()
	requireTexts(t, app, "身份服务器", "已连接服务器", "断开连接")

	// Disconnect clears connection.
	app.SetEnvironment(core.Environment{Locale: "en"})
	app.Settle()
	app.Press("id:identity-server-disconnect")
	waitUntil(t, app, "disconnected", func() bool {
		return api.IdentityServerState().Mode == state.IdentityServerDisabled && slices.Contains(app.Texts(), "Connect Identity Server")
	})
	if got := a.toastText.Get(); got != "Disconnected from identity server" {
		t.Fatalf("toast = %q", got)
	}
}

func TestIdentityServerSettingsPreservesInputOnLocaleSwitchAndError(t *testing.T) {
	api := &fakeIdentityServerAPI{
		connectErr: identity.ErrIdentityServerUnavailable,
	}
	_, app := newIdentitySettingsTestApp(t, api)

	app.Press("id:identity-server-open-connect")
	app.Settle()
	app.Type("id:identity-server-entry >> role:textbox >> nth=0", "id.example.org")
	app.Settle()
	app.SetEnvironment(core.Environment{Locale: "zh-Hans"})
	app.Settle()
	requireTexts(t, app, "身份服务器", "服务器地址", "连接")

	app.Press("id:identity-server-connect")
	waitUntil(t, app, "error shown in zh-Hans", func() bool {
		return slices.Contains(app.Texts(), "该服务器不是兼容的身份服务器")
	})
	if len(api.connectCalls) != 1 || api.connectCalls[0] != "id.example.org" {
		t.Fatalf("connectCalls = %v, want [id.example.org]", api.connectCalls)
	}

	// Verify English error formatting as well.
	en := locales.In("en")
	if got := formatMatrixError(en, identity.ErrIdentityServerNotConfigured); got != "No identity server is configured" {
		t.Fatalf("ErrIdentityServerNotConfigured = %q", got)
	}
	if got := formatMatrixError(en, errors.New("boom")); got != "boom" {
		t.Fatalf("generic error = %q", got)
	}
}
