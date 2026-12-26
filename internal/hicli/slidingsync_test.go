// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package hicli

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli/database"
	"crychic/internal/hicli/jsoncmd"
)

func TestSlidingLazyWildcardThirdPartyInvite(t *testing.T) {
	for _, m := range slidingLazyWildcardState {
		if m.Type != nil && *m.Type == "m.room.third_party_invite" && m.StateKey == nil {
			return
		}
	}
	t.Fatal("missing wildcard state for m.room.third_party_invite")
}

// Stored rooms were sent with the recent list's timeline_limit. Asked for with
// a lower one, they come back limited and then expanded, so only a client
// without stored rooms leaves the recent list out of its first request.
func TestSlidingFirstRequestRecentList(t *testing.T) {
	type listReq struct {
		Ranges        [][2]int `json:"ranges"`
		TimelineLimit int      `json:"timeline_limit"`
	}
	for _, tc := range []struct {
		name   string
		pos    string
		stored bool
		want   bool
	}{
		{"fresh login", "", false, false},
		{"verified after an unverified sync", "p1", false, false},
		{"restart", "p1", true, true},
		{"expired connection", "", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			lists := make(chan map[string]listReq, 1)
			h := newSyncTestClient(t, func(w http.ResponseWriter, req *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if !strings.HasSuffix(req.URL.Path, "/sync") {
					_, _ = w.Write([]byte("{}"))
					return
				}
				var body struct {
					Lists map[string]listReq `json:"lists"`
				}
				_ = json.NewDecoder(req.Body).Decode(&body)
				select {
				case lists <- body.Lists:
					cancel()
				default:
				}
				w.WriteHeader(http.StatusServiceUnavailable)
			})
			h.Account = &database.Account{UserID: "@test:example.org", SlidingPos: tc.pos}
			h.Client.SpecVersions = &mautrix.RespVersions{}
			h.VerificationState.IsVerified = true
			if tc.stored {
				if err := h.CryptoStore.DB.Upgrade(ctx); err != nil {
					t.Fatal(err)
				}
				if err := h.DB.Room.CreateRow(ctx, sendTestRoom); err != nil {
					t.Fatal(err)
				}
				syncCtx := context.WithValue(ctx, syncContextKey, &syncContext{evt: &jsoncmd.SyncComplete{Rooms: make(map[id.RoomID]*jsoncmd.SyncRoom)}})
				syncJoined(t, h, syncCtx, `{"timeline":{"events":[{"type":"m.room.message","event_id":"$1","origin_server_ts":1,"sender":"@m:x","content":{"msgtype":"m.text","body":"hi"}}]}}`)
			}
			_ = h.runSlidingSync(ctx)
			select {
			case got := <-lists:
				recent, ok := got[slidingRecentListName]
				if ok != tc.want {
					t.Fatalf("first request has the recent list = %v, want %v (lists %v)", ok, tc.want, slices.Sorted(maps.Keys(got)))
				}
				if ok {
					wantRange := [][2]int{{0, slidingFirstBatch - 1}}
					if !slices.Equal(recent.Ranges, wantRange) || recent.TimelineLimit != slidingRecentTimelineLimit {
						t.Fatalf("recent list = %+v, want ranges %v limit %d", recent, wantRange, slidingRecentTimelineLimit)
					}
				}
			case <-time.After(5 * time.Second):
				t.Fatal("no sliding sync request")
			}
		})
	}
}
