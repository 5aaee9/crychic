// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"crychic/internal/matrix/rtcwire"

	"encoding/json/v2"
	"testing"
	"time"

	"crychic/internal/hicli/jsoncmd"
	"maunium.net/go/mautrix/id"
)

func TestVerifiedCallKeys(t *testing.T) {
	members := []rtcMember{
		{Event: StickyEvent{Sender: "@a:x", MegolmSessionID: "s1"}, Content: rtcwire.Membership{Member: rtcwire.IdentityClaim{ID: "ma"}}},
	}
	keyOf := func(m rtcMember) id.SenderKey {
		if m.Event.MegolmSessionID == "s1" {
			return "curveA"
		}
		return ""
	}
	received := []receivedCallKey{
		{sender: "@a:x", senderKey: "curveA", memberID: "ma", index: 1, key: []byte{1}},
		{sender: "@a:x", senderKey: "curveB", memberID: "ma", index: 2, key: []byte{2}},
		{sender: "@b:x", senderKey: "curveA", memberID: "ma", index: 3, key: []byte{3}},
		{sender: "@a:x", senderKey: "curveA", memberID: "unknown", index: 4, key: []byte{4}},
	}
	got := verifiedCallKeys(received, members, keyOf)
	if len(got) != 1 || got[0].Index != 1 || got[0].UserID != "@a:x" {
		t.Fatalf("got %+v", got)
	}
}

func TestCallKeyStoreReplacesAndExpires(t *testing.T) {
	var st callKeyStore
	t0 := time.Now()
	st.add(receivedCallKey{roomID: "!r", sender: "@a:x", memberID: "m", index: 0, key: []byte{1}, at: t0})
	st.add(receivedCallKey{roomID: "!r", sender: "@a:x", memberID: "m", index: 0, key: []byte{2}, at: t0})
	if ks := st.forRoom("!r"); len(ks) != 1 || ks[0].key[0] != 2 {
		t.Fatalf("replace: %+v", ks)
	}
	st.add(receivedCallKey{roomID: "!o", sender: "@a:x", memberID: "m", index: 0, at: t0.Add(2 * callKeyMaxAge)})
	if ks := st.forRoom("!r"); len(ks) != 0 {
		t.Fatalf("expired key kept: %+v", ks)
	}
}

func TestCallKeyRequiresOlm(t *testing.T) {
	s := &Service{}
	raw, _ := json.Marshal(rtcwire.EncryptionKey{RoomID: "!r", MemberID: "m", MediaKey: rtcwire.MediaKey{Key: "AQID", Index: 0}})
	s.handleCallKey(t.Context(), &jsoncmd.SyncToDevice{Sender: "@a:x", Content: raw})
	if len(s.callKeys.forRoom("!r")) != 0 {
		t.Fatal("cleartext key accepted")
	}
}

func TestVerifiedCallKeysRoomStateFallback(t *testing.T) {
	members := []rtcMember{
		{
			Event:   StickyEvent{Sender: "@alice:x", Type: rtcwire.RoomStateEvent},
			Content: rtcwire.Membership{Member: rtcwire.IdentityClaim{ID: "@alice:x:DEV1", DeviceID: "DEV1"}},
		},
	}
	keyOf := func(m rtcMember) id.SenderKey {
		if m.Content.Member.DeviceID == "DEV1" {
			return "curveAlice"
		}
		return ""
	}
	received := []receivedCallKey{
		// Pre-sticky Element Call sends a per-session UUID in member.id.
		{sender: "@alice:x", senderKey: "curveAlice", memberID: "41065006-uuid", index: 0, key: []byte{7}},
		// Wrong device key and empty key must never match.
		{sender: "@alice:x", senderKey: "curveOther", memberID: "41065006-uuid", index: 1, key: []byte{8}},
		{sender: "@alice:x", senderKey: "", memberID: "@alice:x:DEV1", index: 2, key: []byte{9}},
	}
	got := verifiedCallKeys(received, members, keyOf)
	if len(got) != 1 || got[0].MemberID != "@alice:x:DEV1" || got[0].DeviceID != "DEV1" || got[0].Key[0] != 7 {
		t.Fatalf("room-state fallback: %+v", got)
	}
}

func TestCallKeyStoreClearResetsFetchCooldown(t *testing.T) {
	var st callKeyStore
	st.keyFetched = map[id.UserID]time.Time{"@alice:x": time.Now()}
	st.clear()
	if len(st.keyFetched) != 0 {
		t.Fatalf("keyFetched not cleared: %+v", st.keyFetched)
	}
}
