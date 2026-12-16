// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package state

// PolicyRuleKind is what a moderation policy list rule matches.
type PolicyRuleKind uint8

const (
	PolicyRuleUser PolicyRuleKind = iota
	PolicyRuleRoom
	PolicyRuleServer
)

// PolicyRule is one rule of a moderation policy list, as set or removed by
// one state event.
type PolicyRule struct {
	Kind PolicyRuleKind
	// Entity is the user ID, room ID or alias, or server name the rule
	// matches; it may hold * and ? wildcards.
	Entity string
	// Ban is a rule recommending a ban, as opposed to a recommendation
	// Crychic does not know.
	Ban    bool
	Reason string
}

// Equal reports whether p and o describe the same rule.
func (p *PolicyRule) Equal(o *PolicyRule) bool {
	if p == nil || o == nil {
		return p == o
	}
	return *p == *o
}
