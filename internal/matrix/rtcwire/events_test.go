// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtcwire

import (
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"maunium.net/go/mautrix/event"
	"testing"
)

func TestElementSticky2025(t *testing.T) {
	// matrix-rust-rtc compat/element_call.rs LEGACY_JOIN
	c, ok := ParseMember([]byte(`{"application":{"type":"m.call","m.call.intent":"video"},"slot_id":"m.call#ROOM","rtc_transports":[{"type":"livekit","livekit_service_url":"https://mrtc.example.io"}],"member":{"device_id":"D","user_id":"@alice:example.io","id":"a"},"versions":[],"msc4354_sticky_key":"a"}`))
	tr, found := c.LiveKitTransport()
	if !ok || !found || tr.LegacyURL != "https://mrtc.example.io" || tr.URL != "" || !c.CanSubscribeLiveKit() || c.Member.Membership != Joined {
		t.Fatalf("legacy join: %+v", c)
	}
	// Transitional dual-field transport retains both media URL and legacy JWT service.
	dual, ok := ParseMember([]byte(`{"application":{"type":"m.call"},"slot_id":"m.call#ROOM","transports":{"published":[{"type":"livekit","url":"wss://media.example","livekit_service_url":"https://jwt.example"}]},"member":{"id":"a","membership":"join"},"sticky_key":"a"}`))
	dtr, found := dual.LiveKitTransport()
	if !ok || !found || dtr.URL != "wss://media.example" || dtr.LegacyURL != "https://jwt.example" {
		t.Fatalf("dual transport: %+v %+v", dual, dtr)
	}
}

func TestLegacyEncryptionKeyFields(t *testing.T) {
	msg := NewEncryptionKey(Unstable.EncryptionKey, "!r:x", "@a:x:DEV", "DEV", MediaKey{Key: "AQIDBA", Index: 2})
	if msg.Keys == nil || msg.Keys.Key != "AQIDBA==" || msg.DeviceID != "DEV" || msg.CallID == nil || *msg.CallID != "" || msg.Session == nil || msg.Session.Application != ApplicationCall {
		t.Fatalf("legacy key: %+v", msg)
	}
	raw, err := json.Marshal(msg)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := ParseEncryptionKey("@a:x", raw)
	if !ok || got.MemberID != "@a:x:DEV" || got.MediaKey.Index != 2 {
		t.Fatalf("roundtrip: %+v %v", got, ok)
	}
}

func TestPreStickyKeyHistory(t *testing.T) {
	c, ok := ParseEncryptionKey("@a:x", []byte(`{"room_id":"!r:x","device_id":"D","keys":[{"index":2,"key":"a"},{"index":1,"key":"b"}]}`))
	if !ok || c.MemberID != "@a:x:D" || c.Member.ClaimedDeviceID != "D" || c.MediaKey.Key != "a" {
		t.Fatal("wrong member or key")
	}
}

func TestMemberAndKeyDialects(t *testing.T) {
	for _, tc := range []struct{ first, slot, member, key string }{
		{"", ElementSlot, Stable.Member, Stable.EncryptionKey},
		{Unstable.Member, ElementSlot, Unstable.Member, Unstable.EncryptionKey},
		{Stable.Member, ElementSlot, Stable.Member, Stable.EncryptionKey},
		{Unstable.Member, SpecSlot, Unstable.Member, Stable.EncryptionKey},
	} {
		if MemberType(tc.first) != tc.member || KeyType(tc.member, tc.slot) != tc.key {
			t.Errorf("wrong dialect for %+v", tc)
		}
	}
	for _, raw := range []string{
		`{"room_id":"!r:x","member_id":"m","media_key":{"key":"a"}}`,
		`{"room_id":"!r:x","member_id":"m","member":{"id":"other"},"media_key":{"key":"a","index":1}}`,
		`{"room_id":"!r:x","member_id":"m","media_key":{"key":"a","index":1},"keys":{"key":"b","index":1}}`,
	} {
		if _, ok := ParseEncryptionKey("@a:x", []byte(raw)); ok {
			t.Errorf("accepted conflicting key: %s", raw)
		}
	}
}

func TestEncryptionKeyWireTimestamp(t *testing.T) {
	for _, kind := range []string{Stable.EncryptionKey, Unstable.EncryptionKey} {
		t.Run(kind, func(t *testing.T) {
			key := NewEncryptionKey(kind, "!r:x", "m", "DEV", MediaKey{Key: "AQIDBA", Index: 0})
			raw, err := jsonv2.Marshal(&event.Content{Parsed: &key})
			if err != nil {
				t.Fatal(err)
			}
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(raw, &fields); err != nil {
				t.Fatal(err)
			}
			ts, present := fields["sent_ts"]
			if kind == Stable.EncryptionKey && present {
				t.Fatalf("stable key contains legacy timestamp: %s", raw)
			}
			if kind == Unstable.EncryptionKey && (!present || string(ts) == "0") {
				t.Fatalf("legacy key missing timestamp: %s", raw)
			}
		})
	}
}
