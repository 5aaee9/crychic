// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtcwire

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"testing"

	"maunium.net/go/mautrix/event"
)

func TestElementSticky2025(t *testing.T) {
	// matrix-rust-rtc compat/element_call.rs LEGACY_JOIN
	c, ok := ParseMember([]byte(`{"application":{"type":"m.call","m.call.intent":"video"},"slot_id":"m.call#ROOM","rtc_transports":[{"type":"livekit","url":"wss://mrtc.example.io"}],"member":{"device_id":"D","user_id":"@alice:example.io","id":"a"},"versions":[],"msc4354_sticky_key":"a"}`))
	tr, found := c.LiveKitTransport()
	if !ok || !found || tr.URL != "wss://mrtc.example.io" || !c.CanSubscribeLiveKit() || c.Member.Membership != event.RTCMembershipJoin {
		t.Fatalf("legacy join: %+v", c)
	}
}

func TestParseMember(t *testing.T) {
	for raw, want := range map[string]bool{
		`{"slot_id":"m.call#room","member":{"id":"a","membership":"join"},"application":{"type":"m.call"},"sticky_key":"a"}`: true,
		`{"slot_id":"m.call#room","member":{"id":"a","membership":"leave"},"sticky_key":"a"}`:                                true,
		`{"slot_id":"m.call#room","member":{"id":"a","membership":"join"},"sticky_key":"a"}`:                                 false,
		`{"slot_id":"m.call#room","member":{"id":"a","membership":"join"},"application":{"type":"m.call"},"sticky_key":"b"}`: false,
		`{"slot_id":"m.call#room","member":{"id":"a","membership":"maybe"},"sticky_key":"a"}`:                                false,
		`{"member":{"id":"a","membership":"leave"},"sticky_key":"a"}`:                                                        false,
		`{"slot_id":"m.call#room","member":{"id":"a","membership":"leave"},"sticky_key":"a","msc4354_sticky_key":"b"}`:       false,
	} {
		if _, ok := ParseMember([]byte(raw)); ok != want {
			t.Errorf("%s: ok=%v", raw, ok)
		}
	}
}

func TestElementCallMember(t *testing.T) {
	// What matrix-js-sdk's StickyEventMembershipManager sends.
	c, ok := ParseMember([]byte(`{"application":{"type":"m.call","intent":"m.audio","m.call.intent":"audio"},"slot_id":"m.call#ROOM","transports":{"published":[{"type":"livekit","url":"wss://sfu"},{"type":"m.livekit","url":"wss://sfu"}],"can_subscribe":["livekit","m.livekit"]},"member":{"device_id":"DEV","user_id":"@a:x","id":"m1","membership":"join"},"msc4354_sticky_key":"m1"}`))
	tr, found := c.LiveKitTransport()
	if !ok || !IsCallSlot(c.SlotID) || c.StickyKey != "m1" || !found || tr.Type != LiveKit || tr.URL != "wss://sfu" {
		t.Fatalf("Element Call member rejected: %+v", c)
	}
}

func TestJoinWritesOnlyMatrixRTC(t *testing.T) {
	raw, err := json.Marshal(Join(event.RTCCallSlotID, "m", "DEV", "wss://sfu", "", false))
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"msc4354_sticky_key", "user_id", "device_id", "m.call.intent", `"livekit"`} {
		if bytes.Contains(raw, []byte(field)) {
			t.Errorf("join writes %s: %s", field, raw)
		}
	}
	if c, ok := ParseMember(raw); !ok || c.StickyKey != "m" || !c.CanSubscribeLiveKit() {
		t.Fatalf("join does not parse: %s", raw)
	}
}

func TestEncryptionKeyWire(t *testing.T) {
	key := NewEncryptionKey("!r:x", "m", MediaKey{Key: "AQIDBA", Index: 2})
	raw, err := json.Marshal(&event.Content{Parsed: &key})
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]jsontext.Value
	if err := json.Unmarshal(raw, &fields); err != nil || len(fields) != 3 {
		t.Fatalf("fields outside m.rtc.encryption_key: %s", raw)
	}
	got, ok := ParseEncryptionKey("@a:x", raw)
	if !ok || got.MemberID != "m" || got.MediaKey != (MediaKey{Key: "AQIDBA", Index: 2}) {
		t.Fatalf("roundtrip: %+v %v", got, ok)
	}
}

func TestElementEncryptionKey(t *testing.T) {
	c, ok := ParseEncryptionKey("@a:x", []byte(`{"room_id":"!r:x","device_id":"DEV","keys":{"key":"AQIDBA==","index":2},"member":{"id":"@a:x:DEV","claimed_device_id":"DEV"},"call_id":"","sent_ts":1}`))
	if !ok || c.MemberID != "@a:x:DEV" || c.MediaKey.Index != 2 || c.Member.ClaimedDeviceID != "DEV" {
		t.Fatalf("element key: %+v %v", c, ok)
	}
}

func TestPreStickyKeyHistory(t *testing.T) {
	c, ok := ParseEncryptionKey("@a:x", []byte(`{"room_id":"!r:x","device_id":"D","keys":[{"index":2,"key":"a"},{"index":1,"key":"b"}]}`))
	if !ok || c.MemberID != "@a:x:D" || c.Member.ClaimedDeviceID != "D" || c.MediaKey.Key != "a" {
		t.Fatal("wrong member or key")
	}
}

func TestInvalidEncryptionKeys(t *testing.T) {
	for _, raw := range []string{
		`{"room_id":"!r:x","member_id":"m","media_key":{"key":"a"}}`,
		`{"room_id":"!r:x","member_id":"m","media_key":{"key":"a","index":256}}`,
		`{"room_id":"!r:x","member_id":"m","member":{"id":"other"},"media_key":{"key":"a","index":1}}`,
		`{"room_id":"!r:x","member_id":"m","media_key":{"key":"a","index":1},"keys":{"key":"b","index":1}}`,
	} {
		if _, ok := ParseEncryptionKey("@a:x", []byte(raw)); ok {
			t.Errorf("accepted invalid key: %s", raw)
		}
	}
}
