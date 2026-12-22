// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package sticky

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli"
	"crychic/internal/hicli/hiclitest"
)

type sendRecorder struct {
	mu    sync.Mutex
	path  string
	query url.Values
	body  string
}

func (r *sendRecorder) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	body, _ := io.ReadAll(req.Body)
	r.mu.Lock()
	r.path, r.query, r.body = req.Method+" "+req.URL.Path, req.URL.Query(), string(body)
	r.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"event_id":"$sent"}`))
}

func TestSend(t *testing.T) {
	t.Parallel()
	rec := &sendRecorder{}
	client := hiclitest.New(t, "@me:example.org", rec)
	tr := New(func() *hicli.HiClient { return client }, func(id.UserID) bool { return false })
	client.Client.SpecVersions = &mautrix.RespVersions{UnstableFeatures: map[string]bool{"org.matrix.msc4354": true}}
	ctx := context.Background()
	if err := client.DB.Room.CreateRow(ctx, "!room:example.org"); err != nil {
		t.Fatal(err)
	}

	evtID, err := tr.Send(ctx, "!room:example.org", "m.rtc.member", map[string]any{"sticky_key": "LAPTOP"}, 5*time.Minute)
	if err != nil || evtID != "$sent" {
		t.Fatalf("send = %q, %v", evtID, err)
	}
	if !strings.HasPrefix(rec.path, "PUT /_matrix/client/v3/rooms/!room:example.org/send/m.rtc.member/") {
		t.Fatalf("request = %s", rec.path)
	}
	if got := rec.query.Get("org.matrix.msc4354.sticky_duration_ms"); got != "300000" {
		t.Fatalf("sticky duration = %q, want 300000", got)
	}
	if rec.body != `{"sticky_key":"LAPTOP"}` {
		t.Fatalf("body = %s", rec.body)
	}

	if _, err := tr.Send(ctx, "!room:example.org", "m.rtc.member", struct{}{}, 3*time.Hour); err != nil {
		t.Fatal(err)
	}
	if got := rec.query.Get("org.matrix.msc4354.sticky_duration_ms"); got != "3600000" {
		t.Fatalf("sticky duration = %q, want it capped at an hour", got)
	}
}

func TestSendRefusesBeforeSending(t *testing.T) {
	t.Parallel()
	rec := &sendRecorder{}
	client := hiclitest.New(t, "@me:example.org", rec)
	tr := New(func() *hicli.HiClient { return client }, func(id.UserID) bool { return false })
	ctx := context.Background()

	client.Client.SpecVersions = &mautrix.RespVersions{Versions: []mautrix.SpecVersion{mautrix.SpecV119}}
	if _, err := tr.Send(ctx, "!room:example.org", "m.rtc.member", struct{}{}, time.Minute); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("send without MSC4354 = %v, want ErrStickyUnsupported", err)
	}
	client.Client.SpecVersions.UnstableFeatures = map[string]bool{"org.matrix.msc4354": true}
	for _, d := range []time.Duration{0, -time.Minute} {
		if _, err := tr.Send(ctx, "!room:example.org", "m.rtc.member", struct{}{}, d); !errors.Is(err, ErrInvalidDuration) {
			t.Fatalf("send for %v = %v, want ErrInvalidStickyDuration", d, err)
		}
	}
	if rec.path != "" {
		t.Fatalf("refused sends reached the homeserver: %s", rec.path)
	}
}
