// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli/slidingsync"
)

func TestSlidingRoomDetails(t *testing.T) {
	t.Parallel()
	var cleared atomic.Bool
	svc := newHicliTestService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && strings.HasSuffix(r.URL.Path, "/state/m.room.banner/") {
			cleared.Store(true)
		}
		fmt.Fprint(w, `{"event_id":"$sent"}`)
	}))
	ctx := t.Context()
	h := svc.client
	if err := h.DB.Account.Put(ctx, h.Account); err != nil {
		t.Fatal(err)
	}
	if err := h.CryptoStore.DB.Upgrade(ctx); err != nil {
		t.Fatal(err)
	}
	if err := h.Crypto.Load(ctx); err != nil {
		t.Fatal(err)
	}
	const room = "!banner:example.org"
	apply := func(raw, via, banner string) {
		t.Helper()
		var events []*event.Event
		if err := json.Unmarshal([]byte(raw), &events); err != nil {
			t.Fatal(err)
		}
		resp, _ := slidingsync.ToRespSync(&slidingsync.Response{Rooms: map[id.RoomID]*slidingsync.RoomResult{room: {RequiredState: events}}}, "next")
		resp.DeviceOTKCount.SignedCurve25519 = 100
		if err := h.Client.Syncer.ProcessResponse(ctx, resp, "prev"); err != nil {
			t.Fatal(err)
		}
		if p, ok := svc.RoomPolicyServer(ctx, room); !ok || p.Server != via {
			t.Errorf("policy=%+v want %s", p, via)
		}
		if d := svc.GetRoomDetails(ctx, room); d == nil || d.PolicyServer != via || string(d.BannerMXC) != banner {
			t.Fatalf("details=%+v want %s, %s", d, via, banner)
		}
	}
	apply(`[
{"type":"org.matrix.msc4284.policy","event_id":"$p1","sender":"@a:x","state_key":"","content":{"via":"legacy.org"}},
{"type":"page.codeberg.everypizza.room.banner","event_id":"$b1","sender":"@a:x","state_key":"","content":{"url":"mxc://x/legacy"}},
{"type":"m.room.banner","event_id":"$bad","sender":"@a:x","state_key":"wrong","content":{"url":"mxc://x/invalid"}}
]`, "legacy.org", "mxc://x/legacy")
	apply(`[
{"type":"m.room.policy","event_id":"$p2","sender":"@a:x","state_key":"","content":{"via":"stable.org"}},
{"type":"m.room.banner","event_id":"$b2","sender":"@a:x","state_key":"","content":{"url":"mxc://x/stable"}}
]`, "stable.org", "mxc://x/stable")
	if err := svc.ClearRoomBanner(ctx, room); err != nil {
		t.Fatal(err)
	}
	if !cleared.Load() {
		t.Error("stable banner was not cleared")
	}
}
