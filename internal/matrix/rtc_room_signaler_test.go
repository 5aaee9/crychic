// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"crychic/internal/matrix/rtcwire"
)

func TestRoomSignalerRearmsAfterStateWrite(t *testing.T) {
	cli, reqs := newDelayedEventsTestClient(t, func(w http.ResponseWriter, r delayedRequest) {
		switch {
		case strings.HasSuffix(r.path, "/old/restart"):
			writeMatrixError(w, 404, "M_NOT_FOUND", "cancelled by state write")
		case strings.Contains(r.path, "/delayed_event/"):
			io.WriteString(w, `{"delay_id":"new"}`)
		default:
			io.WriteString(w, `{"event_id":"$state"}`)
		}
	})
	c := &CallSession{RoomID: "!r:x", UserID: "@me:x", DeviceID: "D", SFU: CallSFU{ServiceURL: "https://sfu.example"}, now: time.Now, delayID: "old"}
	g := &roomSignaler{cli: cli, c: c, key: roomMemberKey(c, "org.matrix.msc3757.v1"), delayed: DelayedEventsStable, delay: 15 * time.Second}
	if err := g.sendMember(t.Context(), c.RoomID, c.joinContent()); err != nil {
		t.Fatal(err)
	}
	if len(*reqs) != 3 || c.delayID != "new" {
		t.Fatalf("delay=%s requests=%+v", c.delayID, *reqs)
	}
	join, leave := (*reqs)[0], (*reqs)[2]
	if !strings.HasSuffix(join.path, "/state/"+rtcwire.RoomStateEvent+"/@me:x_D_m.call") || join.body["device_id"] != "D" {
		t.Fatalf("join: %+v", join)
	}
	body, ok := leave.body["content"].(map[string]any)
	if !ok || len(body) != 0 || leave.body["state_key"] != "@me:x_D_m.call" || leave.body["delay_ms"] != float64(15000) {
		t.Fatalf("leave: %+v", leave)
	}
}

func TestRoomSignalerLegacyRequiresDelayID(t *testing.T) {
	cli, reqs := newDelayedEventsTestClient(t, func(w http.ResponseWriter, r delayedRequest) { io.WriteString(w, `{"event_id":"$immediate"}`) })
	c := &CallSession{UserID: "@me:x", DeviceID: "D"}
	g := &roomSignaler{cli: cli, key: roomMemberKey(c, "12"), delayed: DelayedEventsLegacy}
	_, err := g.scheduleLeave(t.Context(), "!r:x", rtcwire.Membership{}, 20*time.Second)
	if !errors.Is(err, ErrDelayedEventsUnsupported) {
		t.Fatal(err)
	}
	r := (*reqs)[0]
	if !strings.HasSuffix(r.path, "/state/"+rtcwire.RoomStateEvent+"/_@me:x_D_m.call") || r.query != "org.matrix.msc4140.delay=20000" || len(r.body) != 0 {
		t.Fatalf("legacy leave: %+v", r)
	}
}
