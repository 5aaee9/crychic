// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/hicli"
	"crychic/internal/mxrich"
	"crychic/internal/state"
)

func TestParseServerCapabilitiesPreviewURL(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		raw  string
		want bool
	}{
		{"absent", `{"capabilities":{}}`, true},
		{"stable disabled", `{"capabilities":{"m.preview_url":{"enabled":false}}}`, false},
		{"unstable disabled", `{"capabilities":{"io.element.msc4452.preview_url":{"enabled":false}}}`, false},
		{"stable wins over unstable", `{"capabilities":{"m.preview_url":{"enabled":true},"io.element.msc4452.preview_url":{"enabled":false}}}`, true},
		{"enabled missing", `{"capabilities":{"m.preview_url":{}}}`, true},
		{"malformed", `{"capabilities":{"m.preview_url":true}}`, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := parseServerCapabilities(parseCapsJSON(t, tt.raw), nil, nil).PreviewURLEnabled; got != tt.want {
				t.Fatalf("PreviewURLEnabled = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestIsPreviewMiss(t *testing.T) {
	t.Parallel()
	status := func(code int, errcode string) error {
		e := mautrix.HTTPError{Response: &http.Response{StatusCode: code}}
		if errcode != "" {
			e.RespError = &mautrix.RespError{ErrCode: errcode}
		}
		return e
	}
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"forbidden", status(http.StatusForbidden, "M_FORBIDDEN"), true},
		{"unknown page", status(http.StatusNotFound, "M_UNKNOWN"), true},
		{"bare 404", status(http.StatusNotFound, ""), true},
		{"rate limited", status(http.StatusTooManyRequests, "M_LIMIT_EXCEEDED"), false},
		{"server error", status(http.StatusBadGateway, ""), false},
		{"network", errors.New("dial tcp: timeout"), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isPreviewMiss(tt.err); got != tt.want {
				t.Fatalf("isPreviewMiss = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestURLPreviewsPersist(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db, _ := openMatrixTestDB(t, t.TempDir()+"/matrix.db")
	now := time.Now()
	hit := &state.LinkPreview{URL: "https://example.org/hit", Title: "Hit", Description: "body", SiteName: "site", ImageMime: "image/png", ImageHeight: 3, ImageMXC: "mxc://s/x", ImageWidth: 4}
	for _, row := range []struct {
		url string
		p   *state.LinkPreview
		at  time.Time
	}{
		{"https://example.org/old", hit, now.Add(-linkPreviewCacheTTL - time.Minute)},
		{"https://example.org/old-miss", nil, now.Add(-linkPreviewMissCacheTTL - time.Minute)},
		{"https://example.org/miss", nil, now.Add(-10 * time.Minute)},
		{"https://example.org/hit", hit, now},
	} {
		if err := saveURLPreviewDB(ctx, db, row.url, row.p, row.at); err != nil {
			t.Fatal(err)
		}
	}

	urls, previews, err := loadURLPreviewsDB(ctx, db, now)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"https://example.org/miss", "https://example.org/hit"}; !reflect.DeepEqual(urls, want) {
		t.Fatalf("urls = %v, want %v", urls, want)
	}
	if previews[0] != nil || !reflect.DeepEqual(previews[1], hit) {
		t.Fatalf("previews = %+v, want [nil %+v]", previews, hit)
	}
	var n int
	if err := db.QueryRow("SELECT COUNT(*) FROM crychic_url_previews").Scan(&n); err != nil || n != 2 {
		t.Fatalf("rows after load = %d (%v), want expired row deleted", n, err)
	}
}

func TestParseBundledLinkPreview(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		raw  string
		want *state.LinkPreview
	}{
		{"absent", `{"body":"hi"}`, nil},
		{
			"first usable wins and string sizes parse",
			`{"com.beeper.linkpreviews":[
				{"matched_url":"javascript:alert(1)","og:title":"Bad"},
				{"matched_url":"https://example.org/a","og:image":"mxc://s/x"},
				{"matched_url":"https://example.org/b","og:url":"https://evil.example","og:title":"Good","og:site_name":"Ex","og:image":"mxc://s/i","og:image:width":"640","og:image:height":480}
			]}`,
			&state.LinkPreview{URL: "https://example.org/b", Title: "Good", SiteName: "Ex", ImageMXC: "mxc://s/i", ImageWidth: 640, ImageHeight: 480},
		},
		{"malformed", `{"com.beeper.linkpreviews":{"og:title":"x"}}`, nil},
		{
			"stable key wins",
			`{"m.url_previews":[{"matched_url":"https://example.org/s","og:title":"Stable"}],"com.beeper.linkpreviews":[{"matched_url":"https://example.org/u","og:title":"Unstable"}]}`,
			&state.LinkPreview{URL: "https://example.org/s", Title: "Stable"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := parseBundledLinkPreview([]byte(tt.raw)); !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestParseBundledLinkPreviewEncryptedImage(t *testing.T) {
	t.Parallel()
	raw := `{"com.beeper.linkpreviews":[{"matched_url":"https://example.org","og:title":"T","og:image":"mxc://s/plain","beeper:image:encryption":{"url":"mxc://s/enc","v":"v2","key":{"kty":"oct","alg":"A256CTR","ext":true,"k":"a2V5","key_ops":["encrypt","decrypt"]},"iv":"aXY","hashes":{"sha256":"aGFzaA"}}}]}`
	got := parseBundledLinkPreview([]byte(raw))
	if got == nil || got.ImageFile == nil || got.ImageMXC != "mxc://s/enc" {
		t.Fatalf("got %+v", got)
	}
}

func TestURLPreviewRequiresKnownEncryptionState(t *testing.T) {
	t.Parallel()
	st := state.NewStore()
	svc := &Service{store: st, caps: capabilities{value: defaultServerCapabilities()}}
	st.Rooms["!joined:test"] = &state.Room{}
	st.LeftRooms["!left:test"] = &state.LeftRoom{Room: state.Room{IsEncrypted: true}}
	if svc.URLPreviewsAllowed("!preview:test") || svc.URLPreviewsAllowed("!left:test") {
		t.Fatal("must not send URLs from unknown or encrypted rooms")
	}
	if !svc.URLPreviewsAllowed("!joined:test") {
		t.Fatal("expected previews for a known unencrypted room")
	}
}

func TestURLPreviewsAllowed(t *testing.T) {
	t.Parallel()
	on := ServerCapabilities{PreviewURLEnabled: true}
	tests := []struct {
		name      string
		caps      ServerCapabilities
		prefs     config.AccountPreferences
		encrypted bool
		want      bool
	}{
		{"defaults unencrypted", on, config.AccountPreferences{}, false, true},
		{"defaults encrypted", on, config.AccountPreferences{}, true, false},
		{"encrypted opted in", on, config.AccountPreferences{URLPreviewsInEncrypted: true}, true, true},
		{"turned off", on, config.AccountPreferences{DisableURLPreviews: true, URLPreviewsInEncrypted: true}, true, false},
		{"server disabled", ServerCapabilities{}, config.AccountPreferences{}, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := urlPreviewsAllowed(tt.caps, tt.prefs, tt.encrypted); got != tt.want {
				t.Fatalf("urlPreviewsAllowed = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestPreviewCandidateURL(t *testing.T) {
	t.Parallel()
	tests := []struct {
		msgType, body, want string
	}{
		{"m.text", "see https://example.org/a_(b).", "https://example.org/a_(b)"},
		{"m.text", "https://matrix.to/#/@a:b.c then http://example.org", "http://example.org"},
		{"m.notice", "no links here", ""},
		{"m.emote", "shares https://example.org", "https://example.org"},
		{"m.image", "https://example.org/x.png", ""},
	}
	for _, tt := range tests {
		if got := previewCandidateURL(tt.msgType, tt.body); got != tt.want {
			t.Errorf("previewCandidateURL(%q, %q) = %q, want %q", tt.msgType, tt.body, got, tt.want)
		}
	}
}

func TestLinkPreviewCandidateRichDraft(t *testing.T) {
	t.Parallel()
	s := mxrich.MessageSchema()
	tests := []struct {
		name string
		md   string
		want string
	}{
		{"markdown link mark", "[github](https://github.com)", "https://github.com"},
		{"scheme-less label link mark", "[github.com](https://github.com)", "https://github.com"},
		{"bare url in rich text", "see https://example.org/post", "https://example.org/post"},
		{"matrix permalink skipped before web link", "[Alice](https://matrix.to/#/@alice:example.org) [docs](https://example.org/docs)", "https://example.org/docs"},
		{"inline code skipped", "`https://example.org/code` then https://example.org/real", "https://example.org/real"},
		{"code block skipped", "```\nhttps://example.org/block\n```", ""},
		{"spoiler link skipped", "||[secret](https://example.org/secret)||", ""},
		{"mailto skipped", "[mail](mailto:hi@example.org)", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc, err := mxrich.DecodeMarkdown(s, tt.md)
			if err != nil {
				t.Fatalf("DecodeMarkdown(%q): %v", tt.md, err)
			}
			if got := LinkPreviewCandidate(mxrich.RichDraft(doc)); got != tt.want {
				t.Fatalf("LinkPreviewCandidate(RichDraft(%q)) = %q, want %q", tt.md, got, tt.want)
			}
			if got := LinkPreviewCandidate(mxrich.MarkdownDraft(tt.md)); got != tt.want {
				t.Fatalf("LinkPreviewCandidate(MarkdownDraft(%q)) = %q, want %q", tt.md, got, tt.want)
			}
		})
	}
}

func TestLinkPreviewFromEvent(t *testing.T) {
	t.Parallel()
	if got := linkPreviewFromEvent(&event.LinkPreview{ImageURL: "mxc://a/b"}, "https://x"); got != nil {
		t.Fatalf("image-only preview = %+v, want nil", got)
	}
	got := linkPreviewFromEvent(&event.LinkPreview{Title: " T ", SiteName: "S", ImageURL: "mxc://a/b", ImageWidth: 640, ImageHeight: 480}, "https://x")
	if got == nil || got.Title != "T" || got.URL != "https://x" || got.ImageWidth != 640 || got.ImageHeight != 480 {
		t.Fatalf("got %+v", got)
	}
}

func TestURLPreviewBackoffEscalationAndRecovery(t *testing.T) {
	t.Parallel()
	var status atomic.Int32
	status.Store(http.StatusBadGateway)
	var hits atomic.Int32
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.URL.Query().Get("url") == "https://example.org/rate-limited" {
			w.Header().Set("Retry-After", "45")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		if code := int(status.Load()); code != http.StatusOK {
			w.WriteHeader(code)
			return
		}
		_, _ = io.WriteString(w, `{"og:title":"Recovered"}`)
	}))
	defer hs.Close()

	cli, err := mautrix.NewClient(hs.URL, "@me:example.org", "token")
	if err != nil {
		t.Fatal(err)
	}
	roomID := id.RoomID("!links:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) { s.Rooms[roomID] = &state.Room{ID: roomID} })
	svc := &Service{store: st, client: &hicli.HiClient{Client: cli}}
	svc.caps.value.PreviewURLEnabled = true

	const u = "https://example.org/flaky"
	if _, err := svc.URLPreview(context.Background(), roomID, u); err == nil {
		t.Fatal("expected first 502 to fail")
	}
	wait1, ok := svc.URLPreviewRetryAfter(u)
	if !ok || wait1 <= 0 || wait1 > linkPreviewRetryBackoffs[0] {
		t.Fatalf("first retryAfter = (%v, %v), want (0, %v]", wait1, ok, linkPreviewRetryBackoffs[0])
	}
	// Immediate call hits backoff without contacting the server.
	if _, err := svc.URLPreview(context.Background(), roomID, u); err == nil {
		t.Fatal("expected backed-off call to fail")
	}
	if hits.Load() != 1 {
		t.Fatalf("hits during backoff = %d, want 1", hits.Load())
	}

	// Expire backoff -> second failure escalates.
	svc.linkPreviews.mu.Lock()
	f := svc.linkPreviews.failed[u]
	f.retryAfter = time.Now().Add(-time.Second)
	svc.linkPreviews.failed[u] = f
	svc.linkPreviews.mu.Unlock()
	if _, err := svc.URLPreview(context.Background(), roomID, u); err == nil {
		t.Fatal("expected second 502 to fail")
	}
	wait2, ok := svc.URLPreviewRetryAfter(u)
	if !ok || wait2 <= linkPreviewRetryBackoffs[0] || wait2 > linkPreviewRetryBackoffs[1] {
		t.Fatalf("second retryAfter = (%v, %v), want (%v, %v]", wait2, ok, linkPreviewRetryBackoffs[0], linkPreviewRetryBackoffs[1])
	}

	// 429 respects Retry-After and survives transient recovery.
	const rlURL = "https://example.org/rate-limited"
	if _, err := svc.URLPreview(context.Background(), roomID, rlURL); err == nil {
		t.Fatal("expected 429 to fail")
	}
	gen0 := svc.URLPreviewRetryGeneration()
	svc.linkPreviews.clearTransientFailures()
	if svc.URLPreviewRetryGeneration() <= gen0 {
		t.Fatal("URLPreviewRetryGeneration did not advance")
	}
	if _, ok := svc.URLPreviewRetryAfter(u); ok {
		t.Fatal("502 failure survived clearTransientFailures")
	}
	if rlWait, ok := svc.URLPreviewRetryAfter(rlURL); !ok || rlWait <= 30*time.Second {
		t.Fatalf("429 Retry-After = (%v, %v), want >30s preserved across recovery", rlWait, ok)
	}

	status.Store(http.StatusOK)
	p, err := svc.URLPreview(context.Background(), roomID, u)
	if err != nil || p == nil || p.Title != "Recovered" {
		t.Fatalf("URLPreview after recovery = (%+v, %v), want Recovered", p, err)
	}
}
