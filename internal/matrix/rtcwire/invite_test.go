// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtcwire

import (
	"bytes"
	"encoding/json/v2"
	"testing"
	"time"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

func TestInvite(t *testing.T) {
	for _, mentions := range []*event.Mentions{{UserIDs: []id.UserID{"@a:x"}}, {Room: true}} {
		raw, err := json.Marshal(NewInvite("slot", mentions, time.UnixMilli(123)))
		if err != nil {
			t.Fatal(err)
		}
		c, ok := ParseInvite(raw)
		if !ok || c.SlotID != "slot" || c.Lifetime != 90000 || c.SenderTS != 123 || c.Withdrawn() || bytes.Contains(raw, []byte("msc4354_sticky_key")) || bytes.Contains(raw, []byte("notification_type")) {
			t.Errorf("unexpected invite: %s", raw)
		}
	}
	raw, _ := json.Marshal(NewInvite("slot", nil, time.UnixMilli(123)))
	if string(raw) != `{"sticky_key":"slot"}` {
		t.Errorf("withdrawal = %s, want key only", raw)
	}
	if c, ok := ParseInvite(raw); !ok || !c.Withdrawn() {
		t.Error("key-only withdrawal rejected")
	}
}

func TestInviteTarget(t *testing.T) {
	const prefix = `{"sender_ts":1,"lifetime":90000,"m.mentions":{"room":true},`
	c, ok := ParseInvite([]byte(prefix + `"m.relates_to":{"rel_type":"m.reference","event_id":"$member"}}`))
	if !ok || c.Withdrawn() || c.SlotID != "" || c.RelatesTo == nil || c.RelatesTo.EventID != "$member" {
		t.Fatalf("legacy target: %+v", c)
	}
	for _, target := range []string{`"sticky_key":"slot"`, `"slot_id":"slot","msc4354_sticky_key":"other"`, `"m.relates_to":{"rel_type":"m.replace","event_id":"$member"}`} {
		if _, ok := ParseInvite([]byte(prefix + target + "}")); ok {
			t.Errorf("accepted %s", target)
		}
	}
	if _, ok := ParseInvite([]byte(`{"slot_id":"slot","sender_ts":1,"lifetime":90000,"m.mentions":{},"sticky_key":"slot"}`)); ok {
		t.Error("accepted an invite that mentions nobody")
	}
}

func TestDeclineReference(t *testing.T) {
	const ref = `{"m.relates_to":{"rel_type":"m.reference","event_id":"$invite"}`
	for suffix, want := range map[string]bool{`}`: true, `,"msc4354_sticky_key":"$invite"}`: true, `,"sticky_key":"$other"}`: false, `,"sticky_key":"$invite","msc4354_sticky_key":"$other"}`: false} {
		c, ok := ParseDecline([]byte(ref + suffix))
		if ok != want || ok && c.RelatesTo.EventID != "$invite" {
			t.Errorf("decline %s: %+v, %v", suffix, c, ok)
		}
	}
}
