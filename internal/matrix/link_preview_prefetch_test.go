// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"encoding/json/jsontext"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.mau.fi/util/jsontime"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli"
	"crychic/internal/hicli/database"
	"crychic/internal/hicli/jsoncmd"
	"crychic/internal/state"
)

func TestSyncPrefetchesLinkPreviewsCardsWouldShow(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var fetched []string
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u := r.URL.Query().Get("url")
		mu.Lock()
		fetched = append(fetched, u)
		mu.Unlock()
		_, _ = io.WriteString(w, `{"og:title":"Title of `+u+`"}`)
	}))
	defer hs.Close()
	cli, err := mautrix.NewClient(hs.URL, "@me:example.org", "token")
	if err != nil {
		t.Fatal(err)
	}
	plain, enc := id.RoomID("!plain:example.org"), id.RoomID("!enc:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Rooms[plain] = &state.Room{ID: plain}
		s.Rooms[enc] = &state.Room{ID: enc, IsEncrypted: true}
	})
	svc := &Service{roomState: testRoomState(nil), store: st, client: &hicli.HiClient{Client: cli}}
	svc.caps.value.PreviewURLEnabled = true
	svc.linkPreviews.prefetch.open()
	defer svc.linkPreviews.prefetch.reset()

	now := time.Now()
	msg := func(row database.EventRowID, roomID id.RoomID, content string) *database.Event {
		return &database.Event{
			RowID: row, ID: id.EventID("$" + string(rune('a'+row))), RoomID: roomID, Sender: "@alice:example.org",
			Type: "m.room.message", Timestamp: jsontime.UM(now), Content: jsontext.Value(content),
		}
	}
	room := func(evts ...*database.Event) *jsoncmd.SyncRoom {
		sr := &jsoncmd.SyncRoom{Events: evts}
		for _, ev := range evts {
			sr.Timeline = append(sr.Timeline, database.TimelineRowTuple{Timeline: database.TimelinePos{Seq: int64(ev.RowID)}, Event: ev.RowID})
		}
		return sr
	}
	svc.applySyncComplete(&jsoncmd.SyncComplete{Rooms: map[id.RoomID]*jsoncmd.SyncRoom{
		plain: room(
			msg(1, plain, `{"msgtype":"m.text","body":"see https://example.org/a"}`),
			msg(2, plain, `{"msgtype":"m.text","body":"https://example.org/safe","format":"org.matrix.custom.html","formatted_body":"<a href=\"https://evil.example/\">https://example.org/safe</a>"}`),
			msg(3, plain, `{"msgtype":"m.text","body":"https://example.org/bundled","m.url_previews":[{"matched_url":"https://example.org/bundled","og:title":"T"}]}`),
		),
		enc: room(msg(4, enc, `{"msgtype":"m.text","body":"https://example.org/secret"}`)),
	}})

	// Workers leave once every queued link is fetched.
	idle := func() bool {
		p := &svc.linkPreviews.prefetch
		p.mu.Lock()
		defer p.mu.Unlock()
		return p.workers == 0
	}
	deadline := time.Now().Add(10 * time.Second)
	for !idle() {
		if time.Now().After(deadline) {
			t.Fatal("link preview workers still running")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if p := svc.PeekURLPreview("https://example.org/a"); p == nil || p.Title != "Title of https://example.org/a" {
		t.Fatalf("cached preview = %+v, want the prefetched one", p)
	}
	svc.linkPreviews.prefetch.reset()
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(fetched, []string{"https://example.org/a"}) {
		t.Fatalf("fetched %q, want only the plain room's undisguised link", fetched)
	}
}

func TestLinkPreviewPrefetchQueueDropsOldestWhenFull(t *testing.T) {
	t.Parallel()
	svc := &Service{}
	p := &svc.linkPreviews.prefetch
	// A started context with no workers left keeps the queue still.
	p.workers = linkPreviewPrefetchWorkers
	for i := range linkPreviewPrefetchQueueMax + 2 {
		svc.queueLinkPreview(linkPreviewJob{url: string(rune('A' + i))})
	}
	svc.queueLinkPreview(linkPreviewJob{url: string(rune('A' + linkPreviewPrefetchQueueMax + 1))})
	if len(p.queue) != linkPreviewPrefetchQueueMax || p.queue[0].url != string(rune('A'+2)) {
		t.Fatalf("queue holds %d starting at %q, want %d starting at the third link", len(p.queue), p.queue[0].url, linkPreviewPrefetchQueueMax)
	}
	svc.linkPreviews.prefetch.reset()
	svc.queueLinkPreview(linkPreviewJob{url: "late"})
	if len(p.queue) != 0 {
		t.Fatal("a closed prefetch queued a link from the ended session")
	}
}

func TestLinkPreviewPrefetchRequeuesOnRecovery(t *testing.T) {
	t.Parallel()
	var status atomic.Int32
	status.Store(http.StatusBadGateway)
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if code := int(status.Load()); code != http.StatusOK {
			w.WriteHeader(code)
			return
		}
		_, _ = io.WriteString(w, `{"og:title":"Prefetched After Recovery"}`)
	}))
	defer hs.Close()

	cli, err := mautrix.NewClient(hs.URL, "@me:example.org", "token")
	if err != nil {
		t.Fatal(err)
	}
	plain := id.RoomID("!plain:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) { s.Rooms[plain] = &state.Room{ID: plain} })
	svc := &Service{store: st, client: &hicli.HiClient{Client: cli}}
	svc.caps.value.PreviewURLEnabled = true
	svc.linkPreviews.prefetch.open()
	defer svc.linkPreviews.prefetch.reset()

	const u = "https://example.org/recover-prefetch"
	svc.prefetchURLPreviews([]linkPreviewJob{{room: plain, url: u}})

	waitRetryable := time.Now().Add(5 * time.Second)
	for {
		svc.linkPreviews.prefetch.mu.Lock()
		_, recorded := svc.linkPreviews.prefetch.retryable[u]
		svc.linkPreviews.prefetch.mu.Unlock()
		if recorded {
			break
		}
		if time.Now().After(waitRetryable) {
			t.Fatal("failed prefetch job was not recorded for recovery")
		}
		time.Sleep(5 * time.Millisecond)
	}

	status.Store(http.StatusOK)
	svc.linkPreviews.clearTransientFailures()
	svc.requeueFailedLinkPreviews()

	deadline := time.Now().Add(5 * time.Second)
	for {
		if p := svc.PeekURLPreview(u); p != nil && p.Title == "Prefetched After Recovery" {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("PeekURLPreview = %+v, want prefetched preview after recovery", svc.PeekURLPreview(u))
		}
		time.Sleep(5 * time.Millisecond)
	}
}
