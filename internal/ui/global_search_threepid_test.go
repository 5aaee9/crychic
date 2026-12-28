// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo/nsgotest"

	"crychic/internal/matrix/identity"
	"crychic/internal/state"
)

func newThreePIDSearchTestApp(t *testing.T, mode state.IdentityServerMode) (*App, *fakeIdentityDiscoveryAPI, *nsgotest.App) {
	t.Helper()
	a, app, _ := newRedesignedSearchTestApp(t)
	cfg := state.IdentityServerState{Mode: mode}
	if mode == state.IdentityServerConfigured {
		cfg.BaseURL = "https://vector.im"
	}
	a.identityServerAPI = &fakeIdentityServerAPI{cfg: cfg}
	disc := newFakeIdentityDiscoveryAPI()
	a.identityDiscoveryAPI = disc
	a.NotifyStateChanged()
	app.Settle()
	return a, disc, app
}

func TestPeopleSearchFindsPersonByEmail(t *testing.T) {
	a, disc, app := newThreePIDSearchTestApp(t, state.IdentityServerConfigured)
	disc.mappings[identity.ThreePID{Medium: identity.ThreePIDEmail, Address: "dana@example.org"}] = "@dana:example.org"
	disc.mappings[identity.ThreePID{Medium: identity.ThreePIDPhone, Address: "819012345678"}] = "@erin:example.org"

	a.openStartDirectChat()
	app.Settle()
	if a.globalSearchMode.Get() != palettePeople {
		t.Fatalf("mode = %v, want People", a.globalSearchMode.Get())
	}
	app.Find("id:global-search >> text:Search people, email addresses or phone numbers")

	app.Type("id:global-search-input", "dana@Example.ORG")
	app.Advance(globalSearchDebounce)
	waitUntil(t, app, "email match listed", func() bool {
		return app.Exists("id:global-search >> text:@dana:example.org") && app.Exists("id:global-search >> text:dana@example.org")
	})

	a.globalSearchQuery.Set("")
	app.Settle()
	app.Type("id:global-search-input", "+81 90-1234-5678")
	app.Advance(globalSearchDebounce)
	waitUntil(t, app, "phone match listed", func() bool {
		return app.Exists("id:global-search >> text:@erin:example.org") && app.Exists("id:global-search >> text:+819012345678")
	})
}

func TestPeopleSearchThreePIDNeedsIdentityServer(t *testing.T) {
	a, disc, app := newThreePIDSearchTestApp(t, state.IdentityServerUnset)

	a.openStartDirectChat()
	app.Settle()
	app.Find("id:global-search >> text:Search people")
	app.Type("id:global-search-input", "dana@example.org")
	app.Settle()
	app.Press("text:Connect an identity server to find dana@example.org")
	app.Settle()
	if a.globalSearchOpen.Get() || !a.settingsOpen.Get() || a.settingsTab.Get() != "account" {
		t.Fatalf("palette=%v settings=%v tab=%q, want Account settings", a.globalSearchOpen.Get(), a.settingsOpen.Get(), a.settingsTab.Get())
	}
	if disc.lookupCalls != 0 {
		t.Fatalf("lookups = %d without an identity server, want 0", disc.lookupCalls)
	}
}

func TestPeopleSearchThreePIDTermsReturnToSearch(t *testing.T) {
	a, disc, app := newThreePIDSearchTestApp(t, state.IdentityServerConfigured)
	disc.lookupErr = &identity.IdentityTermsRequiredError{
		ServerURL: "https://vector.im",
		Policies:  []identity.IdentityPolicy{{ID: "privacy", Version: "1", Name: "Privacy Policy", URL: "https://vector.im/privacy"}},
	}
	disc.mappings[identity.ThreePID{Medium: identity.ThreePIDEmail, Address: "dana@example.org"}] = "@dana:example.org"

	a.openStartDirectChat()
	app.Settle()
	app.Type("id:global-search-input", "dana@example.org")
	app.Advance(globalSearchDebounce)
	const accept = "text:Accept the identity server's terms to find dana@example.org"
	waitUntil(t, app, "terms action listed", func() bool { return app.Exists(accept) })
	if slices.Contains(app.Texts(), "@dana:example.org") {
		t.Fatal("match listed before the terms were accepted")
	}

	app.Press(accept)
	waitUntil(t, app, "terms prompt opens", func() bool { return slices.Contains(app.Texts(), "Identity Server Terms") })
	disc.mu.Lock()
	disc.lookupErr = nil
	disc.mu.Unlock()
	app.Press("id:identity-terms-agree")
	app.Settle()
	app.Advance(globalSearchDebounce)
	waitUntil(t, app, "search reopens with the match", func() bool {
		return a.globalSearchOpen.Get() && a.globalSearchMode.Get() == palettePeople &&
			a.globalSearchQuery.Get() == "dana@example.org" && app.Exists("id:global-search >> text:@dana:example.org")
	})
}
