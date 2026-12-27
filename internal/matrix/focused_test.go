// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"crychic/internal/hicli/database"
	"go.mau.fi/util/jsontime"
	"maunium.net/go/mautrix/id"

	"crychic/internal/matrix/mxerr"
	"crychic/internal/state"
)

type focusedContextHomeserver struct {
	mu           sync.Mutex
	contextCalls int
	messageCalls []string
}

func (f *focusedContextHomeserver) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	base := time.UnixMilli(1700000000000)
	msg := func(eventID id.EventID, offsetSec int, body string) map[string]any {
		return map[string]any{
			"type":             "m.room.message",
			"event_id":         eventID,
			"room_id":          paginateRoom,
			"sender":           "@bob:example.org",
			"origin_server_ts": base.Add(time.Duration(offsetSec) * time.Second).UnixMilli(),
			"content":          map[string]any{"msgtype": "m.text", "body": body},
		}
	}

	if r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/context/") {
		f.mu.Lock()
		f.contextCalls++
		f.mu.Unlock()
		_ = json.MarshalEncode(jsontext.NewEncoder(w), map[string]any{
			"start": "b_tok_1",
			"end":   "f_tok_1",
			// Matrix /context returns events_before in reverse chronological order.
			"events_before": []map[string]any{
				msg("$m4", 4, "msg 4"),
				msg("$m3", 3, "msg 3"),
			},
			"event": msg("$m5", 5, "msg 5"),
			"events_after": []map[string]any{
				msg("$m6", 6, "msg 6"),
				msg("$m7", 7, "msg 7"),
			},
		})
		return
	}

	if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/messages") {
		dir := r.URL.Query().Get("dir")
		from := r.URL.Query().Get("from")
		f.mu.Lock()
		f.messageCalls = append(f.messageCalls, dir+":"+from)
		f.mu.Unlock()

		switch dir + ":" + from {
		case "b:b_tok_1":
			// DirectionBackward returns newest first.
			_ = json.MarshalEncode(jsontext.NewEncoder(w), map[string]any{
				"start": from,
				"end":   "",
				"chunk": []map[string]any{
					msg("$m2", 2, "msg 2"),
					msg("$m1", 1, "msg 1"),
				},
			})
		case "f:f_tok_1":
			// DirectionForward returns oldest first; $m9 overlaps with live timeline.
			_ = json.MarshalEncode(jsontext.NewEncoder(w), map[string]any{
				"start": from,
				"end":   "f_tok_2",
				"chunk": []map[string]any{
					msg("$m8", 8, "msg 8"),
					msg("$m9", 9, "msg 9"),
				},
			})
		default:
			_ = json.MarshalEncode(jsontext.NewEncoder(w), map[string]any{"start": from, "end": "", "chunk": []map[string]any{}})
		}
		return
	}

	w.WriteHeader(http.StatusNotFound)
	_, _ = w.Write([]byte(`{"errcode":"M_UNRECOGNIZED","error":"unexpected"}`))
}

func newFocusedTestService(t *testing.T, hs http.Handler) *Service {
	t.Helper()
	svc := newHicliTestService(t, hs)
	ctx := context.Background()
	if err := svc.client.DB.Room.CreateRow(ctx, paginateRoom); err != nil {
		t.Fatalf("create room: %v", err)
	}
	base := time.UnixMilli(1700000000000)
	svc.store.WithLock(func(st *state.Store) {
		st.Account.UserID = inviteSelf
		st.Rooms[paginateRoom] = &state.Room{ID: paginateRoom}
		st.Timelines[paginateRoom] = []*state.Message{
			{EventID: "$m9", RoomID: paginateRoom, Sender: "@bob:example.org", Timestamp: base.Add(9 * time.Second), Body: "msg 9 live"},
			{EventID: "$m10", RoomID: paginateRoom, Sender: "@bob:example.org", Timestamp: base.Add(10 * time.Second), Body: "msg 10 live"},
		}
	})
	return svc
}

func focusedEventIDs(svc *Service) []id.EventID {
	var out []id.EventID
	svc.store.WithRLock(func(st *state.Store) {
		if ft := st.FocusedTimelines[paginateRoom]; ft != nil {
			for _, m := range ft.Messages {
				out = append(out, m.EventID)
			}
		}
	})
	return out
}

func TestFocusMessageLoadsContextAndPaginatesBothDirections(t *testing.T) {
	t.Parallel()
	hs := &focusedContextHomeserver{}
	svc := newFocusedTestService(t, hs)
	ctx := context.Background()

	resolved, focusErr := svc.FocusMessage(ctx, paginateRoom, "$m5")
	if focusErr != nil || resolved != "$m5" {
		t.Fatalf("FocusMessage = (%q, %v), want ($m5, nil)", resolved, focusErr)
	}

	wantInitial := []id.EventID{"$m3", "$m4", "$m5", "$m6", "$m7"}
	if got := focusedEventIDs(svc); strings.Join(eventIDStrings(got), ",") != strings.Join(eventIDStrings(wantInitial), ",") {
		t.Fatalf("focused messages = %v, want %v", got, wantInitial)
	}

	// Live timeline must remain untouched.
	svc.store.WithRLock(func(st *state.Store) {
		if len(st.Timelines[paginateRoom]) != 2 {
			t.Fatalf("live timeline len = %d, want 2", len(st.Timelines[paginateRoom]))
		}
		ft := st.FocusedTimelines[paginateRoom]
		if ft.HistoryStart != state.HistoryMore || ft.HistoryEnd != state.HistoryMore {
			t.Fatalf("focused history bounds = (%v, %v), want (More, More)", ft.HistoryStart, ft.HistoryEnd)
		}
	})

	if err := svc.PaginateFocusedOlder(ctx, paginateRoom); err != nil {
		t.Fatalf("PaginateFocusedOlder: %v", err)
	}
	wantAfterOlder := []id.EventID{"$m1", "$m2", "$m3", "$m4", "$m5", "$m6", "$m7"}
	if got := focusedEventIDs(svc); strings.Join(eventIDStrings(got), ",") != strings.Join(eventIDStrings(wantAfterOlder), ",") {
		t.Fatalf("focused after older = %v, want %v", got, wantAfterOlder)
	}
	svc.store.WithRLock(func(st *state.Store) {
		if got := st.FocusedTimelines[paginateRoom].HistoryStart; got != state.HistoryReached {
			t.Fatalf("HistoryStart after empty end token = %v, want HistoryReached", got)
		}
	})

	if err := svc.PaginateFocusedNewer(ctx, paginateRoom); err != nil {
		t.Fatalf("PaginateFocusedNewer: %v", err)
	}
	// Bridging onto live appends $m8, then splices cloned $m9 and $m10 from live.
	wantAfterNewer := []id.EventID{"$m1", "$m2", "$m3", "$m4", "$m5", "$m6", "$m7", "$m8", "$m9", "$m10"}
	if got := focusedEventIDs(svc); strings.Join(eventIDStrings(got), ",") != strings.Join(eventIDStrings(wantAfterNewer), ",") {
		t.Fatalf("focused after newer = %v, want %v", got, wantAfterNewer)
	}
	svc.store.WithRLock(func(st *state.Store) {
		ft := st.FocusedTimelines[paginateRoom]
		if ft.HistoryEnd != state.HistoryReached || ft.EndToken != "" {
			t.Fatalf("HistoryEnd=%v EndToken=%q after reaching live, want (HistoryReached, empty)", ft.HistoryEnd, ft.EndToken)
		}
		if ft.Messages[len(ft.Messages)-1] == st.Timelines[paginateRoom][1] {
			t.Fatal("focused and live slices must not share *state.Message pointers")
		}
	})
}

func TestFocusMessageInLiveClearsFocusedAndSkipsContext(t *testing.T) {
	t.Parallel()
	hs := &focusedContextHomeserver{}
	svc := newFocusedTestService(t, hs)
	ctx := context.Background()

	if _, focusErr := svc.FocusMessage(ctx, paginateRoom, "$m5"); focusErr != nil {
		t.Fatal("initial FocusMessage failed")
	}
	resolved, focusErr := svc.FocusMessage(ctx, paginateRoom, "$m10")
	if focusErr != nil || resolved != "$m10" {
		t.Fatalf("FocusMessage on live event = (%q, %v), want ($m10, nil)", resolved, focusErr)
	}
	hs.mu.Lock()
	calls := hs.contextCalls
	hs.mu.Unlock()
	if calls != 1 {
		t.Fatalf("contextCalls = %d, want 1 (live event should not hit /context)", calls)
	}
	svc.store.WithRLock(func(st *state.Store) {
		if st.FocusedTimelines[paginateRoom] != nil {
			t.Fatal("expected FocusedTimeline to be cleared when targeting a live event")
		}
	})
}

func TestFocusHiddenDeletedMessageKeepsHistory(t *testing.T) {
	t.Parallel()
	const rid id.RoomID = "!a:example.org"
	svc := newHicliTestService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"event":{"type":"m.room.message","event_id":"$remote","room_id":"!a:example.org",
			"sender":"@alice:example.org","content":{},"unsigned":{"redacted_because":{"event_id":"$redaction","type":"m.room.redaction"}}}}`))
	}))
	ctx := t.Context()
	db := svc.client.DB
	if err := db.Room.CreateRow(ctx, rid); err != nil {
		t.Fatal(err)
	}
	deleted := storeThreadEvent(t, db, "$cached", "@alice:example.org", "", 1000, true)
	if _, err := db.Timeline.Append(ctx, rid, []database.EventRowID{deleted}); err != nil {
		t.Fatal(err)
	}
	svc.SetPreviewFilters(false, true)
	previous := &state.FocusedTimeline{TargetEventID: "$old"}
	svc.store.WithLock(func(st *state.Store) { st.SetFocusedTimelineLocked(rid, previous) })
	for _, target := range []id.EventID{"$remote", "$cached"} {
		if _, err := svc.FocusMessage(ctx, rid, target); err != mxerr.ErrHiddenDeletedMessage {
			t.Fatalf("FocusMessage(%s) = %v, want hidden deleted message", target, err)
		}
		svc.store.WithRLock(func(st *state.Store) {
			if st.FocusedTimelines[rid] != previous {
				t.Fatalf("jump to %s changed the current history", target)
			}
		})
	}
}

func TestFocusMessageCancelledDoesNotInstallFocusedTimeline(t *testing.T) {
	t.Parallel()
	hs := &focusedContextHomeserver{}
	svc := newFocusedTestService(t, hs)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if _, focusErr := svc.FocusMessage(ctx, paginateRoom, "$m5"); focusErr == nil {
		t.Fatal("expected cancelled FocusMessage to return an error")
	}
	svc.store.WithRLock(func(st *state.Store) {
		if st.FocusedTimelines[paginateRoom] != nil {
			t.Fatal("cancelled FocusMessage must not install a FocusedTimeline")
		}
	})
}

func TestFocusedTimelineDecryptionAndReactionIsolation(t *testing.T) {
	t.Parallel()
	hs := &focusedContextHomeserver{}
	svc := newFocusedTestService(t, hs)

	base := time.UnixMilli(1700000000000)
	svc.store.WithLock(func(st *state.Store) {
		st.SetFocusedTimelineLocked(paginateRoom, &state.FocusedTimeline{
			TargetEventID: "$enc1",
			Messages: []*state.Message{
				{EventID: "$enc1", RoomID: paginateRoom, Sender: "@bob:example.org", Timestamp: base, DecryptionError: "missing key"},
			},
			HistoryStart: state.HistoryReached,
			HistoryEnd:   state.HistoryMore,
		})
	})

	svc.ingestDecryptedEvent(paginateRoom, &database.Event{
		RoomID:        paginateRoom,
		ID:            "$enc1",
		Sender:        "@bob:example.org",
		Type:          "m.room.encrypted",
		DecryptedType: "m.room.message",
		Decrypted:     jsontext.Value(`{"msgtype":"m.text","body":"decrypted secret"}`),
		Timestamp:     jsontime.UM(base),
		TimelinePos:   database.TimelinePos{},
	})

	svc.store.WithLock(func(st *state.Store) {
		applyLocalReactionDeltaLocked(st, paginateRoom, "$enc1", "👍", "$react1", 1)
	})

	svc.store.WithRLock(func(st *state.Store) {
		if len(st.Timelines[paginateRoom]) != 2 {
			t.Fatalf("decrypted detached event polluted live timeline: len=%d, want 2", len(st.Timelines[paginateRoom]))
		}
		ft := st.FocusedTimelines[paginateRoom]
		if ft == nil || len(ft.Messages) != 1 {
			t.Fatalf("unexpected focused timeline: %+v", ft)
		}
		if ft.Messages[0].Body != "decrypted secret" || ft.Messages[0].DecryptionError != "" {
			t.Fatalf("focused message not updated after decryption: %+v", ft.Messages[0])
		}
		if len(ft.Messages[0].Reactions) != 1 || ft.Messages[0].Reactions[0].Key != "👍" {
			t.Fatalf("focused message reaction missing: %+v", ft.Messages[0].Reactions)
		}
	})
}

func eventIDStrings(ids []id.EventID) []string {
	out := make([]string, len(ids))
	for i, eid := range ids {
		out[i] = string(eid)
	}
	return out
}

// focusedPagedHomeserver serves one /context response and a scripted set of
// /messages pages keyed by "dir:from", so tests can follow pagination tokens
// across several pages.
type focusedPagedHomeserver struct {
	mu           sync.Mutex
	context      map[string]any
	pages        map[string]map[string]any
	messageCalls []string
}

func (f *focusedPagedHomeserver) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/context/") {
		_ = json.MarshalEncode(jsontext.NewEncoder(w), f.context)
		return
	}
	if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/messages") {
		key := r.URL.Query().Get("dir") + ":" + r.URL.Query().Get("from")
		f.mu.Lock()
		f.messageCalls = append(f.messageCalls, key)
		page, ok := f.pages[key]
		f.mu.Unlock()
		if !ok {
			page = map[string]any{"start": r.URL.Query().Get("from"), "chunk": []map[string]any{}}
		}
		_ = json.MarshalEncode(jsontext.NewEncoder(w), page)
		return
	}
	w.WriteHeader(http.StatusNotFound)
	_, _ = w.Write([]byte(`{"errcode":"M_UNRECOGNIZED","error":"unexpected"}`))
}

func (f *focusedPagedHomeserver) calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.messageCalls...)
}

func focusedTestMessage(eventID id.EventID, offsetSec int) map[string]any {
	return map[string]any{
		"type":             "m.room.message",
		"event_id":         eventID,
		"room_id":          paginateRoom,
		"sender":           "@bob:example.org",
		"origin_server_ts": time.UnixMilli(1700000000000).Add(time.Duration(offsetSec) * time.Second).UnixMilli(),
		"content":          map[string]any{"msgtype": "m.text", "body": string(eventID)},
	}
}

// focusedTestReaction is an event the timeline does not render on its own.
func focusedTestReaction(eventID, target id.EventID, offsetSec int) map[string]any {
	return map[string]any{
		"type":             "m.reaction",
		"event_id":         eventID,
		"room_id":          paginateRoom,
		"sender":           "@bob:example.org",
		"origin_server_ts": time.UnixMilli(1700000000000).Add(time.Duration(offsetSec) * time.Second).UnixMilli(),
		"content": map[string]any{"m.relates_to": map[string]any{
			"rel_type": "m.annotation", "event_id": target, "key": "👍",
		}},
	}
}

func focusedHistoryBounds(svc *Service) (start, end state.HistoryStart, startTok, endTok string) {
	svc.store.WithRLock(func(st *state.Store) {
		if ft := st.FocusedTimelines[paginateRoom]; ft != nil {
			start, end, startTok, endTok = ft.HistoryStart, ft.HistoryEnd, ft.StartToken, ft.EndToken
		}
	})
	return
}

func TestFocusedPaginationFollowsTokensAcrossPages(t *testing.T) {
	t.Parallel()
	hs := &focusedPagedHomeserver{
		context: map[string]any{
			"start":         "b1",
			"end":           "f1",
			"events_before": []map[string]any{focusedTestMessage("$c4", 4)},
			"event":         focusedTestMessage("$c5", 5),
			"events_after":  []map[string]any{focusedTestMessage("$c6", 6)},
		},
		pages: map[string]map[string]any{
			// Backward pages are newest first.
			"b:b1": {"start": "b1", "end": "b2", "chunk": []map[string]any{focusedTestMessage("$c3", 3)}},
			"b:b2": {"start": "b2", "end": "b3", "chunk": []map[string]any{focusedTestMessage("$c2", 2)}},
			"b:b3": {"start": "b3", "chunk": []map[string]any{focusedTestMessage("$c1", 1)}},
			// Forward pages are oldest first.
			"f:f1": {"start": "f1", "end": "f2", "chunk": []map[string]any{focusedTestMessage("$c7", 7)}},
			"f:f2": {"start": "f2", "end": "f3", "chunk": []map[string]any{focusedTestMessage("$c8", 8)}},
		},
	}
	svc := newFocusedTestService(t, hs)
	ctx := context.Background()

	if resolved, focusErr := svc.FocusMessage(ctx, paginateRoom, "$c5"); focusErr != nil || resolved != "$c5" {
		t.Fatalf("FocusMessage = (%q, %v), want ($c5, nil)", resolved, focusErr)
	}

	// Each call loads one page and saves the next token for the following call.
	for i, want := range []struct {
		ids      string
		startTok string
		start    state.HistoryStart
	}{
		{"$c3,$c4,$c5,$c6", "b2", state.HistoryMore},
		{"$c2,$c3,$c4,$c5,$c6", "b3", state.HistoryMore},
		{"$c1,$c2,$c3,$c4,$c5,$c6", "", state.HistoryReached},
	} {
		if err := svc.PaginateFocusedOlder(ctx, paginateRoom); err != nil {
			t.Fatalf("PaginateFocusedOlder #%d: %v", i+1, err)
		}
		if got := strings.Join(eventIDStrings(focusedEventIDs(svc)), ","); got != want.ids {
			t.Fatalf("after older #%d = %s, want %s", i+1, got, want.ids)
		}
		if start, _, startTok, _ := focusedHistoryBounds(svc); start != want.start || startTok != want.startTok {
			t.Fatalf("after older #%d start = (%v, %q), want (%v, %q)", i+1, start, startTok, want.start, want.startTok)
		}
	}

	for i, want := range []struct {
		ids    string
		endTok string
		end    state.HistoryStart
	}{
		{"$c1,$c2,$c3,$c4,$c5,$c6,$c7", "f2", state.HistoryMore},
		{"$c1,$c2,$c3,$c4,$c5,$c6,$c7,$c8", "f3", state.HistoryMore},
		// f3 is unscripted: an empty page means no newer events.
		{"$c1,$c2,$c3,$c4,$c5,$c6,$c7,$c8", "", state.HistoryReached},
	} {
		if err := svc.PaginateFocusedNewer(ctx, paginateRoom); err != nil {
			t.Fatalf("PaginateFocusedNewer #%d: %v", i+1, err)
		}
		if got := strings.Join(eventIDStrings(focusedEventIDs(svc)), ","); got != want.ids {
			t.Fatalf("after newer #%d = %s, want %s", i+1, got, want.ids)
		}
		if _, end, _, endTok := focusedHistoryBounds(svc); end != want.end || endTok != want.endTok {
			t.Fatalf("after newer #%d end = (%v, %q), want (%v, %q)", i+1, end, endTok, want.end, want.endTok)
		}
	}

	wantCalls := "b:b1,b:b2,b:b3,f:f1,f:f2,f:f3"
	// Both ends are reached, so further calls must not hit the server.
	if err := svc.PaginateFocusedOlder(ctx, paginateRoom); err != nil {
		t.Fatalf("PaginateFocusedOlder after start: %v", err)
	}
	if err := svc.PaginateFocusedNewer(ctx, paginateRoom); err != nil {
		t.Fatalf("PaginateFocusedNewer after end: %v", err)
	}
	if got := strings.Join(hs.calls(), ","); got != wantCalls {
		t.Fatalf("/messages calls = %s, want %s", got, wantCalls)
	}
}

func TestFocusedPaginationSkipsPagesWithNothingRendered(t *testing.T) {
	t.Parallel()
	hs := &focusedPagedHomeserver{
		context: map[string]any{
			"start": "b1",
			"end":   "f1",
			"event": focusedTestMessage("$c5", 5),
		},
		pages: map[string]map[string]any{
			"b:b1": {"start": "b1", "end": "b2", "chunk": []map[string]any{focusedTestReaction("$r4", "$c5", 4)}},
			"b:b2": {"start": "b2", "end": "b3", "chunk": []map[string]any{focusedTestMessage("$c3", 3)}},
			"f:f1": {"start": "f1", "end": "f2", "chunk": []map[string]any{focusedTestReaction("$r6", "$c5", 6)}},
			"f:f2": {"start": "f2", "end": "f3", "chunk": []map[string]any{focusedTestMessage("$c7", 7)}},
		},
	}
	svc := newFocusedTestService(t, hs)
	ctx := context.Background()

	if _, focusErr := svc.FocusMessage(ctx, paginateRoom, "$c5"); focusErr != nil {
		t.Fatal("FocusMessage failed")
	}
	// One call keeps following tokens past a page that renders nothing.
	if err := svc.PaginateFocusedOlder(ctx, paginateRoom); err != nil {
		t.Fatalf("PaginateFocusedOlder: %v", err)
	}
	if err := svc.PaginateFocusedNewer(ctx, paginateRoom); err != nil {
		t.Fatalf("PaginateFocusedNewer: %v", err)
	}
	if got, want := strings.Join(eventIDStrings(focusedEventIDs(svc)), ","), "$c3,$c5,$c7"; got != want {
		t.Fatalf("focused messages = %s, want %s", got, want)
	}
	if got, want := strings.Join(hs.calls(), ","), "b:b1,b:b2,f:f1,f:f2"; got != want {
		t.Fatalf("/messages calls = %s, want %s", got, want)
	}
	start, end, startTok, endTok := focusedHistoryBounds(svc)
	if start != state.HistoryMore || startTok != "b3" || end != state.HistoryMore || endTok != "f3" {
		t.Fatalf("bounds = (%v %q, %v %q), want (More b3, More f3)", start, startTok, end, endTok)
	}
}

func TestPromoteFocusedToLiveAfterForwardPaginationReachesLive(t *testing.T) {
	t.Parallel()
	hs := &focusedContextHomeserver{}
	svc := newFocusedTestService(t, hs)
	ctx := context.Background()

	if _, focusErr := svc.FocusMessage(ctx, paginateRoom, "$m5"); focusErr != nil {
		t.Fatal("FocusMessage failed")
	}
	// Live end not reached yet: stay in the focused timeline.
	if switched, _ := svc.PromoteFocusedToLive(paginateRoom, "$m5"); switched {
		t.Fatal("promoted before forward pagination reached live")
	}

	if err := svc.PaginateFocusedNewer(ctx, paginateRoom); err != nil {
		t.Fatalf("PaginateFocusedNewer: %v", err)
	}
	// The top visible event must exist in live to switch without a jump.
	if switched, _ := svc.PromoteFocusedToLive(paginateRoom, "$m6"); switched {
		t.Fatal("promoted while the top event is only in the focused timeline")
	}
	switched, caughtUp := svc.PromoteFocusedToLive(paginateRoom, "$m9")
	if !switched || !caughtUp {
		t.Fatalf("PromoteFocusedToLive = (%v, %v), want (true, true)", switched, caughtUp)
	}
	svc.store.WithRLock(func(st *state.Store) {
		if st.FocusedTimelines[paginateRoom] != nil {
			t.Fatal("focused timeline still installed after promotion")
		}
	})
}

func TestPaginateCachedToEventHydratesAnchorFromSQLite(t *testing.T) {
	t.Parallel()
	hs := &focusedContextHomeserver{}
	svc := newFocusedTestService(t, hs)
	ctx := context.Background()

	// Seed 90 contiguous messages in matrix.db's timeline table.
	var rowIDs []database.EventRowID
	for i := 0; i < 90; i++ {
		ev := &database.Event{
			RoomID:    paginateRoom,
			ID:        id.EventID(fmt.Sprintf("$c%d", i)),
			Sender:    "@alice:example.org",
			Type:      "m.room.message",
			Timestamp: jsontime.UnixMilli{Time: time.UnixMilli(int64(1700000000000 + i*1000))},
			Content:   jsontext.Value(fmt.Sprintf(`{"msgtype":"m.text","body":"msg %d"}`, i)),
			Unsigned:  jsontext.Value(`{}`),
		}
		rid, err := svc.client.DB.Event.Upsert(ctx, ev)
		if err != nil {
			t.Fatalf("upsert %d: %v", i, err)
		}
		rowIDs = append(rowIDs, rid)
	}
	if _, err := svc.client.DB.Timeline.Append(ctx, paginateRoom, rowIDs); err != nil {
		t.Fatalf("append timeline: %v", err)
	}

	// Anchor $c20 is 70 events behind the tail (> 50 tail limit), so
	// PaginateCachedToEvent reads the contiguous slice from tail down to
	// 10 events before $c20 (80 events: $c89..$c10) in one local SQLite read.
	resp, found, err := svc.client.PaginateCachedToEvent(ctx, paginateRoom, "$c20", 50, 10, 400)
	if err != nil {
		t.Fatalf("PaginateCachedToEvent: %v", err)
	}
	if !found || resp == nil {
		t.Fatalf("expected anchor $c20 to be found in SQLite cache, found=%v resp=%v", found, resp)
	}
	if len(resp.Events) != 80 {
		t.Fatalf("len(Events) = %d, want 80 ($c89..$c10)", len(resp.Events))
	}
	if resp.Events[0].ID != "$c89" || resp.Events[len(resp.Events)-1].ID != "$c10" {
		t.Fatalf("range = [%s .. %s], want [$c89 .. $c10]", resp.Events[0].ID, resp.Events[len(resp.Events)-1].ID)
	}

	// FocusMessage resolves $c20 from SQLite with zero network /context calls.
	if resolved, err := svc.FocusMessage(ctx, paginateRoom, "$c20"); err != nil || resolved != "$c20" {
		t.Fatalf("FocusMessage($c20) = (%q, %v), want ($c20, nil)", resolved, err)
	}
	hs.mu.Lock()
	contextCalls := hs.contextCalls
	hs.mu.Unlock()
	if contextCalls != 0 {
		t.Fatalf("contextCalls = %d, want 0 (should resolve from SQLite)", contextCalls)
	}

	// Absent event falls back to the newest 50 events with found=false.
	fallback, found, err := svc.client.PaginateCachedToEvent(ctx, paginateRoom, "$missing", 50, 10, 400)
	if err != nil {
		t.Fatalf("PaginateCachedToEvent missing: %v", err)
	}
	if found || fallback == nil || len(fallback.Events) != 50 {
		t.Fatalf("missing fallback = (found=%v, len=%d), want (false, 50)", found, len(fallback.Events))
	}
}
