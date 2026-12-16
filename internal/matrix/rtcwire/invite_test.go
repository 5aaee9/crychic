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
	for _, tc := range []struct {
		mentions *event.Mentions
		kind     string
		lifetime int64
	}{
		{&event.Mentions{UserIDs: []id.UserID{"@a:x"}}, "ring", 90000},
		{&event.Mentions{Room: true}, "notification", 90000},
		{nil, "notification", 0},
	} {
		raw, err := json.Marshal(NewInvite("slot", tc.mentions, time.UnixMilli(123)))
		if err != nil {
			t.Fatal(err)
		}
		c, ok := ParseInvite(raw)
		if !ok || c.NotificationType != tc.kind || c.Lifetime != tc.lifetime || c.SenderTS != 123 || c.Withdrawn() != (tc.mentions == nil) || !bytes.Contains(raw, []byte(`"msc4354_sticky_key":"slot"`)) {
			t.Errorf("unexpected notification: %s", raw)
		}
	}
	if c, ok := ParseInvite([]byte(`{"sticky_key":"slot"}`)); !ok || !c.Withdrawn() {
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
