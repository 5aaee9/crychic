// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/state"
)

func TestTimelineOrderBannerVisibilityDismissAndReload(t *testing.T) {
	rid := id.RoomID("!scrambled:example.org")
	base := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	mk := func(eid id.EventID, row state.TimelineRowID, offset time.Duration) *state.Message {
		return &state.Message{
			EventID:       eid,
			RoomID:        rid,
			TimelineRowID: row,
			Sender:        "@alice:example.org",
			SenderName:    "Alice",
			MsgType:       "m.text",
			Body:          string(eid),
			Timestamp:     base.Add(offset),
		}
	}

	st := loggedInStoreForI18nTest()
	st.WithLock(func(s *state.Store) {
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Sable Client"}
		// Normal chronological timeline first.
		s.Timelines[rid] = []*state.Message{
			mk("$1", 1, 0),
			mk("$2", 2, time.Hour),
			mk("$3", 3, 2*time.Hour),
		}
		s.TimelineRev[rid] = 1
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	var reloadCalls atomic.Int32
	reloaded := make(chan struct{}, 1)
	a.reloadTimelineFn = func(_ context.Context, roomID id.RoomID) error {
		if roomID != rid {
			return nil
		}
		reloadCalls.Add(1)
		st.WithLock(func(s *state.Store) {
			s.Timelines[rid] = []*state.Message{
				mk("$1", 10, 0),
				mk("$2", 11, time.Hour),
				mk("$3", 12, 2*time.Hour),
			}
			s.TimelineRev[rid]++
		})
		select {
		case reloaded <- struct{}{}:
		default:
		}
		return nil
	}

	app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 680), nsgotest.Environment(core.Environment{Locale: "en-US"}))
	a.selectRoom(rid)
	app.Advance(0)

	count := func(q string) int { return len(app.Query(q)) }
	if count("id:timeline-order-banner") != 0 {
		t.Fatal("banner shown on chronological timeline")
	}

	// Repeated backward jumps >= 1h show the banner.
	st.WithLock(func(s *state.Store) {
		s.Timelines[rid] = []*state.Message{
			mk("$1", 1, 10*time.Hour),
			mk("$2", 2, 1*time.Hour),
			mk("$3", 3, 12*time.Hour),
			mk("$4", 4, 2*time.Hour),
		}
		s.TimelineRev[rid]++
	})
	a.rev.Update(func(n uint64) uint64 { return n + 1 })
	app.Advance(0)

	if count("id:timeline-order-banner") != 1 {
		t.Fatal("expected timeline-order-banner on scrambled timeline")
	}

	// Dismissing hides the banner and keeps it hidden as more events arrive.
	app.Press("id:timeline-order-dismiss")
	app.Advance(0)
	if count("id:timeline-order-banner") != 0 {
		t.Fatal("banner still visible after dismiss")
	}

	st.WithLock(func(s *state.Store) {
		s.Timelines[rid] = append(s.Timelines[rid], mk("$5", 5, 0))
		s.TimelineRev[rid]++
	})
	a.rev.Update(func(n uint64) uint64 { return n + 1 })
	app.Advance(0)
	if count("id:timeline-order-banner") != 0 {
		t.Fatal("banner reappeared after dismiss while still scrambled")
	}

	// Clear dismiss to test Reload action.
	a.dismissedTimelineOrder.Set(a.roomOpKey(rid), false)
	app.Advance(0)
	if count("id:timeline-order-banner") != 1 {
		t.Fatal("expected banner visible again after clearing dismiss")
	}

	app.Press("id:timeline-order-banner >> text:Reload timeline")
	select {
	case <-reloaded:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for reloadTimelineFn")
	}
	a.rev.Update(func(n uint64) uint64 { return n + 1 })
	app.Advance(0)
	if reloadCalls.Load() != 1 {
		t.Fatalf("reload calls = %d, want 1", reloadCalls.Load())
	}
	if count("id:timeline-order-banner") != 0 {
		t.Fatal("banner still visible after reload restored order")
	}
}
