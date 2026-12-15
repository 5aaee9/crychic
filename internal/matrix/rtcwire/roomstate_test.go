// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtcwire

import "testing"

func TestRoomStateJoin(t *testing.T) {
	const user = "@a_b:x"
	raw, err := EncodeJoin(user, "D_1", "!r:x", "https://x", "wss://media", FocusSelectionMultiSFU, 100, 50)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"_@a_b:x_D_1_m.call", "@a_b:x_D_1_m.call"} {
		got := ParseRoomState(user, key, 120, 149, raw)
		if len(got) != 1 || got[0].MemberID != "@a_b:x:D_1" || !got[0].MultiSFU || got[0].ActiveFocus(Member{}).Alias != "!r:x" || got[0].Preferred.ServiceURL != "https://x" || got[0].Preferred.URL != "wss://media" {
			t.Fatalf("join: %+v", got)
		}
	}
	oldestRaw, err := EncodeJoin(user, "D_1", "!r:x", "https://oldest", "", FocusSelectionOldest, 100, 50)
	if err != nil {
		t.Fatal(err)
	}
	if got := ParseRoomState(user, "_@a_b:x_D_1_m.call", 120, 149, oldestRaw); len(got) != 1 || got[0].MultiSFU || got[0].Preferred.ServiceURL != "https://oldest" || got[0].Preferred.URL != "" {
		t.Fatalf("oldest_membership join: %+v", got)
	}
	mediaOnlyRaw, err := EncodeJoin(user, "D_1", "!r:x", "", "wss://media", FocusSelectionMultiSFU, 100, 50)
	if err != nil {
		t.Fatal(err)
	}
	if got := ParseRoomState(user, "_@a_b:x_D_1_m.call", 120, 149, mediaOnlyRaw); len(got) != 1 || !got[0].MultiSFU || got[0].Preferred.ServiceURL != "" || got[0].Preferred.URL != "wss://media" {
		t.Fatalf("url-only join: %+v", got)
	}
	for _, key := range []string{"_@a_b:x_D_1_m.call", "@a_b:x_D_1_m.call"} {
		if len(ParseRoomState(user, key, 120, 150, raw)) != 0 || len(ParseRoomState(user, key, 120, 121, EncodeLeave())) != 0 {
			t.Fatal("expired or left member")
		}
	}
	for _, bad := range []string{user, "_@other:x_D_1_m.call", "_@a_b:x_D_m.call"} {
		if len(ParseRoomState(user, bad, 120, 121, raw)) != 0 {
			t.Fatal(bad)
		}
	}
}

func TestRoomStateArray(t *testing.T) {
	raw := []byte(`{"memberships":[
 {"application":"m.call","device_id":"A","expires_ts":200,"foci_active":[{"type":"livekit","livekit_service_url":"https://x"}]},
 {"application":"m.call","device_id":"B","created_ts":500,"membershipID":"custom"},
 {"application":"m.call","device_id":"C","expires":10},
 {"application":"m.call","device_id":"D","call_id":"other"},42]}`)
	got := ParseRoomState("@a:x", "@a:x", 100, 110, raw)
	if len(got) != 2 || got[0].ExpiresMS != 200 || got[1].MemberID != "custom" || got[1].ExpiresMS != 100+DefaultExpiresMS || got[1].ActiveFocus(got[0]).ServiceURL != "https://x" {
		t.Fatalf("array: %+v", got)
	}
	if len(ParseRoomState("@b:x", "@a:x", 100, 110, raw)) != 0 {
		t.Fatal("wrong sender")
	}
}

func TestIsRoomStateLeave(t *testing.T) {
	for _, tc := range []struct {
		sender, key, raw string
		want             bool
	}{
		{"@a:x", "_@a:x_DEV_m.call", "{}", true},
		{"@a:x", "@a:x_DEV_m.call", "{}", true},
		{"@a:x", "@a:x", "{}", true},
		{"@a:x", "@a:x", `{"memberships":[]}`, true},
		{"@a:x", "_@other:x_DEV_m.call", "{}", false},
		{"@a:x", "_@a:x_DEV_m.call_other", "{}", false},
		{"@a:x", "_@a:x_DEV_m.call", `{"application":"m.call"}`, false},
		{"@a:x", "@a:x", `{"memberships":[{"application":"m.call"}]}`, false},
	} {
		if got := IsRoomStateLeave(tc.sender, tc.key, []byte(tc.raw)); got != tc.want {
			t.Errorf("IsRoomStateLeave(%q, %q, %s) = %v, want %v", tc.sender, tc.key, tc.raw, got, tc.want)
		}
	}
}
