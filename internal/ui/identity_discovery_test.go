// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/id"

	"crychic/internal/matrix"
	"crychic/internal/matrix/identity"
	"crychic/internal/state"
)

type fakeIdentityDiscoveryAPI struct {
	mu          sync.Mutex
	mappings    map[identity.ThreePID]id.UserID
	lookupErr   error
	lookupGate  chan struct{}
	lookupCalls int
	validated   map[string]bool
	bindTarget  map[string]identity.ThreePID
	unbindErr   error
	unbindCalls []identity.ThreePID
}

func newFakeIdentityDiscoveryAPI() *fakeIdentityDiscoveryAPI {
	return &fakeIdentityDiscoveryAPI{
		mappings:   map[identity.ThreePID]id.UserID{},
		validated:  map[string]bool{},
		bindTarget: map[string]identity.ThreePID{},
	}
}

func (f *fakeIdentityDiscoveryAPI) LookupThreePIDs(_ context.Context, items []identity.ThreePID, _ string) (map[identity.ThreePID]id.UserID, error) {
	f.mu.Lock()
	gate := f.lookupGate
	f.lookupCalls++
	f.mu.Unlock()
	if gate != nil {
		<-gate
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.lookupErr != nil {
		return nil, f.lookupErr
	}
	out := make(map[identity.ThreePID]id.UserID)
	for _, p := range items {
		if uid, ok := f.mappings[p]; ok {
			out[p] = uid
		}
	}
	return out, nil
}

func (f *fakeIdentityDiscoveryAPI) LookupThreePID(ctx context.Context, medium identity.ThreePIDMedium, address, locale string) (id.UserID, error) {
	p := identity.ThreePID{Medium: medium, Address: address}
	m, err := f.LookupThreePIDs(ctx, []identity.ThreePID{p}, locale)
	return m[p], err
}

func (f *fakeIdentityDiscoveryAPI) RequestIdentityEmailValidation(_ context.Context, email, _ string) (*identity.ThreePIDValidation, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.bindTarget["IS-E"] = identity.ThreePID{Medium: identity.ThreePIDEmail, Address: email}
	return &identity.ThreePIDValidation{ClientSecret: "IS-E", SID: "sid-e"}, nil
}

func (f *fakeIdentityDiscoveryAPI) RequestIdentityPhoneValidation(_ context.Context, phone, _ string) (*identity.ThreePIDValidation, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	addr := phone
	if len(addr) > 0 && addr[0] == '+' {
		addr = addr[1:]
	}
	f.bindTarget["IS-P"] = identity.ThreePID{Medium: identity.ThreePIDPhone, Address: addr}
	return &identity.ThreePIDValidation{ClientSecret: "IS-P", SID: "sid-p"}, nil
}

func (f *fakeIdentityDiscoveryAPI) SubmitIdentityPhoneCode(_ context.Context, v *identity.ThreePIDValidation, code, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if code != "123456" {
		return identity.ErrThreePIDCodeInvalid
	}
	f.validated[v.ClientSecret] = true
	return nil
}

func (f *fakeIdentityDiscoveryAPI) BindThreePID(_ context.Context, v *identity.ThreePIDValidation, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.validated[v.ClientSecret] {
		return identity.ErrThreePIDNotValidated
	}
	p := f.bindTarget[v.ClientSecret]
	f.mappings[p] = "@alice:example.org"
	return nil
}

func (f *fakeIdentityDiscoveryAPI) UnbindThreePID(_ context.Context, p identity.ThreePID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.unbindCalls = append(f.unbindCalls, p)
	if f.unbindErr != nil {
		return f.unbindErr
	}
	delete(f.mappings, p)
	return nil
}

func TestAccountThreePIDDiscoveryBindUnbindAndRollback(t *testing.T) {
	email := identity.ThreePID{Medium: identity.ThreePIDEmail, Address: "alice@example.org"}
	phone := identity.ThreePID{Medium: identity.ThreePIDPhone, Address: "447700900000"}
	threePIDs := newFakeThreePIDs(email, phone)
	idAPI := &fakeIdentityServerAPI{
		cfg: state.IdentityServerState{Mode: state.IdentityServerConfigured, BaseURL: "https://vector.im"},
	}
	disc := newFakeIdentityDiscoveryAPI()
	disc.mappings[phone] = "@alice:example.org"

	a, app := newAccountTestApp(t, withThreePIDs(threePIDs), func(a *App) {
		// Even if CanChangeThreePIDs is false, discovery controls remain independent.
		a.serverCapsFn = func() matrix.ServerCapabilities { return matrix.ServerCapabilities{CanChangeThreePIDs: false} }
		a.identityServerAPI = idAPI
		a.identityDiscoveryAPI = disc
	})
	waitUntil(t, app, "discovery loaded", func() bool {
		return a.threePIDDiscovery() != nil
	})

	requireTexts(t, app, "Not discoverable on identity server", "Discoverable on identity server")
	emailSwitch := "label:Share alice@example.org on identity server"
	phoneSwitch := "label:Share +447700900000 on identity server"
	if app.Find(emailSwitch).Props.Checked {
		t.Fatal("email switch should initially be unchecked")
	}
	if !app.Find(phoneSwitch).Props.Checked {
		t.Fatal("phone switch should initially be checked")
	}

	// 1. Turning phone off with no-support rolls back to checked and shows localized error toast.
	disc.unbindErr = identity.ErrThreePIDUnbindUnsupported
	app.Press(phoneSwitch)
	waitUntil(t, app, "unbind error toast", func() bool {
		return a.toastText.Get() == "Could not stop sharing: Your server does not support removing this address from the identity server"
	})
	if !app.Find(phoneSwitch).Props.Checked {
		t.Fatal("phone switch should stay checked when unbind fails")
	}

	// 2. Unbind succeeds and flips switch off.
	disc.unbindErr = nil
	app.Press(phoneSwitch)
	waitUntil(t, app, "phone unbound", func() bool {
		return !app.Find(phoneSwitch).Props.Checked
	})
	if got := a.toastText.Get(); got != "+447700900000 is no longer discoverable" {
		t.Fatalf("toast = %q", got)
	}

	// 3. Turning email on opens bind dialog -> send link -> not validated -> confirm -> bound.
	app.Press(emailSwitch)
	app.Settle()
	requireTexts(t, app, "Share on Identity Server", "Send Link")
	app.Press("id:account-bind-threepid-confirm")
	waitUntil(t, app, "email link sent", func() bool {
		return slices.Contains(app.Texts(), "Open the link sent to alice@example.org, then continue.")
	})
	app.Press("id:account-bind-threepid-confirm")
	waitUntil(t, app, "not validated error", func() bool {
		return slices.Contains(app.Texts(), "This address has not been confirmed yet")
	})
	disc.mu.Lock()
	disc.validated["IS-E"] = true
	disc.mu.Unlock()
	app.Press("id:account-bind-threepid-confirm")
	waitUntil(t, app, "email bound", func() bool {
		return app.Find(emailSwitch).Props.Checked && a.threePID.binding.Get() == nil
	})
	if got := a.toastText.Get(); got != "alice@example.org is now discoverable" {
		t.Fatalf("toast = %q", got)
	}

	// 4. Disconnecting identity server hides discovery switches without deleting account addresses.
	idAPI.mu.Lock()
	idAPI.cfg = state.IdentityServerState{Mode: state.IdentityServerDisabled}
	idAPI.mu.Unlock()
	a.NotifyStateChanged()
	app.Settle()
	requireTexts(t, app, "alice@example.org", "+447700900000")
	if app.Exists(emailSwitch) || app.Exists(phoneSwitch) {
		t.Fatal("discovery switches should hide when identity server is disconnected")
	}
}

func TestAccountThreePIDDiscoveryUnknownStatusDisablesSwitch(t *testing.T) {
	email := identity.ThreePID{Medium: identity.ThreePIDEmail, Address: "alice@example.org"}
	threePIDs := newFakeThreePIDs(email)
	idAPI := &fakeIdentityServerAPI{
		cfg: state.IdentityServerState{Mode: state.IdentityServerConfigured, BaseURL: "https://vector.im"},
	}
	disc := newFakeIdentityDiscoveryAPI()
	disc.lookupErr = errors.New("network error")

	_, app := newAccountTestApp(t, withThreePIDs(threePIDs), func(a *App) {
		a.identityServerAPI = idAPI
		a.identityDiscoveryAPI = disc
	})
	waitUntil(t, app, "unknown discovery status", func() bool {
		return slices.Contains(app.Texts(), "Discovery status unknown")
	})
	sw := app.Find("label:Share alice@example.org on identity server")
	if !sw.Props.Disabled || sw.Props.Checked {
		t.Fatalf("unknown switch props = checked:%v disabled:%v, want false/true", sw.Props.Checked, sw.Props.Disabled)
	}
	// Removal button remains independent and enabled.
	if !app.Exists("id:account-remove-alice@example.org") {
		t.Fatal("independent remove button should remain available")
	}
}

func TestInviteDialogEmailLookupPreviewAndStaleSuppression(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		idAPI := &fakeIdentityServerAPI{
			cfg: state.IdentityServerState{Mode: state.IdentityServerConfigured, BaseURL: "https://vector.im"},
		}
		disc := newFakeIdentityDiscoveryAPI()
		disc.mappings[identity.ThreePID{Medium: identity.ThreePIDEmail, Address: "alice@example.org"}] = "@alice:example.org"

		a, app := newMutualRoomsUITestApp(t, "en-US")
		a.identityServerAPI = idAPI
		a.identityDiscoveryAPI = disc

		a.openInviteDialog("!r1:example.org")
		app.Settle()

		// Partial/non-email text does not trigger lookup or show button.
		app.Type("id:invite-target-entry >> role:textbox >> nth=0", "alice@exam")
		app.Settle()
		if app.Exists("id:invite-lookup-btn") || disc.lookupCalls != 0 {
			t.Fatalf("partial email should not offer or fire lookup: calls=%d", disc.lookupCalls)
		}

		// Complete email offers explicit Look Up button and renders matched user pill.
		app.Clear("id:invite-target-entry >> role:textbox >> nth=0")
		app.Type("id:invite-target-entry >> role:textbox >> nth=0", "alice@example.org")
		app.Settle()
		if !app.Exists("id:invite-lookup-btn") || disc.lookupCalls != 0 {
			t.Fatalf("complete email should show lookup button without silent call: calls=%d", disc.lookupCalls)
		}
		app.Press("id:invite-lookup-btn")
		waitUntil(t, app, "matched user preview", func() bool {
			return slices.Contains(app.Texts(), "Matched account") && app.Exists("id:invite-lookup-pill")
		})

		// Stale suppression: start a gated lookup for alice@example.org, change input to bob@example.org before it resolves.
		gate := make(chan struct{})
		disc.mu.Lock()
		disc.lookupGate = gate
		disc.mu.Unlock()
		app.Press("id:invite-lookup-btn")
		app.Settle()
		app.Clear("id:invite-target-entry >> role:textbox >> nth=0")
		app.Type("id:invite-target-entry >> role:textbox >> nth=0", "bob@example.org")
		app.Settle()
		close(gate)
		synctest.Wait()
		app.Settle()
		if app.Exists("id:invite-lookup-pill") {
			t.Fatal("stale lookup result should not reappear after input changed")
		}

		// Lookup for unmatched email shows clear fallback message in both locales.
		disc.mu.Lock()
		disc.lookupGate = nil
		disc.mu.Unlock()
		app.Press("id:invite-lookup-btn")
		waitUntil(t, app, "not found preview", func() bool {
			return slices.Contains(app.Texts(), "No Matrix account found. An email invitation will be sent.")
		})
		app.SetEnvironment(core.Environment{Locale: "zh-Hans"})
		app.Settle()
		requireTexts(t, app, "查找", "未找到关联的 Matrix 账号，将发送邮件邀请。")
	})
}
