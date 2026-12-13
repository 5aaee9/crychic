// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"

	"crychic/internal/locales"
	"crychic/internal/state"
)

func TestStateChangeStatusText(t *testing.T) {
	en := locales.In("en")
	zh := locales.In("zh-Hans")
	base := state.Message{Sender: "@alice:example.org", SenderName: "Alice", IsStatus: true}

	acl := base
	acl.StatusKind = state.StatusServerACLUpdated
	acl.ServerACLChange = &state.ServerACLChange{HasPrev: true, DenyAdded: []string{"a.org", "b.org"}, DenyRemoved: []string{"c.org"}}
	if got := formatStatusPlainText(en, &acl); got != "Alice blocked 2 servers and unblocked 1 server" {
		t.Fatalf("en acl = %q", got)
	}
	if got := formatStatusPlainText(zh, &acl); got != "Alice 封禁了 2 个服务器，解封了 1 个服务器" {
		t.Fatalf("zh acl = %q", got)
	}
	acl.ServerACLChange = &state.ServerACLChange{HasPrev: true, DenyAdded: []string{"a.org"}, IPLiteralsChanged: true}
	if got := formatStatusPlainText(en, &acl); got != "Alice updated server access rules" {
		t.Fatalf("en mixed acl = %q", got)
	}

	pl := base
	pl.StatusKind = state.StatusPowerLevelsUpdated
	pl.StatusTarget = "@bob:example.org"
	pl.StatusTargetName = "Bob"
	pl.PowerLevelChange = &state.PowerLevelChange{HasPrev: true, Users: []state.PowerLevelUserChange{{UserID: "@bob:example.org", Old: 0, New: 50}}}
	if got := formatStatusPlainText(en, &pl); got != "Alice changed the role of Bob from Member (0) to Moderator (50)" {
		t.Fatalf("en pl = %q", got)
	}
	pl.PowerLevelChange = &state.PowerLevelChange{HasPrev: true, Rules: []state.PowerLevelRuleChange{{Key: "ban"}, {Key: "kick"}}}
	if got := formatStatusPlainText(zh, &pl); got != "Alice 更改了 2 项房间权限" {
		t.Fatalf("zh pl = %q", got)
	}
}
