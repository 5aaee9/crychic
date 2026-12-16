// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"crychic/internal/matrix/rtcwire"
	"encoding/json/jsontext"

	"encoding/json/v2"
	"testing"
	"time"

	"crychic/internal/hicli/database"
	"crychic/internal/state"
	"go.mau.fi/util/jsontime"
)

func TestParseRTCMember(t *testing.T) {
	tests := []struct {
		raw string
		ok  bool
	}{
		{`{"slot_id":"m.call#room","member":{"id":"a","membership":"join"},"application":{"type":"m.call"},"sticky_key":"a"}`, true},
		{`{"slot_id":"m.call#room","member":{"id":"a","membership":"leave"},"sticky_key":"a"}`, true},
		{`{"slot_id":"m.call#room","member":{"id":"a","membership":"join"},"sticky_key":"a"}`, false},
		{`{"slot_id":"m.call#room","member":{"id":"a","membership":"join"},"application":{"type":"m.call"},"sticky_key":"b"}`, false},
		{`{"slot_id":"m.call#room","member":{"id":"a","membership":"maybe"},"sticky_key":"a"}`, false},
		{`{"member":{"id":"a","membership":"leave"},"sticky_key":"a"}`, false},
	}
	for _, tc := range tests {
		if _, ok := rtcwire.ParseMember(jsontext.Value(tc.raw)); ok != tc.ok {
			t.Errorf("%s: ok=%v", tc.raw, ok)
		}
	}
	c, _ := rtcwire.ParseMember(jsontext.Value(`{"slot_id":"m.call#room","member":{"id":"a","membership":"join"},"application":{"type":"m.call"},"transports":{"published":[{"type":"livekit","url":"wss://x"}],"can_subscribe":["livekit"]},"sticky_key":"a"}`))
	if tr, ok := c.LiveKitTransport(); !ok || tr.Type != rtcwire.LiveKit || tr.URL != "wss://x" || !c.CanSubscribeLiveKit() {
		t.Errorf("legacy transport not recognised: %+v", c.Transports)
	}
}

func TestRTCMemberElementCallCompat(t *testing.T) {
	// What matrix-js-sdk's StickyEventMembershipManager sends.
	ec, ok := rtcwire.ParseMember(jsontext.Value(`{"application":{"type":"m.call","intent":"m.audio","m.call.intent":"audio"},"slot_id":"m.call#ROOM","transports":{"published":[{"type":"livekit","url":"wss://sfu"},{"type":"m.livekit","url":"wss://sfu"}],"can_subscribe":["livekit","m.livekit"]},"member":{"device_id":"DEV","user_id":"@a:x","id":"m1","membership":"join"},"msc4354_sticky_key":"m1"}`))
	if !ok || !rtcwire.IsCallSlot(ec.SlotID) || ec.StickyKey != "m1" {
		t.Fatalf("Element Call member rejected: %+v", ec)
	}
	if _, ok := rtcwire.ParseMember(jsontext.Value(`{"slot_id":"m.call#ROOM","member":{"id":"m1","membership":"leave"},"sticky_key":"m1","msc4354_sticky_key":"m2"}`)); ok {
		t.Error("conflicting sticky keys accepted")
	}

	c := &CallSession{slot: callSlotState{id: rtcwire.ElementSlot}, MemberID: "m1", UserID: "@me:x", DeviceID: "DEV", SFU: CallSFU{URL: "wss://sfu"}}
	var got map[string]any
	raw, _ := json.Marshal(c.joinContent())
	_ = json.Unmarshal(raw, &got)
	member := got["member"].(map[string]any)
	app := got["application"].(map[string]any)
	// matrix-js-sdk's checkRtcMembershipData requirements.
	if got["slot_id"] != "m.call#ROOM" || member["user_id"] != "@me:x" || member["device_id"] != "DEV" ||
		got["msc4354_sticky_key"] != "m1" || got["sticky_key"] != "m1" || app["m.call.intent"] != "audio" {
		t.Errorf("join content %s", raw)
	}
	if back, ok := rtcwire.ParseMember(raw); !ok || !back.CanSubscribeLiveKit() {
		t.Errorf("own join content does not parse: %s", raw)
	}
}

func TestParseRTCEncryptionKey(t *testing.T) {
	for raw, want := range map[string]bool{
		`{"room_id":"!r:x","member_id":"m","media_key":{"index":0,"key":"AAAA"},"keys":{"index":0,"key":"AAAA"},"member":{"id":"m","claimed_device_id":"D"}}`: true,
		// Older matrix-js-sdk versions.
		`{"room_id":"!r:x","keys":{"index":3,"key":"AAAA"},"member":{"id":"m","claimed_device_id":"D"}}`: true,
		`{"room_id":"!r:x","media_key":{"index":0,"key":"AAAA"}}`:                                        false,
		`{"room_id":"!r:x","member_id":"m","media_key":{"index":256,"key":"AAAA"}}`:                      false,
	} {
		if _, ok := rtcwire.ParseEncryptionKey("@a:x", jsontext.Value(raw)); ok != want {
			t.Errorf("%s: %v", raw, ok)
		}
	}
}

func TestSlotOpenFor(t *testing.T) {
	open := rtcwire.Slot{Status: rtcwire.SlotOpen, Application: &rtcwire.Application{Type: rtcwire.ApplicationCall}}
	enc := open
	enc.Encryption = &rtcwire.SlotEncryption{Type: "org.matrix.msc4143.per_member"}
	if !open.OpenFor(rtcwire.ApplicationCall, false) || open.OpenFor(rtcwire.ApplicationCall, true) {
		t.Error("unencrypted slot")
	}
	if !enc.OpenFor(rtcwire.ApplicationCall, true) || enc.OpenFor(rtcwire.ApplicationCall, false) {
		t.Error("encrypted slot")
	}
	if (rtcwire.Slot{Status: rtcwire.SlotClosed, Application: open.Application}).OpenFor(rtcwire.ApplicationCall, false) {
		t.Error("closed slot")
	}
}

func TestParseRTCInviteAndDecline(t *testing.T) {
	for raw, ok := range map[string]bool{
		`{"slot_id":"m.call#room","sender_ts":1,"lifetime":90000,"m.mentions":{"user_ids":["@a:x"]},"sticky_key":"m.call#room"}`: true,
		`{"slot_id":"m.call#room","sender_ts":1,"lifetime":90000,"m.mentions":{"room":true},"sticky_key":"m.call#room"}`:         true,
		`{"slot_id":"m.call#room","sender_ts":1,"lifetime":90000,"m.mentions":{},"sticky_key":"m.call#room"}`:                    false,
		`{"slot_id":"m.call#room","sender_ts":1,"lifetime":90000,"m.mentions":{"room":true},"sticky_key":"x"}`:                   false,
		`{"sticky_key":"m.call#room"}`: true,
	} {
		if _, got := rtcwire.ParseInvite(jsontext.Value(raw)); got != ok {
			t.Errorf("invite %s: %v", raw, got)
		}
	}
	if _, ok := rtcwire.ParseDecline(jsontext.Value(`{"m.relates_to":{"rel_type":"m.reference","event_id":"$i"},"sticky_key":"$i"}`)); !ok {
		t.Error("valid decline rejected")
	}
	if _, ok := rtcwire.ParseDecline(jsontext.Value(`{"m.relates_to":{"rel_type":"m.reference","event_id":"$i"},"sticky_key":"$j"}`)); ok {
		t.Error("mismatched decline accepted")
	}
}

func TestRTCEventsHiddenFromTimeline(t *testing.T) {
	for _, typ := range []string{rtcwire.Stable.Member, rtcwire.Unstable.Member, rtcwire.DeclineType, rtcwire.InviteType} {
		if !isHiddenTimelineEvent(&database.Event{}, typ, []byte(`{}`)) {
			t.Errorf("%s shown", typ)
		}
	}
	sticky := &database.Event{StickyDuration: jsontime.MS(time.Hour)}
	if !isHiddenTimelineEvent(sticky, "m.room.encrypted", []byte(`{}`)) {
		t.Error("undecryptable sticky event shown")
	}
	if isHiddenTimelineEvent(&database.Event{}, "m.room.encrypted", []byte(`{}`)) {
		t.Error("undecryptable message hidden")
	}
}

func TestSlotStatusEvents(t *testing.T) {
	s := &Service{}
	key := rtcwire.ElementSlot
	for raw, want := range map[string]state.StatusKind{
		`{"status":"open","application":{"type":"m.call"}}`:   state.StatusCallsEnabled,
		`{"status":"closed","application":{"type":"m.call"}}`: state.StatusCallsDisabled,
	} {
		m := s.convertStateEvent(&database.Event{Type: rtcwire.Stable.Slot, StateKey: &key, Content: jsontext.Value(raw), Sender: "@a:x"})
		if m == nil || m.StatusKind != want {
			t.Errorf("%s: %+v", raw, m)
		}
	}
	other := "m.call#line1"
	if s.convertStateEvent(&database.Event{Type: rtcwire.Stable.Slot, StateKey: &other, Content: jsontext.Value(`{"status":"open"}`)}) != nil {
		t.Error("other slot shown")
	}
}
