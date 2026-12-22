// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"encoding/json"
	"testing"

	"crychic/internal/hicli/database"
	"crychic/internal/msc"
	"crychic/internal/state"
)

func TestPolicyServerStatus(t *testing.T) {
	t.Parallel()
	kind, value := policyServerStatus([]byte(`{"via":"policy.example.org","public_keys":{"ed25519":"` + testPolicyKey + `"}}`))
	if kind != state.StatusPolicyServerSet || value != "policy.example.org" {
		t.Errorf("set = %v, %q", kind, value)
	}
	if kind, value := policyServerStatus([]byte(`{}`)); kind != state.StatusPolicyServerRemoved || value != "" {
		t.Errorf("off = %v, %q", kind, value)
	}
}

func TestPolicyRuleStatus(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name      string
		typ       string
		raw, prev string
		kind      state.StatusKind
		rule      *state.PolicyRule
		ok        bool
	}{
		{
			name: "ban user", typ: "m.policy.rule.user",
			raw:  `{"entity":" @spam:*.example.org ","recommendation":"m.ban","reason":" spam "}`,
			kind: state.StatusPolicyRuleSet, ok: true,
			rule: &state.PolicyRule{Kind: state.PolicyRuleUser, Entity: "@spam:*.example.org", Ban: true, Reason: "spam"},
		},
		{
			name: "other recommendation", typ: "m.policy.rule.server",
			raw:  `{"entity":"evil.example","recommendation":"org.example.watch"}`,
			kind: state.StatusPolicyRuleSet, ok: true,
			rule: &state.PolicyRule{Kind: state.PolicyRuleServer, Entity: "evil.example"},
		},
		{
			name: "removed", typ: "m.policy.rule.room",
			raw: `{}`, prev: `{"entity":"#bad:example.org","recommendation":"m.ban"}`,
			kind: state.StatusPolicyRuleRemoved, ok: true,
			rule: &state.PolicyRule{Kind: state.PolicyRuleRoom, Entity: "#bad:example.org"},
		},
		{name: "hash only", typ: "m.policy.rule.user", raw: `{"recommendation":"m.ban","org.matrix.msc4205.hashes":{"sha256":"abc"}}`},
		{name: "removed without prev", typ: "m.policy.rule.user", raw: `{}`},
		{name: "not a rule", typ: "m.room.topic", raw: `{"entity":"x","recommendation":"m.ban"}`},
	} {
		kind, rule, ok := policyRuleStatus(tc.typ, []byte(tc.raw), []byte(tc.prev))
		if kind != tc.kind || ok != tc.ok || !rule.Equal(tc.rule) {
			t.Errorf("%s: policyRuleStatus = %v, %+v, %v; want %v, %+v, %v", tc.name, kind, rule, ok, tc.kind, tc.rule, tc.ok)
		}
	}
}

func TestRoomPolicyStatusFromBothForms(t *testing.T) {
	t.Parallel()
	for _, typ := range msc.RoomPolicy.Reads() {
		key := ""
		ev := &database.Event{Type: typ, StateKey: &key, Content: json.RawMessage(`{"via":"policy.example.org"}`), Sender: "@a:x"}
		if m := (&Service{roomState: testRoomState(nil)}).convertStateEvent(ev); m == nil || m.StatusKind != state.StatusPolicyServerSet || m.StatusValue != "policy.example.org" {
			t.Errorf("%s: status = %+v", typ, m)
		}
	}
}

func TestPolicyRuleStatusEvent(t *testing.T) {
	t.Parallel()
	key := "rule:@spam:example.org"
	ev := &database.Event{
		Type:     "m.policy.rule.user",
		StateKey: &key,
		Content:  json.RawMessage(`{}`),
		Unsigned: json.RawMessage(`{"prev_content":{"entity":"@spam:example.org","recommendation":"m.ban"}}`),
		Sender:   "@a:x",
	}
	m := (&Service{roomState: testRoomState(nil)}).convertStateEvent(ev)
	if m == nil || m.StatusKind != state.StatusPolicyRuleRemoved || m.PolicyRule == nil || m.PolicyRule.Entity != "@spam:example.org" {
		t.Fatalf("status = %+v", m)
	}
	ev.Unsigned = nil
	if m := (&Service{roomState: testRoomState(nil)}).convertStateEvent(ev); m == nil || m.StatusKind != state.StatusGenericUpdated || m.PolicyRule != nil {
		t.Fatalf("no prev: status = %+v", m)
	}
}
