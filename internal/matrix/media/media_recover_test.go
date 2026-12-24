// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package media

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"maunium.net/go/mautrix"
)

func TestClearTransientMediaFailures(t *testing.T) {
	t.Parallel()
	mm := New(nil, nil)
	mm.markNetworkFailed("offline", transientBackoff)
	mm.markFailed("missing", permanentBackoff)
	mm.markFailed("rate-limited", 30*time.Second)
	mm.markExternalFailed("external")
	mm.ClearTransientFailures()
	if _, ok := mm.failed["offline"]; ok {
		t.Error("a failure from a dropped connection survived recovery")
	}
	for _, key := range []string{"missing", "rate-limited", "external"} {
		if _, ok := mm.failed[key]; !ok {
			t.Errorf("%s media was retried after recovery before its backoff", key)
		}
	}
}

type refreshingMediaSession struct {
	baseURL   string
	token     atomic.Value
	refreshes atomic.Int32
}

func (s *refreshingMediaSession) Session() (string, string, bool) {
	tok, _ := s.token.Load().(string)
	return s.baseURL, tok, tok != ""
}

func (s *refreshingMediaSession) UploadMedia(context.Context, *mautrix.ReqUploadMedia) (*mautrix.RespMediaUpload, error) {
	return nil, nil
}

func (s *refreshingMediaSession) RefreshToken(_ context.Context, failedToken string) (string, bool) {
	if tok, _ := s.token.Load().(string); tok != "" && tok != failedToken {
		return tok, true
	}
	s.refreshes.Add(1)
	s.token.Store("fresh-token")
	return "fresh-token", true
}

func TestFetchRetriesAfterTokenRefreshOn401(t *testing.T) {
	t.Parallel()
	pngBytes := encodeTestPNG(t, 4, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fresh-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(pngBytes)
	}))
	defer srv.Close()

	sess := &refreshingMediaSession{baseURL: srv.URL}
	sess.token.Store("expired-token")
	mm := New(sess, nil)

	mi, err := mm.Fetch(context.Background(), Ref{MXC: "mxc://example.org/pic", Use: Inline, Size: InlineImageMaxEdge})
	if err != nil {
		t.Fatalf("Fetch after 401 refresh failed: %v", err)
	}
	if mi == nil || !bytes.Equal(mi.Still, pngBytes) {
		t.Fatalf("unexpected image result: %+v", mi)
	}
	if got := sess.refreshes.Load(); got != 1 {
		t.Fatalf("RefreshToken calls = %d, want 1", got)
	}
}
