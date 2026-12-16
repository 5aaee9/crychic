// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"crychic/internal/config"
	"crychic/internal/matrix/rtcwire"

	"github.com/livekit/protocol/auth"
	"maunium.net/go/mautrix/id"
)

func TestLegacyServices(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/.well-known/matrix/client":
			if r.Header.Get("Authorization") != "" {
				t.Error("authenticated discovery")
			}
			io.WriteString(w, `{"m.rtc_foci":[{"type":"livekit","livekit_service_url":"https://one"},{"type":"other","livekit_service_url":"https://ignored"},{"type":"livekit","livekit_service_url":"http://insecure"}]}`)
		case "/_matrix/client/v1/rtc/transports":
			io.WriteString(w, `{"rtc_transports":[{"type":"livekit","livekit_service_url":"https://one"},{"type":"livekit","livekit_service_url":"https://two"},{"type":"m.livekit","url":"wss://sfu"}]}`)
		default:
			t.Error(r.URL.Path)
		}
	}))
	defer srv.Close()
	s := newRTCTestService(t, srv.URL, stableRTCVersions())
	s.client.Client.UserID = id.UserID("@me:" + strings.TrimPrefix(srv.URL, "https://"))
	s.client.Client.Client = srv.Client()
	if got, err := s.legacyServices(t.Context()); err != nil || !slices.Equal(got, []string{"https://one", "https://two"}) {
		t.Fatalf("services: %v %v", got, err)
	}
}

func TestLegacyLiveKitToken(t *testing.T) {
	const oid = `{"access_token":"openid","matrix_server_name":"example.org","expires_in":60,"token_type":"Bearer"}`
	var issued atomic.Int32
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		issued.Add(1)
		io.WriteString(w, oid)
	}))
	defer hs.Close()
	s := newRTCTestService(t, hs.URL, nil)
	s.client.Client.DeviceID = "ABC"
	jwt, err := auth.NewAccessToken("test", "synthetic-test-secret").SetIdentity("@me:example.org:ABC").SetVideoGrant(&auth.VideoGrant{RoomJoin: true, Room: "alias"}).ToJWT()
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect/sfu/get" {
			http.Redirect(w, r, "/prefix/sfu/get", 307)
			return
		}
		var body map[string]jsontext.Value
		if r.Method != "POST" || r.URL.Path != "/prefix/sfu/get" || r.Header.Get("Authorization") != "" || json.UnmarshalRead(r.Body, &body) != nil || len(body) != 3 || string(body["room"]) != `"!r:x"` || string(body["device_id"]) != `"ABC"` {
			t.Error("unexpected SFU request")
		}
		var token map[string]any
		if json.Unmarshal(body["openid_token"], &token) != nil || token["access_token"] != "openid" || len(token) != 4 {
			t.Error("missing OpenID fields")
		}
		json.MarshalEncode(jsontext.NewEncoder(w), map[string]string{"url": "wss://sfu.example.org", "jwt": jwt})
	}))
	defer srv.Close()
	get := func(base string, trusted ...string) (string, string, error) {
		return s.legacyLiveKitToken(t.Context(), "!r:x", base, trusted, false, srv.Client().Transport)
	}
	base := srv.URL + "/prefix/"
	for _, bad := range []string{"http://example.org", "https://user@example.org", "https://example.org?query", "https://example.org#fragment"} {
		if _, _, err := get(bad, bad); err == nil {
			t.Error(bad)
		}
	}
	if _, _, err := get(srv.URL, base); err == nil || issued.Load() != 0 {
		t.Fatal("untrusted URL reached OpenID")
	}
	if url, got, err := get(base, base); err != nil || url != "wss://sfu.example.org" || got != jwt {
		t.Fatalf("exchange: %v", err)
	}
	if _, _, err := get(srv.URL+"/redirect", srv.URL+"/redirect"); err == nil {
		t.Fatal("followed redirect")
	}
	if matchesLegacyJWT(jwt, "@me:example.org:OTHER") || validLegacyURL("ws://sfu.example.org", "wss") {
		t.Fatal("accepted invalid SFU response")
	}
}

const mixedLiveKitResponse = `{"transports":[{"type":"m.livekit","url":"wss://matrix.example.org/livekit-server"},{"type":"livekit","livekit_service_url":"https://matrix.example.org/livekit-jwt-service","url":"wss://matrix.example.org/livekit-server"}]}`

func TestLegacyServiceWithoutWellKnown(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/_matrix/client/v1/rtc/transports" {
			io.WriteString(w, mixedLiveKitResponse)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	s := newRTCTestService(t, srv.URL, stableRTCVersions())
	s.client.Client.UserID = id.UserID("@me:" + strings.TrimPrefix(srv.URL, "https://"))
	s.client.Client.Client = srv.Client()
	if got, err := s.legacyServices(t.Context()); err != nil || !slices.Equal(got, []string{"https://matrix.example.org/livekit-jwt-service"}) {
		t.Fatalf("services: %v %v", got, err)
	}
}

func TestTrustedCallServicesCrossServerRoomState(t *testing.T) {
	const room = id.RoomID("!fed:qaq.li")
	s := &Service{}
	s.rtc.set(room, []rtcMember{
		{
			Event: StickyEvent{RoomID: room, Sender: "@alice:qaq.li", Type: rtcwire.RoomStateEvent},
			Content: rtcwire.Membership{
				Member: rtcwire.IdentityClaim{ID: "@alice:qaq.li:DEV", DeviceID: "DEV", Membership: rtcwire.Joined},
				Transports: &rtcwire.Transports{Published: []rtcwire.PublishedTransport{
					{Type: rtcwire.LiveKit, LegacyURL: "https://jwt.qaq.li"},
				}},
			},
		},
	})
	c := &CallSession{
		RoomID:         room,
		slot:           roomStateSlot(),
		legacyServices: []string{"https://jwt.unredacted.org"},
		SFU:            CallSFU{ServiceURL: "https://jwt.unredacted.org"},
	}
	trusted := s.trustedCallServices(c)
	if !slices.Equal(trusted, []string{"https://jwt.unredacted.org", "https://jwt.qaq.li"}) {
		t.Fatalf("trusted: %v", trusted)
	}
	// Once the remote member leaves, their service URL is no longer trusted.
	s.rtc.set(room, nil)
	if got := s.trustedCallServices(c); !slices.Equal(got, []string{"https://jwt.unredacted.org"}) {
		t.Fatalf("trusted after leave: %v", got)
	}
	// Untrusted host must be rejected before issuing an OpenID token.
	var openIDIssued atomic.Int32
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		openIDIssued.Add(1)
		io.WriteString(w, `{"access_token":"openid","matrix_server_name":"example.org","expires_in":60,"token_type":"Bearer"}`)
	}))
	defer hs.Close()
	svc := newRTCTestService(t, hs.URL, nil)
	svc.client.Client.DeviceID = "ABC"
	if _, _, err := svc.CallToken(t.Context(), c, CallSFU{ServiceURL: "https://evil.example"}); err == nil || openIDIssued.Load() != 0 {
		t.Fatalf("untrusted service reached OpenID: err=%v issued=%d", err, openIDIssued.Load())
	}
	// Remote member pointing at private/loopback/metadata IP must be blocked before OpenID.
	for _, priv := range []string{
		"https://127.0.0.1/jwt",
		"https://localhost/jwt",
		"https://10.0.0.5/jwt",
		"https://169.254.169.254/latest",
		"https://100.64.0.1/jwt",
		"https://[::1]/jwt",
	} {
		if _, _, err := svc.legacyLiveKitToken(t.Context(), room, priv, []string{priv}, true, nil); err == nil || openIDIssued.Load() != 0 {
			t.Fatalf("private remote service %s reached OpenID: err=%v issued=%d", priv, err, openIDIssued.Load())
		}
	}
	// Dial control blocks DNS rebinding to private/CGNAT/loopback/IPv4-mapped addresses.
	for _, addr := range []string{"127.0.0.1:443", "10.0.0.1:443", "192.168.1.2:443", "169.254.169.254:443", "100.64.1.2:443", "[::1]:443", "[::ffff:127.0.0.1]:443"} {
		if err := publicDialControl("tcp", addr, nil); err == nil {
			t.Fatalf("publicDialControl accepted non-public %s", addr)
		}
	}
	if err := publicDialControl("tcp", "198.51.100.1:443", nil); err != nil {
		t.Fatalf("publicDialControl rejected public addr: %v", err)
	}
	// Remote service returning a private WSS endpoint is also rejected.
	jwt, err := auth.NewAccessToken("test", "synthetic-test-secret").SetIdentity("@me:example.org:ABC").SetVideoGrant(&auth.VideoGrant{RoomJoin: true, Room: string(room)}).ToJWT()
	if err != nil {
		t.Fatal(err)
	}
	privWSS := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.MarshalEncode(jsontext.NewEncoder(w), map[string]string{"url": "wss://127.0.0.1:7880", "jwt": jwt})
	}))
	defer privWSS.Close()
	// Use a public-looking hostname routed to privWSS via a custom dialer to test the WSS check.
	fakePublic := "https://remote.example.org"
	tr := privWSS.Client().Transport.(*http.Transport).Clone()
	tr.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, privWSS.Listener.Addr().String())
	}
	tr.TLSClientConfig.ServerName = "127.0.0.1"
	if _, _, err := svc.legacyLiveKitToken(t.Context(), room, fakePublic, []string{fakePublic}, true, tr); err == nil {
		t.Fatal("accepted private WSS endpoint from remote token service")
	}
}

func TestLegacyLiveKitTokenUsesNetproxy(t *testing.T) {
	// Capture a CONNECT request sent to an app-configured manual proxy (not env vars).
	proxyLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer proxyLn.Close()
	gotConnect := make(chan string, 1)
	go func() {
		conn, err := proxyLn.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		buf := make([]byte, 512)
		n, _ := conn.Read(buf)
		line, _, _ := strings.Cut(string(buf[:n]), "\r\n")
		gotConnect <- line
		_, _ = io.WriteString(conn, "HTTP/1.1 502 Bad Gateway\r\n\r\n")
	}()

	router := testProxyRouter()
	router.Apply(config.ProxyPrefs{
		Mode:   config.ProxyModeManual,
		Scheme: config.ProxySchemeHTTP,
		Host:   "127.0.0.1",
		Port:   proxyLn.Addr().(*net.TCPAddr).Port,
	}, "")
	installTestProxyRouter(t, router)

	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"access_token":"openid","matrix_server_name":"example.org","expires_in":60,"token_type":"Bearer"}`)
	}))
	defer hs.Close()
	svc := newRTCTestService(t, hs.URL, nil)
	svc.client.Client.DeviceID = "ABC"
	// Direct client for OpenID to local httptest homeserver.
	svc.client.Client.Client = hs.Client()

	const target = "https://remote.unresolvable.invalid/jwt"
	_, _, err = svc.legacyLiveKitToken(t.Context(), "!fed:x", target, []string{target}, true, nil)
	if err == nil {
		t.Fatal("expected 502 from test proxy")
	}
	select {
	case line := <-gotConnect:
		if !strings.HasPrefix(line, "CONNECT remote.unresolvable.invalid:443 ") {
			t.Fatalf("proxy request = %q", line)
		}
	default:
		t.Fatalf("legacyLiveKitToken did not use netproxy; err=%v", err)
	}
}
