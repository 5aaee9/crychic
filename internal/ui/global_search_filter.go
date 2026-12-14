// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"
	"strings"

	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

type messageFilterKind uint8

const (
	messageFilterRoom messageFilterKind = iota
	messageFilterSpace
)

type searchScopeRef struct {
	kind   messageFilterKind
	roomID id.RoomID
}

type messageFilter struct {
	kind  messageFilterKind
	value string
}

type editingMessageFilter struct {
	kind  messageFilterKind
	value string
	start int
	end   int
}

type parsedMessageQuery struct {
	filters []messageFilter
	editing *editingMessageFilter
	text    string
}

func (q parsedMessageQuery) hasFilters() bool {
	return len(q.filters) > 0 || q.editing != nil
}

func (q parsedMessageQuery) same(o parsedMessageQuery) bool {
	if q.text != o.text || !slices.Equal(q.filters, o.filters) {
		return false
	}
	if (q.editing == nil) != (o.editing == nil) {
		return false
	}
	return q.editing == nil || *q.editing == *o.editing
}

type messageScope struct {
	filtered bool
	rooms    []id.RoomID
}

func (s messageScope) equal(o messageScope) bool {
	return s.filtered == o.filtered && slices.Equal(s.rooms, o.rooms)
}

func matchFilterPrefix(s string) (messageFilterKind, int, bool) {
	if len(s) >= 5 && strings.EqualFold(s[:5], "room:") {
		return messageFilterRoom, 5, true
	}
	if len(s) >= 6 && strings.EqualFold(s[:6], "space:") {
		return messageFilterSpace, 6, true
	}
	return 0, 0, false
}

// parseMessageQuery extracts room: and space: filters from full,
// leaving the remaining search terms in text. An incomplete filter
// at the end of full (unquoted with no trailing space, or with an unclosed
// quote) is returned in editing for inline completion.
func parseMessageQuery(full string) parsedMessageQuery {
	parsed, _ := scanMessageQuery(full)
	return parsed
}

// The second result locates a filter just completed with a trailing space.
func scanMessageQuery(full string) (parsedMessageQuery, int) {
	lastFilter := -1
	var out parsedMessageQuery
	var terms []string
	i := 0
	for i < len(full) {
		for i < len(full) && (full[i] == ' ' || full[i] == '\t') {
			i++
		}
		if i >= len(full) {
			break
		}
		tokStart := i
		if kind, plen, ok := matchFilterPrefix(full[tokStart:]); ok {
			valStart := tokStart + plen
			var val string
			var complete bool
			if valStart < len(full) && full[valStart] == '"' {
				val, i, complete = scanQuotedValue(full, valStart)
			} else {
				i = valStart
				for i < len(full) && full[i] != ' ' && full[i] != '\t' {
					i++
				}
				val = full[valStart:i]
				complete = i < len(full)
			}
			if !complete {
				out.editing = &editingMessageFilter{kind: kind, value: val, start: tokStart, end: i}
				break
			}
			if val != "" {
				if i == len(full)-1 && full[i] == ' ' {
					lastFilter = tokStart
				}
				out.filters = append(out.filters, messageFilter{kind: kind, value: val})
			}
			continue
		}
		// Plain search term: keep quoted phrases intact so "room:foo" stays literal text.
		if full[i] == '"' {
			_, end, _ := scanQuotedValue(full, i)
			i = end
		}
		for i < len(full) && full[i] != ' ' && full[i] != '\t' {
			i++
		}
		terms = append(terms, full[tokStart:i])
	}
	out.text = strings.Join(terms, " ")
	return out, lastFilter
}

func scanQuotedValue(s string, openQuote int) (val string, end int, closed bool) {
	var b strings.Builder
	i := openQuote + 1
	for i < len(s) {
		c := s[i]
		if c == '\\' && i+1 < len(s) && (s[i+1] == '"' || s[i+1] == '\\') {
			b.WriteByte(s[i+1])
			i += 2
			continue
		}
		if c == '"' {
			return b.String(), i + 1, true
		}
		b.WriteByte(c)
		i++
	}
	return b.String(), i, false
}

func (a *App) completedMessageScope(q string) (searchScopeRef, int, bool) {
	if !strings.Contains(q, ":") {
		return searchScopeRef{}, 0, false
	}
	parsed, start := scanMessageQuery(q)
	if start < 0 {
		return searchScopeRef{}, 0, false
	}
	filter := parsed.filters[len(parsed.filters)-1]
	matches := filter.targets(a.messageFilterPools())
	if len(matches) != 1 {
		return searchScopeRef{}, 0, false
	}
	return searchScopeRef{kind: filter.kind, roomID: matches[0].ID}, start, true
}

func (a *App) messageFilterPools() (rooms, spaces []state.Room) {
	a.store.WithRLock(func(st *state.Store) {
		for _, r := range st.Rooms {
			if r == nil {
				continue
			}
			if r.IsSpace {
				spaces = append(spaces, *r)
			} else {
				rooms = append(rooms, *r)
			}
		}
		for _, r := range st.LeftRooms {
			if r != nil && !r.IsSpace {
				rooms = append(rooms, r.Room)
			}
		}
	})
	return rooms, spaces
}

func (f messageFilter) targets(rooms, spaces []state.Room) []state.Room {
	if f.kind == messageFilterSpace {
		return matchFilterTargets(spaces, f.value)
	}
	return matchFilterTargets(rooms, f.value)
}

// Selected scopes use exact IDs even if several rooms share a name or alias.
func (a *App) resolveMessageScope(refs []searchScopeRef, filters []messageFilter) messageScope {
	if len(refs) == 0 && len(filters) == 0 {
		return messageScope{}
	}
	var ids []id.RoomID
	add := func(kind messageFilterKind, rid id.RoomID) {
		if kind == messageFilterSpace {
			ids = append(ids, a.store.SpaceRoomIDs(rid)...)
		} else {
			ids = append(ids, rid)
		}
	}
	for _, ref := range refs {
		add(ref.kind, ref.roomID)
	}
	if len(filters) > 0 {
		rooms, spaces := a.messageFilterPools()
		for _, f := range filters {
			for _, r := range f.targets(rooms, spaces) {
				add(f.kind, r.ID)
			}
		}
	}
	slices.Sort(ids)
	return messageScope{filtered: true, rooms: slices.Compact(ids)}
}

func matchFilterTargets(pool []state.Room, value string) []state.Room {
	q := strings.ToLower(strings.TrimSpace(value))
	if q == "" {
		return nil
	}
	var exact, partial []state.Room
	for _, r := range pool {
		idLow := strings.ToLower(string(r.ID))
		aliasLow := strings.ToLower(string(r.CanonicalAlias))
		dmLow := strings.ToLower(string(r.DMUserID))
		nameLow := strings.ToLower(r.Name)
		if idLow == q ||
			(aliasLow != "" && (aliasLow == q || strings.TrimPrefix(aliasLow, "#") == q)) ||
			(dmLow != "" && (dmLow == q || strings.TrimPrefix(dmLow, "@") == q)) ||
			(nameLow != "" && nameLow == q) {
			exact = append(exact, r)
			continue
		}
		if len(exact) == 0 &&
			(strings.Contains(nameLow, q) ||
				strings.Contains(aliasLow, q) ||
				strings.Contains(dmLow, q) ||
				strings.Contains(idLow, q)) {
			partial = append(partial, r)
		}
	}
	if len(exact) > 0 {
		return exact
	}
	return partial
}
