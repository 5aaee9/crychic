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
	"crychic/internal/hicli"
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

func TestPushReceiptFollowsSubscription(t *testing.T) {
	t.Parallel()
	const endpoint = "https://push.crychic.moe/webpush/dev1ce%3AAPA91b-x_y"
	const receipt = "v1.12K1JctgefosNbdHWRbBGKSC1CIKnE2Pj8_5fL65BQE.aIpXvk7OjvY1sN6ehHxUT7WTv8LTe-_6uSrllS9yeWo"
	const key = "moe.crychic.push_receipt"
	ctx := t.Context()
	db, err := config.OpenSettingsDB(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	open := func() *config.AccountPrefsStore {
		t.Helper()
		prefs, err := config.OpenAccountPrefsStore(ctx, db, "alice", nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		return prefs
	}
	var sets []mautrix.Pusher
	refuse := false
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/_matrix/client/v3/pushers/set" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		var pusher mautrix.Pusher
		if err := json.UnmarshalRead(r.Body, &pusher); err != nil {
			t.Error(err)
		}
		sets = append(sets, pusher)
		w.Header().Set("Content-Type", "application/json")
		if refuse {
			w.WriteHeader(http.StatusForbidden)
		}
		_, _ = w.Write([]byte("{}"))
	}))
	defer hs.Close()
	cli, err := mautrix.NewClient(hs.URL, "@alice:example.org", "token")
	if err != nil {
		t.Fatal(err)
	}
	s := &Service{client: &hicli.HiClient{Client: cli}, prefs: open()}
	defer func() { s.prefs.Flush() }()
	if err := s.SetPushEndpoint(ctx, endpoint); err != nil {
		t.Fatal(err)
	}
	if len(sets) != 1 || sets[0].Data[key] != nil {
		t.Fatal("expected initial unsigned pusher")
	}
	for _, bad := range []string{"bad", receipt[:len(receipt)-1], receipt + "x", "v2" + receipt[2:]} {
		if err := s.AcceptPushReceipt(ctx, bad); err != nil {
			t.Fatal(err)
		}
	}
	if len(sets) != 1 || matchesPushReceipt(strings.Replace(endpoint, "push.crychic.moe", "other.example.org", 1), receipt) {
		t.Fatal("accepted malformed or foreign receipt")
	}
	refuse = true
	if err := s.AcceptPushReceipt(ctx, receipt); err == nil || s.prefs.Get().PushReceipt != "" {
		t.Fatal("stored a receipt the homeserver refused")
	}
	refuse = false
	if err := s.AcceptPushReceipt(ctx, receipt); err != nil {
		t.Fatal(err)
	}
	s.prefs.Flush()
	s.prefs = open()
	if s.prefs.Get().PushReceipt != receipt {
		t.Fatal("receipt missing after reopening settings")
	}
	if err := s.AcceptPushReceipt(ctx, receipt); err != nil || len(sets) != 3 {
		t.Fatalf("duplicate receipt: %d requests, %v", len(sets), err)
	}
	if err := s.SetPushEndpoint(ctx, endpoint); err != nil || len(sets) != 4 {
		t.Fatalf("refresh: %d requests, %v", len(sets), err)
	}
	for _, p := range sets[1:] {
		if p.Kind == nil || *p.Kind != mautrix.PusherKindHTTP || p.PushKey != endpoint || p.Data[key] != receipt ||
			p.Data["format"] != "event_id_only" || p.Data["url"] != "https://push.crychic.moe/_matrix/push/v1/notify" {
			t.Fatal("expected in-place upgrade with the original pushkey and gateway")
		}
	}
	if err := s.SetPushEndpoint(ctx, endpoint+"2"); err != nil {
		t.Fatal(err)
	}
	if err := s.AcceptPushReceipt(ctx, receipt); err != nil {
		t.Fatal(err)
	}
	if len(sets) != 6 || sets[4].Kind != nil || sets[5].Data[key] != nil || s.prefs.Get().PushReceipt != "" {
		t.Fatal("receipt followed a rotated endpoint")
	}
}

func TestPushAppIDMatchesBuildTarget(t *testing.T) {
	t.Parallel()
	if !strings.HasPrefix(string(pushAppID), "moe.crychic.") {
		t.Fatalf("pushAppID = %q, want moe.crychic.* prefix", pushAppID)
	}
}
