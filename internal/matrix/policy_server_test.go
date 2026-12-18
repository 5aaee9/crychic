// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"maunium.net/go/mautrix/id"

	"crychic/internal/msc"
)

const testPolicyKey = "Lo2kWbr9ZSwJr5Ol+DJ9TkCWyoaHfwFJ2+1iOXmIgVQ"

func TestParseRoomPolicy(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		raw  string
		want RoomPolicyServer
		ok   bool
	}{
		{"keys", `{"via":"policy.example.org","public_keys":{"ed25519":"` + testPolicyKey + `"}}`, RoomPolicyServer{Server: "policy.example.org", Key: testPolicyKey}, true},
		{"single key", `{"via":"policy.example.org","public_key":"` + testPolicyKey + `"}`, RoomPolicyServer{Server: "policy.example.org", Key: testPolicyKey}, true},
		{"keys win", `{"via":"policy.example.org","public_key":"old","public_keys":{"ed25519":"` + testPolicyKey + `"}}`, RoomPolicyServer{Server: "policy.example.org", Key: testPolicyKey}, true},
		{"off", `{}`, RoomPolicyServer{}, false},
		{"blank via", `{"via":"  "}`, RoomPolicyServer{}, false},
		{"not json", `[`, RoomPolicyServer{}, false},
		{"empty", ``, RoomPolicyServer{}, false},
	} {
		got, ok := parseRoomPolicy([]byte(tc.raw))
		if got != tc.want || ok != tc.ok {
			t.Errorf("%s: parseRoomPolicy = %+v, %v; want %+v, %v", tc.name, got, ok, tc.want, tc.ok)
		}
	}
}

func TestNormalizePolicyServerName(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"policy.example.org":           "policy.example.org",
		"  Policy.Example.org ":        "policy.example.org",
		"https://policy.example.org/":  "policy.example.org",
		"policy.example.org:8448":      "policy.example.org:8448",
		"[2001:db8::1]:8448":           "[2001:db8::1]:8448",
		"":                             "",
		"policy.example.org/path":      "",
		"@user:example.org":            "",
		"policy example.org":           "",
		"http://policy.example.org":    "",
		"policy.example.org?x=1":       "",
		"policy.example.org#fragment":  "",
		"https://policy.example.org/x": "",
	} {
		got, err := normalizePolicyServerName(in)
		if want == "" {
			if !errors.Is(err, ErrPolicyServerName) {
				t.Errorf("normalizePolicyServerName(%q) = %q, %v; want ErrPolicyServerName", in, got, err)
			}
			continue
		}
		if err != nil || got != want {
			t.Errorf("normalizePolicyServerName(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
}

func TestParseEd25519Key(t *testing.T) {
	t.Parallel()
	if key, ok := parseEd25519Key(testPolicyKey + "="); !ok || key != testPolicyKey {
		t.Errorf("padded key = %q, %v", key, ok)
	}
	for _, bad := range []string{"", "not base64!", "AAAA"} {
		if _, ok := parseEd25519Key(bad); ok {
			t.Errorf("parseEd25519Key(%q) accepted", bad)
		}
	}
}

// policyDiscoveryServer serves the well-known documents in docs, by path,
// and 404 for every other path.
func policyDiscoveryServer(t *testing.T, docs map[string]string, status int) (policyServerDiscovery, *[]string) {
	t.Helper()
	var paths []string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		body, ok := docs[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		if status != 0 {
			w.WriteHeader(status)
		}
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return policyServerDiscovery{
		httpClient: srv.Client(),
		url: func(server, suffix string) string {
			if server != "policy.example.org" {
				t.Errorf("looked up %q", server)
			}
			return srv.URL + "/" + suffix
		},
	}, &paths
}

func TestPolicyServerDiscovery(t *testing.T) {
	t.Parallel()
	stable := "/" + msc.PolicyServerDiscovery.Stable
	unstable := "/" + msc.PolicyServerDiscovery.Unstable
	doc := `{"public_keys":{"ed25519":"` + testPolicyKey + `"}}`
	for _, tc := range []struct {
		name   string
		docs   map[string]string
		status int
		want   id.Ed25519
		err    error
		paths  []string
	}{
		{name: "stable", docs: map[string]string{stable: doc, unstable: `{}`}, want: testPolicyKey, paths: []string{stable}},
		{name: "unstable", docs: map[string]string{unstable: doc}, want: testPolicyKey, paths: []string{stable, unstable}},
		{name: "missing", docs: nil, err: ErrPolicyServerNoKey, paths: []string{stable, unstable}},
		{name: "no key", docs: map[string]string{stable: `{"public_keys":{}}`, unstable: doc}, err: ErrPolicyServerNoKey, paths: []string{stable}},
		{name: "bad key", docs: map[string]string{stable: `{"public_keys":{"ed25519":"AAAA"}}`}, err: ErrPolicyServerNoKey, paths: []string{stable}},
		{name: "server error", docs: map[string]string{stable: doc}, status: http.StatusBadGateway, err: ErrPolicyServerNoKey, paths: []string{stable}},
	} {
		d, paths := policyDiscoveryServer(t, tc.docs, tc.status)
		key, err := d.key(context.Background(), "policy.example.org")
		if key != tc.want || !errors.Is(err, tc.err) {
			t.Errorf("%s: key = %q, %v; want %q, %v", tc.name, key, err, tc.want, tc.err)
		}
		if strings.Join(*paths, ",") != strings.Join(tc.paths, ",") {
			t.Errorf("%s: fetched %q, want %q", tc.name, *paths, tc.paths)
		}
	}
}

func TestDiscoverPolicyServerRejectsBadName(t *testing.T) {
	t.Parallel()
	s := &Service{policyDiscovery: &policyServerDiscovery{url: func(string, string) string {
		t.Fatal("looked up a bad server name")
		return ""
	}}}
	if _, err := s.DiscoverPolicyServer(context.Background(), "not a server"); !errors.Is(err, ErrPolicyServerName) {
		t.Fatalf("DiscoverPolicyServer err = %v", err)
	}
}

func TestRoomPolicyWritesStable(t *testing.T) {
	t.Parallel()
	if got := roomPolicyType().Type; got != "m.room.policy" {
		t.Fatalf("roomPolicyType = %q", got)
	}
}
