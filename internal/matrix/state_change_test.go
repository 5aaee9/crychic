// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"slices"
	"testing"

	"crychic/internal/hicli/database"
	"crychic/internal/matrix/roomstate"

	"go.mau.fi/util/ptr"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

func stateChangeEvent(typ, content, unsigned string) *database.Event {
	return &database.Event{
		ID: "$e", RoomID: "!r:example.org", Sender: "@alice:example.org",
		Type: typ, StateKey: ptr.Ptr(""),
		Content: []byte(content), Unsigned: []byte(unsigned),
	}
}

func TestServerACLChange(t *testing.T) {
	t.Parallel()
	s := &Service{roomState: testRoomState(nil)}
	m := s.convertEvent(stateChangeEvent(event.StateServerACL.Type,
		`{"allow":["*"],"deny":["evil.org","*.spam.net"],"allow_ip_literals":false}`,
		`{"prev_content":{"allow":["*"],"deny":["evil.org","old.org"]}}`))
	c := m.ServerACLChange
	if c == nil || !c.HasPrev {
		t.Fatalf("missing change: %+v", m)
	}
	if !slices.Equal(c.DenyAdded, []string{"*.spam.net"}) || !slices.Equal(c.DenyRemoved, []string{"old.org"}) {
		t.Fatalf("deny diff = +%v -%v", c.DenyAdded, c.DenyRemoved)
	}
	if len(c.AllowAdded)+len(c.AllowRemoved) != 0 || !c.IPLiteralsChanged || c.IPLiterals {
		t.Fatalf("allow/ip diff = %+v", c)
	}

	initial := s.convertEvent(stateChangeEvent(event.StateServerACL.Type, `{"allow":["*"],"deny":["evil.org"]}`, `{}`))
	if c := initial.ServerACLChange; c.HasPrev || !c.IPLiterals || !slices.Equal(c.DenyAdded, []string{"evil.org"}) {
		t.Fatalf("initial change = %+v", c)
	}
}

func TestPowerLevelChange(t *testing.T) {
	t.Parallel()
	rid := id.RoomID("!r:example.org")
	s := &Service{roomState: testRoomState(map[id.RoomID]map[id.UserID]roomstate.Member{
		rid: {"@bob:example.org": {DisplayName: "Bob", Membership: "join"}},
	})}
	prev := `{"prev_content":{"users":{"@alice:example.org":100,"@bob:example.org":0}}}`

	single := s.convertEvent(stateChangeEvent(event.StatePowerLevels.Type,
		`{"users":{"@alice:example.org":100,"@bob:example.org":50}}`, prev))
	want := []state.PowerLevelUserChange{{UserID: "@bob:example.org", Name: "Bob", Old: 0, New: 50}}
	if c := single.PowerLevelChange; !slices.Equal(c.Users, want) || len(c.Rules) != 0 {
		t.Fatalf("single change = %+v", c)
	}
	if single.StatusTarget != "@bob:example.org" || single.StatusTargetName != "Bob" {
		t.Fatalf("target = %q %q", single.StatusTarget, single.StatusTargetName)
	}

	rules := s.convertEvent(stateChangeEvent(event.StatePowerLevels.Type,
		`{"users":{"@alice:example.org":100},"ban":100,"events":{"m.room.name":100}}`, prev))
	wantRules := []state.PowerLevelRuleChange{
		{Key: "ban", Old: 50, New: 100},
		{Key: "events", EventType: "m.room.name", Old: 50, New: 100},
	}
	if c := rules.PowerLevelChange; !slices.Equal(c.Rules, wantRules) || len(c.Users) != 0 || rules.StatusTarget != "" {
		t.Fatalf("rule change = %+v target %q", c, rules.StatusTarget)
	}
}
