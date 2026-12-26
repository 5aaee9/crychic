// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"maunium.net/go/mautrix"

	"crychic/internal/config"
)

func TestPushGateway(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		status int
		body   string
		own    bool
	}{
		"its own server":  {http.StatusOK, `{"unifiedpush":{"gateway":"matrix"}}`, true},
		"another gateway": {http.StatusOK, `{"unifiedpush":{"gateway":"other"}}`, false},
		"a web page":      {http.StatusOK, `<html></html>`, false},
		"no such page":    {http.StatusNotFound, `{"unifiedpush":{"gateway":"matrix"}}`, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != "/_matrix/push/v1/notify" || r.URL.RawQuery != "" {
					t.Errorf("asked %s %s", r.Method, r.URL)
				}
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			}))
			defer srv.Close()
			want := "https://matrix.gateway.unifiedpush.org/_matrix/push/v1/notify"
			if tt.own {
				want = srv.URL + "/_matrix/push/v1/notify"
			}
			got, err := pushGateway(t.Context(), http.DefaultClient, parseWebURL(srv.URL+"/up1?token=secret"))
			if err != nil || got != want {
				t.Fatalf("gateway = %q, %v, want %q", got, err, want)
			}
		})
	}

	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()
	if got, err := pushGateway(t.Context(), http.DefaultClient, parseWebURL(gone.URL+"/up1")); err == nil {
		t.Fatalf("gateway of a server that does not answer = %q", got)
	}
}

func TestPushEndpointMovesAndStops(t *testing.T) {
	t.Parallel()
	push := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("the push server got the access token")
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer push.Close()
	var (
		sets    []map[string]any
		refuses bool
	)
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method != http.MethodPost || r.URL.Path != "/_matrix/client/v3/pushers/set" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		if refuses {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"errcode":"M_FORBIDDEN","error":"no"}`))
			return
		}
		var body map[string]any
		if err := json.UnmarshalRead(r.Body, &body); err != nil {
			t.Error(err)
		}
		sets = append(sets, body)
		_, _ = w.Write([]byte("{}"))
	}))
	defer hs.Close()
	cli, err := mautrix.NewClient(hs.URL, "@alice:example.org", "token")
	if err != nil {
		t.Fatal(err)
	}
	db, err := config.OpenSettingsDB(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	prefs := config.NewAccountPrefsStore(db, "acc", config.DefaultAccountPreferences())
	defer func() {
		prefs.Flush()
		_ = db.Close()
	}()
	// told returns the endpoints the homeserver was told of since the last
	// call, those it was to drop marked with a minus.
	told := func() string {
		var out []string
		for _, body := range sets {
			if body["app_id"] != string(pushAppID) {
				t.Errorf("pusher %v", body)
			}
			name := strings.TrimPrefix(body["pushkey"].(string), push.URL+"/")
			kind, given := body["kind"]
			switch {
			case given && kind == nil:
				name = "-" + name
			case kind != "http":
				t.Errorf("kind %v", kind)
			default:
				data, _ := body["data"].(map[string]any)
				if data["url"] != publicPushGateway || data["format"] != "event_id_only" {
					t.Errorf("data %v", data)
				}
			}
			out = append(out, name)
		}
		sets = nil
		return strings.Join(out, " ")
	}
	onRecord := func(want string) {
		t.Helper()
		if got := strings.TrimPrefix(prefs.Get().PushEndpoint, push.URL+"/"); got != want {
			t.Fatalf("endpoint on record = %q, want %q", got, want)
		}
	}

	for _, unusable := range []string{"", "up1", "ftp://push.example.org/up1", "https://push.example.org/" + strings.Repeat("a", 512)} {
		if err := setPushEndpoint(t.Context(), cli, prefs, unusable); err == nil {
			t.Errorf("took the endpoint %q", unusable)
		}
	}
	onRecord("")
	if err := setPushEndpoint(t.Context(), cli, prefs, push.URL+"/one"); err != nil || told() != "one" {
		t.Fatalf("first endpoint: %v", err)
	}
	onRecord("one")
	if err := setPushEndpoint(t.Context(), cli, prefs, push.URL+"/two"); err != nil {
		t.Fatal(err)
	}
	if got := told(); got != "-one two" {
		t.Fatalf("moving told the homeserver %q, want the last endpoint dropped first", got)
	}
	onRecord("two")

	// What the homeserver did not confirm stays on record for another try.
	refuses = true
	if err := dropPushEndpoint(t.Context(), cli, prefs, push.URL+"/two"); err == nil {
		t.Fatal("a refusal counted as stopped")
	}
	if err := setPushEndpoint(t.Context(), cli, prefs, push.URL+"/three"); err == nil {
		t.Fatal("moved on without dropping the last endpoint")
	}
	onRecord("two")
	refuses = false
	if err := dropPushEndpoint(t.Context(), cli, prefs, push.URL+"/two"); err != nil || told() != "-two" {
		t.Fatalf("stopping: %v", err)
	}
	onRecord("")
}

func TestPushAppIDMatchesBuildTarget(t *testing.T) {
	t.Parallel()
	if !strings.HasPrefix(string(pushAppID), "moe.crychic.") {
		t.Fatalf("pushAppID = %q, want moe.crychic.* prefix", pushAppID)
	}
}
