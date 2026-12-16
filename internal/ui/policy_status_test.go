// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"

	"crychic/internal/locales"
	"crychic/internal/state"
)

func TestPolicyStatusText(t *testing.T) {
	en := locales.In("en")
	zh := locales.In("zh-Hans")
	status := func(kind state.StatusKind, value string, rule *state.PolicyRule) *state.Message {
		return &state.Message{Sender: "@alice:example.org", SenderName: "Alice", IsStatus: true, StatusKind: kind, StatusValue: value, PolicyRule: rule}
	}
	for _, tc := range []struct {
		m      *state.Message
		en, zh string
	}{
		{status(state.StatusPolicyServerSet, "policy.example.org", nil), "Alice set the policy server to policy.example.org", "Alice 将策略服务器设为 policy.example.org"},
		{status(state.StatusPolicyServerRemoved, "", nil), "Alice turned off the policy server", "Alice 关闭了策略服务器"},
		{
			status(state.StatusPolicyRuleSet, "", &state.PolicyRule{Kind: state.PolicyRuleUser, Entity: "@spam:*", Ban: true, Reason: "spam"}),
			"Alice added a rule to ban users matching @spam:* (spam)", "Alice 添加了封禁规则，封禁匹配 @spam:* 的用户（spam）",
		},
		{
			status(state.StatusPolicyRuleSet, "", &state.PolicyRule{Kind: state.PolicyRuleServer, Entity: "evil.example", Ban: true}),
			"Alice added a rule to ban servers matching evil.example", "Alice 添加了封禁规则，封禁匹配 evil.example 的服务器",
		},
		{
			status(state.StatusPolicyRuleSet, "", &state.PolicyRule{Kind: state.PolicyRuleRoom, Entity: "#x:example.org"}),
			"Alice updated the rule for rooms matching #x:example.org", "Alice 更新了匹配 #x:example.org 的房间规则",
		},
		{
			status(state.StatusPolicyRuleRemoved, "", &state.PolicyRule{Kind: state.PolicyRuleUser, Entity: "@spam:*"}),
			"Alice removed the rule for users matching @spam:*", "Alice 移除了匹配 @spam:* 的用户规则",
		},
	} {
		if got := formatStatusPlainText(en, tc.m); got != tc.en {
			t.Errorf("en = %q, want %q", got, tc.en)
		}
		if got := formatStatusPlainText(zh, tc.m); got != tc.zh {
			t.Errorf("zh = %q, want %q", got, tc.zh)
		}
	}
}
