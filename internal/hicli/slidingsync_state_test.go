// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package hicli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli/database"
	"crychic/internal/hicli/slidingsync"
)

const syncRoom = "!state:example.org"
const slidingPath = "/_matrix/client/unstable/org.matrix.simplified_msc3575/sync"

type wireState struct {
	Required [][2]string `json:"required_state"`
}
type wireRequest struct {
	Lists map[string]wireState `json:"lists"`
	Rooms map[string]wireState `json:"room_subscriptions"`
}

func TestSlidingRequestCoversRoomStates(t *testing.T) {
	captured := make(chan wireRequest, 1)
	h := newSyncTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != slidingPath {
			t.Errorf("unexpected endpoint %s", r.URL.Path)
		}
		var req wireRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
		}
		captured <- req
		fmt.Fprint(w, `{"pos":"p1"}`)
	})
	h.VerificationState.IsVerified = true
	h.slidingConn = &slidingsync.Conn{Client: h.Client, LazyWildcardState: slidingLazyWildcardState}
	h.SetSlidingSubscriptions([]id.RoomID{syncRoom})
	if _, err := h.slidingConn.Sync(t.Context(), h.slidingRequest(slidingsync.Cursors{}, true, &[2]int{0, 9}, true)); err != nil {
		t.Fatal(err)
	}
	req := <-captured
	for name, cfg := range map[string]wireState{"all": req.Lists["all"], "recent": req.Lists["recent"], "subscription": req.Rooms[syncRoom]} {
		for _, tuple := range [][2]string{
			{"m.room.banner", ""}, {"page.codeberg.everypizza.room.banner", ""}, {"m.room.policy", ""}, {"org.matrix.msc4284.policy", ""},
			{"m.policy.rule.user", "*"}, {"m.policy.rule.room", "*"}, {"m.policy.rule.server", "*"}, {"m.room.member", "$LAZY"}, {"m.room.member", "$ME"},
			{"m.rtc.slot", "*"}, {"org.matrix.msc4143.rtc.slot", "*"}, {"org.matrix.msc3401.call.member", "*"}, {"m.room.image_pack", "*"}, {"im.ponies.room_emotes", "*"},
		} {
			if !slices.Contains(cfg.Required, tuple) {
				t.Errorf("%s missing %q", name, tuple)
			}
		}
	}
}

func TestSlidingSyncInitialIncrementalAndReloginRoomState(t *testing.T) {
	const self = "@test:example.org"
	type state struct{ typ, key, field, value string }
	initial := []state{
		{"m.room.create", "", "room_version", "11"}, {"m.room.name", "", "name", "Test"}, {"m.room.member", self, "membership", "join"},
		{"page.codeberg.everypizza.room.banner", "", "url", "mxc://example.org/legacy"}, {"org.matrix.msc4284.policy", "", "via", "legacy.org"}, {"m.policy.rule.user", "rule-1", "entity", "@bad:example.org"},
		{"m.room.banner", "", "url", "mxc://example.org/old"}, {"m.room.policy", "", "via", "old.org"},
	}
	delta := []state{{"m.room.banner", "", "url", "mxc://example.org/new"}, {"m.room.policy", "", "via", "new.org"}, {"m.policy.rule.server", "rule-srv", "entity", "blocked.org"}}
	latest := append(slices.Clone(initial[:len(initial)-2]), delta...)
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != slidingPath {
			http.NotFound(w, r)
			return
		}
		var req wireRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		rows, prev, pos := initial, "", "p1"
		switch requests.Add(1) {
		case 1:
		case 2:
			rows, prev, pos = delta, "p1", "p2"
		case 3:
			rows, pos = latest, "p3"
		default:
			t.Error("unexpected sync")
			return
		}
		if got := r.URL.Query().Get("pos"); got != prev {
			t.Errorf("pos=%q want %q", got, prev)
		}
		var events []any
		for _, row := range rows {
			if !slices.ContainsFunc(req.Lists["all"].Required, func(pair [2]string) bool {
				return (pair[0] == row.typ || pair[0] == "*") && (pair[1] == row.key || pair[1] == "*" || pair[1] == "$ME" && row.key == self)
			}) {
				continue
			}
			events = append(events, map[string]any{"type": row.typ, "state_key": row.key, "sender": self, "event_id": "$" + row.typ + row.value, "origin_server_ts": 100, "content": map[string]string{row.field: row.value}})
		}
		if err := json.NewEncoder(w).Encode(map[string]any{"pos": pos, "extensions": json.RawMessage(`{"e2ee":{"device_one_time_keys_count":{"signed_curve25519":100}}}`), "lists": map[string]any{"all": map[string]int{"count": 1}}, "rooms": map[string]any{syncRoom: map[string]any{"initial": prev == "", "required_state": events}}}); err != nil {
			t.Error(err)
		}
	}))
	defer srv.Close()
	fresh := func() *HiClient {
		h := newSyncTestClient(t, http.NotFound)
		u, err := url.Parse(srv.URL)
		if err != nil {
			t.Fatal(err)
		}
		h.Client.HomeserverURL = u
		h.VerificationState.IsVerified = true
		h.leftSnapshotChecked = true
		h.Account = &database.Account{UserID: self}
		if err := h.DB.Account.Put(t.Context(), h.Account); err != nil {
			t.Fatal(err)
		}
		if err := h.CryptoStore.DB.Upgrade(t.Context()); err != nil {
			t.Fatal(err)
		}
		if err := h.Crypto.Load(t.Context()); err != nil {
			t.Fatal(err)
		}
		return h
	}
	run := func(h *HiClient, pos string, want []state) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		h.SyncHooks.Committed = func(context.Context) { cancel() }
		if err := h.runSlidingSync(ctx); !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		if h.Account.SlidingPos != pos {
			t.Fatalf("pos=%s want %s", h.Account.SlidingPos, pos)
		}
		for _, row := range want {
			evt, err := h.DB.CurrentState.Get(t.Context(), syncRoom, event.Type{Type: row.typ, Class: event.StateEventType}, row.key)
			if err != nil || evt == nil {
				t.Errorf("%s: missing %s/%s: %v", pos, row.typ, row.key, err)
				continue
			}
			var data map[string]any
			if err := json.Unmarshal(evt.Content, &data); err != nil || data[row.field] != row.value {
				t.Errorf("%s: %s got %s want %s: %v", pos, row.typ, evt.Content, row.value, err)
			}
		}
	}
	h := fresh()
	run(h, "p1", initial)
	run(h, "p2", latest)
	run(fresh(), "p3", latest)
}
