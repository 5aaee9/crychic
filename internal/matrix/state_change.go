// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"cmp"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"maps"
	"slices"

	"github.com/tidwall/gjson"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

// prevContent is the previous content of a state event, nil when the server
// did not include it.
func prevContent(unsigned jsontext.Value) []byte {
	prev := gjson.GetBytes(unsigned, "prev_content")
	if !prev.IsObject() {
		return nil
	}
	return []byte(prev.Raw)
}

func serverACLChange(content, prev []byte) *state.ServerACLChange {
	type acl struct {
		allow, deny []string
		ipLiterals  bool
	}
	parse := func(raw []byte) acl {
		var out acl
		for _, v := range gjson.GetBytes(raw, "allow").Array() {
			out.allow = append(out.allow, v.Str)
		}
		for _, v := range gjson.GetBytes(raw, "deny").Array() {
			out.deny = append(out.deny, v.Str)
		}
		// The spec defaults allow_ip_literals to true.
		ip := gjson.GetBytes(raw, "allow_ip_literals")
		out.ipLiterals = !ip.Exists() || ip.Bool()
		return out
	}
	cur := parse(content)
	c := &state.ServerACLChange{HasPrev: prev != nil, IPLiterals: cur.ipLiterals}
	if prev == nil {
		c.AllowAdded, c.DenyAdded = cur.allow, cur.deny
		return c
	}
	old := parse(prev)
	c.AllowAdded, c.AllowRemoved = diffStrings(old.allow, cur.allow)
	c.DenyAdded, c.DenyRemoved = diffStrings(old.deny, cur.deny)
	c.IPLiteralsChanged = old.ipLiterals != cur.ipLiterals
	return c
}

// diffStrings returns the entries of cur missing from old and the entries of
// old missing from cur, each in its list's order.
func diffStrings(old, cur []string) (added, removed []string) {
	for _, s := range cur {
		if !slices.Contains(old, s) {
			added = append(added, s)
		}
	}
	for _, s := range old {
		if !slices.Contains(cur, s) {
			removed = append(removed, s)
		}
	}
	return added, removed
}

func (s *Service) powerLevelChange(roomID id.RoomID, content, prev []byte) *state.PowerLevelChange {
	var cur, old event.PowerLevelsEventContent
	_ = json.Unmarshal(content, &cur)
	if prev != nil {
		_ = json.Unmarshal(prev, &old)
	}
	c := &state.PowerLevelChange{HasPrev: prev != nil}

	users := slices.Collect(maps.Keys(cur.Users))
	for uid := range old.Users {
		if _, ok := cur.Users[uid]; !ok {
			users = append(users, uid)
		}
	}
	slices.Sort(users)
	for _, uid := range users {
		o, n := old.GetUserLevel(uid), cur.GetUserLevel(uid)
		if o != n {
			c.Users = append(c.Users, state.PowerLevelUserChange{UserID: uid, Name: s.resolveMemberName(roomID, uid), Old: o, New: n})
		}
	}

	addRule := func(key string, o, n int) {
		if o != n {
			c.Rules = append(c.Rules, state.PowerLevelRuleChange{Key: key, Old: o, New: n})
		}
	}
	addRule("users_default", old.UsersDefault, cur.UsersDefault)
	addRule("events_default", old.EventsDefault, cur.EventsDefault)
	addRule("state_default", old.StateDefault(), cur.StateDefault())
	addRule("invite", old.Invite(), cur.Invite())
	addRule("kick", old.Kick(), cur.Kick())
	addRule("ban", old.Ban(), cur.Ban())
	addRule("redact", old.Redact(), cur.Redact())
	addRule("notifications.room", old.Notifications.Room(), cur.Notifications.Room())

	types := slices.Collect(maps.Keys(cur.Events))
	for t := range old.Events {
		if _, ok := cur.Events[t]; !ok {
			types = append(types, t)
		}
	}
	slices.SortFunc(types, cmp.Compare)
	for _, t := range types {
		evtType := event.NewEventType(t)
		o, n := old.GetEventLevel(evtType), cur.GetEventLevel(evtType)
		if o != n {
			c.Rules = append(c.Rules, state.PowerLevelRuleChange{Key: "events", EventType: t, Old: o, New: n})
		}
	}
	return c
}
