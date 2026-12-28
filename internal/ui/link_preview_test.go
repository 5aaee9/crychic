// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/state"
)

func TestLinkPreviewCardRendersAndReservesHeight(t *testing.T) {
	rid := id.RoomID("!links:example.org")
	preview := &state.LinkPreview{URL: "https://example.org/post", Title: "A post", Description: "About things"}
	msg := &state.Message{
		EventID:     "$link",
		RoomID:      rid,
		Sender:      "@alice:example.org",
		SenderName:  "Alice",
		Body:        "see https://example.org/post",
		Timestamp:   time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC),
		LinkPreview: preview,
	}
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Links"}
		s.UpsertMessageLocked(rid, msg)
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	app.Advance(0)

	cards := app.Query("id:link-preview")
	if len(cards) != 1 {
		t.Fatalf("link preview cards = %d, want 1", len(cards))
	}
	for _, want := range []string{"text:A post", "text:About things", "text:example.org"} {
		if len(app.Query(want)) == 0 {
			t.Fatalf("missing %s", want)
		}
	}

	redacted := *msg
	redacted.IsRedacted = true
	if linkPreviewOf(&redacted) != nil {
		t.Fatal("redacted message keeps its preview")
	}
}

type stubURLPreviewService struct {
	mu         sync.Mutex
	failFirst  int
	calls      atomic.Int32
	retryDelay time.Duration
	retryGen   atomic.Uint64
	cached     map[string]*state.LinkPreview
	preview    *state.LinkPreview
}

func (s *stubURLPreviewService) URLPreviewsAllowed(id.RoomID) bool { return true }
func (s *stubURLPreviewService) PeekURLPreview(rawURL string) *state.LinkPreview {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cached[rawURL]
}
func (s *stubURLPreviewService) URLPreview(_ context.Context, _ id.RoomID, rawURL string) (*state.LinkPreview, error) {
	n := int(s.calls.Add(1))
	if n <= s.failFirst {
		return nil, errors.New("temporary 502")
	}
	s.mu.Lock()
	if s.cached == nil {
		s.cached = make(map[string]*state.LinkPreview)
	}
	s.cached[rawURL] = s.preview
	s.mu.Unlock()
	return s.preview, nil
}
func (s *stubURLPreviewService) URLPreviewRetryAfter(string) (time.Duration, bool) {
	if s.retryDelay <= 0 {
		return 0, false
	}
	return s.retryDelay, true
}
func (s *stubURLPreviewService) URLPreviewRetryGeneration() uint64 { return s.retryGen.Load() }

func TestLinkPreviewCardAutoRetriesAndRecovers(t *testing.T) {
	rid := id.RoomID("!links-retry:example.org")
	const rawURL = "https://example.org/retried"
	stub := &stubURLPreviewService{
		failFirst:  1,
		retryDelay: 300 * time.Millisecond,
		preview:    &state.LinkPreview{URL: rawURL, Title: "Loaded On Retry", Description: "Summary"},
	}
	msg := &state.Message{
		EventID:    "$link-retry",
		RoomID:     rid,
		Sender:     "@alice:example.org",
		SenderName: "Alice",
		Body:       "see " + rawURL,
		PreviewURL: rawURL,
		Timestamp:  time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC),
	}
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Links"}
		s.UpsertMessageLocked(rid, msg)
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.urlPreviewHook = stub
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))

	// First fetch fails; card stays hidden until retry succeeds.
	waitUntilUI(t, app, 20*time.Millisecond, 2*time.Second, func() bool {
		return stub.calls.Load() >= 1
	})
	if len(app.Query("id:link-preview")) != 0 {
		t.Fatal("failed preview should not render card yet")
	}

	// Advancing past retryDelay triggers automatic retry and renders the card.
	app.Advance(400 * time.Millisecond)
	waitUntilUI(t, app, 20*time.Millisecond, 2*time.Second, func() bool {
		return len(app.Query("text:Loaded On Retry")) == 1
	})
}

func TestLinkPreviewCardRetriesOnConnectionRecovery(t *testing.T) {
	rid := id.RoomID("!links-recover:example.org")
	const rawURL = "https://example.org/recovered"
	stub := &stubURLPreviewService{
		failFirst:  1,
		retryDelay: 0, // disable timer retry so only recovery signal triggers refetch
		preview:    &state.LinkPreview{URL: rawURL, Title: "Recovered Card", Description: "Back online"},
	}
	msg := &state.Message{
		EventID:    "$link-recover",
		RoomID:     rid,
		Sender:     "@alice:example.org",
		SenderName: "Alice",
		Body:       "see " + rawURL,
		PreviewURL: rawURL,
		Timestamp:  time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC),
	}
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Links"}
		s.UpsertMessageLocked(rid, msg)
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.urlPreviewHook = stub
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))

	waitUntilUI(t, app, 20*time.Millisecond, 2*time.Second, func() bool {
		return stub.calls.Load() == 1
	})
	if len(app.Query("id:link-preview")) != 0 {
		t.Fatal("failed preview rendered card before recovery")
	}

	stub.retryGen.Add(1)
	a.NotifyStateChanged()
	waitUntilUI(t, app, 20*time.Millisecond, 2*time.Second, func() bool {
		return len(app.Query("text:Recovered Card")) == 1
	})
}
