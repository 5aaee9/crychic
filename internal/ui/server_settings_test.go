// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/matrix"
	"crychic/internal/matrix/calls"
	"crychic/internal/state"
)

func newServerSettingsTestApp(t *testing.T, fetch func(ctx context.Context, serverName string) (matrix.ServerInfo, error)) (*App, *nsgotest.App) {
	t.Helper()
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account = state.AccountState{
			Initialized:   true,
			LoggedIn:      true,
			Verified:      true,
			UserID:        "@alice:example.org",
			DisplayName:   "Alice",
			HomeserverURL: "https://matrix.example.org",
			SyncStatus:    "ok",
		}
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, developerPrefs()), st)
	a.fetchServerInfoFn = fetch
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 900))
	app.Advance(0)
	return a, app
}

func TestServerSettingsShowsDetails(t *testing.T) {
	var fetches atomic.Int32
	a, app := newServerSettingsTestApp(t, func(context.Context, string) (matrix.ServerInfo, error) {
		fetches.Add(1)
		return matrix.ServerInfo{
			ServerName:    "example.org",
			HomeserverURL: "https://matrix.example.org",
			Discovery:     &matrix.ServerDiscovery{},
			Software:      &matrix.ServerSoftware{Name: "Synapse", Version: "1.120.0"},
			Versions: &matrix.ServerVersions{
				Spec:             []string{"v1.12", "v1.11"},
				UnstableFeatures: []string{"org.matrix.msc3916", "org.matrix.msc4133"},
			},
			RTC: matrix.ServerRTC{Support: calls.RTCSupport{API: calls.RTCUnstable}, MediaChecked: true, Media: []string{"wss://media.example.org"}},
			Capabilities: &matrix.ServerCapabilityInfo{
				DefaultRoomVersion: "10",
				RoomVersions:       []matrix.ServerRoomVersion{{Version: "9", Stable: true}, {Version: "10", Stable: true}, {Version: "org.matrix.msc4289", Stable: false}},
				SetDisplayName:     true,
				UploadSizeLimit:    100 * 1024 * 1024,
			},
			Auth: &matrix.ServerAuth{OAuth: true, Password: true, AccountManagementURL: "https://auth.example.org/account"},
			Support: &matrix.ServerSupport{
				Contacts:    []matrix.ServerContact{{MatrixID: "@admin:example.org", Role: matrix.ServerContactRoleAdmin}, {Email: "abuse@example.org", Role: "org.example.abuse"}},
				SupportPage: "https://example.org/help",
			},
			Endpoints: []matrix.ServerEndpoint{
				{Path: "/_matrix/client/versions", Status: 200, Body: "{\n  \"versions\": [\"v1.12\"]\n}"},
				{Path: "/_matrix/client/v3/capabilities", Status: 500, Body: "{\n  \"errcode\": \"M_UNKNOWN\"\n}", Err: "M_UNKNOWN (HTTP 500)"},
				{Path: "/_matrix/federation/v1/version", Err: "connection refused"},
			},
		}, nil
	})

	a.openSettingsTab("profile")
	app.Settle()
	app.Press("text:Account >> nth=0")
	app.Settle()
	app.Press("id:settings-server-row")
	waitUntil(t, app, "server details loaded", func() bool { return slices.Contains(app.Texts(), "Synapse 1.120.0") })

	requireTexts(t, app,
		"example.org", "https://matrix.example.org", "Connection Security", "HTTPS · Certificate not yet verified", "None",
		"v1.12", "2 features", "Voice Calls", "Call Signaling", "Experimental", "Media Service", "Discovered", "Sticky Events", "Delayed Events",
		"10", "9, 10", "org.matrix.msc4289", "100.0 MB",
		"OAuth 2.0 · Password", "https://auth.example.org/account",
		"Administrator", "@admin:example.org", "org.example.abuse", "abuse@example.org", "https://example.org/help",
	)
	app.Press("id:server-contact-pill")
	app.Settle()
	if got := a.userDetailsID.Get(); got != "@admin:example.org" {
		t.Fatalf("contact pill opened details for %q", got)
	}
	a.userDetailsID.Set("")
	app.Settle()
	if got := len(app.Query("text:Allowed")); got != 1 {
		t.Fatalf("Allowed rows = %d, want 1", got)
	}
	if got := len(app.Query("text:Not allowed")); got != 3 {
		t.Fatalf("Not allowed rows = %d, want 3", got)
	}
	requireTexts(t, app, "Forget Rooms on Leave", "Disabled")

	featureList := "org.matrix.msc3916\norg.matrix.msc4133"
	if slices.Contains(app.Texts(), featureList) {
		t.Fatal("feature list visible before expanding")
	}
	app.Press("text:Unstable Features")
	app.Settle()
	requireTexts(t, app, featureList)

	if slices.Contains(app.Texts(), "/_matrix/client/versions") {
		t.Fatal("endpoints visible before expanding")
	}
	app.Press("text:3 endpoints")
	app.Settle()
	requireTexts(t, app, "/_matrix/client/versions", "200", "500 · M_UNKNOWN (HTTP 500)", "connection refused")
	app.Press(`text:"/_matrix/client/versions"`)
	app.Settle()
	requireTexts(t, app, "{\n  \"versions\": [\"v1.12\"]\n}")
	a.dismissModal("source-doc")
	app.Settle()
	app.Press(`text:"/_matrix/federation/v1/version"`)
	app.Settle()
	if d, _ := modalPayload[*sourceDoc](a, "source-doc"); d == nil || d.Body != "connection refused" {
		t.Fatalf("source dialog = %+v, want the error of a request without a response", d)
	}
	a.dismissModal("source-doc")
	app.Settle()

	// A refresh keeps expanded lists and refetches.
	app.Press("label:Refresh server details")
	waitUntil(t, app, "refetched", func() bool { return fetches.Load() >= 2 && len(app.Query("label:Refresh server details")) == 1 })
	requireTexts(t, app, featureList, "/_matrix/client/versions")
}

func TestServerSettingsVisibleWithoutDeveloperMode(t *testing.T) {
	a, app := newServerSettingsTestApp(t, func(context.Context, string) (matrix.ServerInfo, error) {
		return matrix.ServerInfo{ServerName: "example.org", HomeserverURL: "https://matrix.example.org"}, nil
	})
	a.setDeveloperMode(false)

	a.openSettingsTab("account")
	app.Settle()
	app.Press("id:settings-server-row")
	waitUntil(t, app, "server details loaded", func() bool { return slices.Contains(app.Texts(), "https://matrix.example.org") })
	app.Press("label:Back")
	app.Settle()
	app.Find("id:settings-server-row")
}

func TestServerSettingsFindings(t *testing.T) {
	versions := "{\n  \"versions\": [\"v1.12\"]\n}"
	healthy := atomic.Bool{}
	a, app := newServerSettingsTestApp(t, func(context.Context, string) (matrix.ServerInfo, error) {
		info := matrix.ServerInfo{
			ServerName:    "example.org",
			HomeserverURL: "https://matrix.example.org",
			Versions:      &matrix.ServerVersions{},
			RTC:           matrix.ServerRTC{Support: calls.RTCSupport{Missing: []calls.RTCFeature{calls.RTCFeatureMatrixRTC}}},
			Endpoints:     []matrix.ServerEndpoint{{Path: "/_matrix/client/versions", Status: 200, Body: versions}},
		}
		if healthy.Load() {
			info.Versions.SlidingSync = true
			info.RTC = matrix.ServerRTC{Support: calls.RTCSupport{API: calls.RTCStable}}
		}
		return info, nil
	})

	a.openSettingsTab("server")
	waitUntil(t, app, "server details loaded", func() bool { return slices.Contains(app.Texts(), "example.org") })
	requireTexts(t, app, "Possible Issues", "Calls unavailable", "The server does not offer call signaling", "Slower sync")
	app.Press("text:Calls unavailable")
	app.Settle()
	if d, _ := modalPayload[*sourceDoc](a, "source-doc"); d == nil || d.Body != versions {
		t.Fatalf("source dialog = %+v, want the /versions response", d)
	}
	a.dismissModal("source-doc")
	app.Settle()

	healthy.Store(true)
	app.Press("label:Refresh server details")
	waitUntil(t, app, "findings cleared", func() bool { return !slices.Contains(app.Texts(), "Possible Issues") })
}

func TestServerSettingsUnknownParts(t *testing.T) {
	a, app := newServerSettingsTestApp(t, func(context.Context, string) (matrix.ServerInfo, error) {
		return matrix.ServerInfo{ServerName: "example.org", HomeserverURL: "https://matrix.example.org"}, nil
	})

	a.openSettingsTab("server")
	waitUntil(t, app, "server details loaded", func() bool { return slices.Contains(app.Texts(), "example.org") })

	// Federation address, software, identity server, spec versions,
	// features, default room version, stable room versions, upload limit,
	// four permissions, forget-on-leave, three call features, sign-in methods and contacts.
	if got := len(app.Query("text:Unknown")); got != 18 {
		t.Fatalf("Unknown values = %d, want 18; texts %v", got, app.Texts())
	}
	if got := len(app.Query("text:Manage Account")); got != 0 {
		t.Fatalf("Manage Account rows = %d, want 0", got)
	}
}

func TestServerSettingsLocalizedAndProfileMovesHomeserver(t *testing.T) {
	a, app := newServerSettingsTestApp(t, func(context.Context, string) (matrix.ServerInfo, error) {
		return matrix.ServerInfo{ServerName: "example.org", HomeserverURL: "https://matrix.example.org"}, nil
	})

	a.openSettingsTab("profile")
	app.Settle()
	if slices.Contains(app.Texts(), "Homeserver") {
		t.Fatal("Homeserver row still on the Profile page")
	}

	app.SetEnvironment(core.Environment{Locale: "zh-Hans"})
	a.openSettingsTab("server")
	waitUntil(t, app, "server details loaded", func() bool { return slices.Contains(app.Texts(), "example.org") })
	requireTexts(t, app, "服务器", "概览", "主服务器", "连接安全", "HTTPS · 证书待验证", "未知")
}

func TestUserDetailsOpensServerDetails(t *testing.T) {
	var remoteFetches atomic.Int32
	a, app := newServerSettingsTestApp(t, func(_ context.Context, serverName string) (matrix.ServerInfo, error) {
		if serverName == "" {
			return matrix.ServerInfo{ServerName: "example.org", HomeserverURL: "https://matrix.example.org"}, nil
		}
		remoteFetches.Add(1)
		return matrix.ServerInfo{
			ServerName:     serverName,
			HomeserverURL:  "https://matrix." + serverName,
			Remote:         true,
			FederationHost: "matrix." + serverName + ":443",
			Software:       &matrix.ServerSoftware{Name: "Conduit", Version: "0.9"},
		}, nil
	})
	openUser := func(uid id.UserID) {
		a.userDetailsData.Set(&matrix.UserDetails{UserID: uid, DisplayName: "Bob", Abbr: "B"})
		a.userDetailsID.Set(uid)
		app.Settle()
	}

	openUser("@bob:remote.org")
	app.Press(`role:dialog >> text:"Server"`)
	waitUntil(t, app, "remote server loaded", func() bool { return slices.Contains(app.Texts(), "Conduit 0.9") })
	requireTexts(t, app, "https://matrix.remote.org", "matrix.remote.org:443")
	if app.Exists(`text:"Connection Security"`) {
		t.Fatal("account connection security shown for a remote server")
	}
	if app.Exists(`text:"Capabilities"`) {
		t.Fatal("capabilities shown for a remote server")
	}
	if n := remoteFetches.Load(); n != 1 {
		t.Fatalf("remote fetches = %d, want 1", n)
	}
	a.dismissModal("server-details")
	a.userDetailsID.Set("")
	app.Settle()

	// The account's own server opens on the Server settings tab instead.
	openUser("@carol:example.org")
	app.Press(`role:dialog >> text:"Server"`)
	app.Settle()
	if srv, _ := modalPayload[string](a, "server-details"); a.userDetailsID.Get() != "" || !a.settingsOpen.Get() || a.settingsTab.Get() != "server" || srv != "" {
		t.Fatalf("own server: details %q, settings %v %q, server dialog %q", a.userDetailsID.Get(), a.settingsOpen.Get(), a.settingsTab.Get(), srv)
	}
	a.settingsOpen.Set(false)
	app.Advance(time.Second)
	app.Settle()

	a.setDeveloperMode(false)
	openUser("@bob:remote.org")
	if app.Exists(`role:dialog >> text:"Server"`) {
		t.Fatal("server row shown with developer mode off")
	}
	if n := remoteFetches.Load(); n != 1 {
		t.Fatalf("remote fetches = %d, want 1", n)
	}
}

func TestServerDetailsOpensImmediatelyWhileLoading(t *testing.T) {
	gate := make(chan struct{})
	a, app := newServerSettingsTestApp(t, func(ctx context.Context, serverName string) (matrix.ServerInfo, error) {
		<-gate
		return matrix.ServerInfo{
			ServerName:     serverName,
			HomeserverURL:  "https://matrix." + serverName,
			Remote:         true,
			FederationHost: "matrix." + serverName + ":443",
			Software:       &matrix.ServerSoftware{Name: "Synapse", Version: "1.120"},
		}, nil
	})

	a.openServerDetails("remote.org")
	app.Advance(0)

	// Dialog opens at 0ms with the server title and no blocking loading overlay.
	if len(app.Query("id:server-details-loading")) != 0 {
		t.Fatal("server details must not render a blocking loading overlay")
	}
	app.Find(`role:dialog >> text:"remote.org"`)

	close(gate)
	waitUntil(t, app, "remote server details loaded", func() bool {
		return slices.Contains(app.Texts(), "Synapse 1.120")
	})
}
