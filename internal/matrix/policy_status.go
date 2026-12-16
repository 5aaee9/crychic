// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"encoding/json"
	"strings"

	"maunium.net/go/mautrix/event"

	"crychic/internal/state"
)

// policyServerStatus describes an m.room.policy change: the server it names,
// or that it turned the room's policy server off.
func policyServerStatus(raw []byte) (state.StatusKind, string) {
	if policy, ok := parseRoomPolicy(raw); ok {
		return state.StatusPolicyServerSet, policy.Server
	}
	return state.StatusPolicyServerRemoved, ""
}

func policyRuleKind(evtType string) (state.PolicyRuleKind, bool) {
	switch evtType {
	case event.StatePolicyUser.Type:
		return state.PolicyRuleUser, true
	case event.StatePolicyRoom.Type:
		return state.PolicyRuleRoom, true
	case event.StatePolicyServer.Type:
		return state.PolicyRuleServer, true
	}
	return 0, false
}

// policyRuleStatus describes a moderation policy list rule event. Content
// without an entity or recommendation removes the rule that prev held. It
// reports false when the rule names no entity Crychic can show, such as one
// that only carries the entity's hash.
func policyRuleStatus(evtType string, raw, prev []byte) (state.StatusKind, *state.PolicyRule, bool) {
	kind, ok := policyRuleKind(evtType)
	if !ok {
		return 0, nil, false
	}
	parse := func(b []byte) event.ModPolicyContent {
		var c event.ModPolicyContent
		if len(b) > 0 {
			_ = json.Unmarshal(b, &c)
		}
		c.Entity = strings.TrimSpace(c.Entity)
		return c
	}
	cur := parse(raw)
	if cur.Entity != "" && cur.Recommendation != "" {
		return state.StatusPolicyRuleSet, &state.PolicyRule{
			Kind:   kind,
			Entity: cur.Entity,
			Ban:    cur.Recommendation.IsBanOrTakedown(),
			Reason: strings.TrimSpace(cur.Reason),
		}, true
	}
	old := parse(prev)
	if old.Entity == "" {
		return 0, nil, false
	}
	return state.StatusPolicyRuleRemoved, &state.PolicyRule{Kind: kind, Entity: old.Entity}, true
}
