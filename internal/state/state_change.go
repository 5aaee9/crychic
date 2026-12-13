// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package state

import (
	"slices"

	"maunium.net/go/mautrix/id"
)

// ServerACLChange is what one m.room.server_acl event changed. Without the
// previous content (HasPrev false) every entry counts as added.
type ServerACLChange struct {
	HasPrev      bool
	DenyAdded    []string
	DenyRemoved  []string
	AllowAdded   []string
	AllowRemoved []string
	// IPLiterals is the new allow_ip_literals value.
	IPLiterals        bool
	IPLiteralsChanged bool
}

// OnlyDenyChanged reports whether the event only blocked or unblocked servers.
func (c *ServerACLChange) OnlyDenyChanged() bool {
	return c.HasPrev && len(c.AllowAdded) == 0 && len(c.AllowRemoved) == 0 && !c.IPLiteralsChanged &&
		len(c.DenyAdded)+len(c.DenyRemoved) > 0
}

func (c *ServerACLChange) Equal(o *ServerACLChange) bool {
	if c == nil || o == nil {
		return c == o
	}
	return c.HasPrev == o.HasPrev && c.IPLiterals == o.IPLiterals && c.IPLiteralsChanged == o.IPLiteralsChanged &&
		slices.Equal(c.DenyAdded, o.DenyAdded) && slices.Equal(c.DenyRemoved, o.DenyRemoved) &&
		slices.Equal(c.AllowAdded, o.AllowAdded) && slices.Equal(c.AllowRemoved, o.AllowRemoved)
}

// PowerLevelUserChange is one member whose power level changed.
type PowerLevelUserChange struct {
	UserID id.UserID
	Name   string
	Old    int
	New    int
}

// PowerLevelRuleChange is one required level that changed. Key names a
// top-level field (e.g. "ban") or, with EventType set, an entry in "events".
type PowerLevelRuleChange struct {
	Key       string
	EventType string
	Old       int
	New       int
}

// PowerLevelChange is what one m.room.power_levels event changed. Without the
// previous content (HasPrev false) it lists the changes from spec defaults.
type PowerLevelChange struct {
	HasPrev bool
	Users   []PowerLevelUserChange
	Rules   []PowerLevelRuleChange
}

func (c *PowerLevelChange) Equal(o *PowerLevelChange) bool {
	if c == nil || o == nil {
		return c == o
	}
	return c.HasPrev == o.HasPrev && slices.Equal(c.Users, o.Users) && slices.Equal(c.Rules, o.Rules)
}
