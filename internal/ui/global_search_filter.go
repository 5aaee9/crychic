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

func (k messageFilterKind) prefix() string {
	if k == messageFilterSpace {
		return "space:"
	}
	return "room:"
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

// parseMessageQuery extracts room: and space: filters from full starting at
// bodyStart, leaving the remaining search terms in text. An incomplete filter
// at the end of full (unquoted with no trailing space, or with an unclosed
// quote) is returned in editing for inline completion.
func parseMessageQuery(full string, bodyStart int) parsedMessageQuery {
	var out parsedMessageQuery
	var terms []string
	i := bodyStart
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
			if valStart < len(full) && full[valStart] == '"' {
				val, end, closed := scanQuotedValue(full, valStart)
				i = end
				if !closed {
					out.editing = &editingMessageFilter{kind: kind, value: val, start: tokStart, end: end}
					break
				}
				if val != "" {
					out.filters = append(out.filters, messageFilter{kind: kind, value: val})
				}
				continue
			}
			end := valStart
			for end < len(full) && full[end] != ' ' && full[end] != '\t' {
				end++
			}
			val := full[valStart:end]
			i = end
			if end == len(full) {
				out.editing = &editingMessageFilter{kind: kind, value: val, start: tokStart, end: end}
				break
			}
			if val != "" {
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
	return out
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

func formatFilterValue(v string) string {
	if !strings.ContainsAny(v, " \t\"\\") {
		return v
	}
	var b strings.Builder
	b.Grow(len(v) + 2)
	b.WriteByte('"')
	for i := 0; i < len(v); i++ {
		if v[i] == '"' || v[i] == '\\' {
			b.WriteByte('\\')
		}
		b.WriteByte(v[i])
	}
	b.WriteByte('"')
	return b.String()
}

// formatMessageFilter formats a room: or space: filter token for r. It prefers
// the canonical alias, then a unique display name (quoted when needed), and
// falls back to the room ID when unnamed or ambiguous.
func formatMessageFilter(kind messageFilterKind, r state.Room, pool []state.Room) string {
	if r.CanonicalAlias != "" {
		return kind.prefix() + string(r.CanonicalAlias)
	}
	if r.Name != "" {
		unique := true
		for _, other := range pool {
			if other.ID != r.ID && strings.EqualFold(other.Name, r.Name) {
				unique = false
				break
			}
		}
		if unique {
			return kind.prefix() + formatFilterValue(r.Name)
		}
	}
	return kind.prefix() + string(r.ID)
}

func (a *App) formatFilterToken(kind messageFilterKind, r state.Room) string {
	var pool []state.Room
	if a.store != nil {
		a.store.WithRLock(func(st *state.Store) {
			if kind == messageFilterSpace {
				for _, rm := range st.Rooms {
					if rm != nil && rm.IsSpace {
						pool = append(pool, *rm)
					}
				}
				return
			}
			for _, rm := range st.Rooms {
				if rm != nil && !rm.IsSpace {
					pool = append(pool, *rm)
				}
			}
			for _, lr := range st.LeftRooms {
				if lr != nil && !lr.IsSpace {
					pool = append(pool, lr.Room)
				}
			}
		})
	}
	return formatMessageFilter(kind, r, pool)
}

// resolveMessageScope resolves all room: and space: filters to the union of
// their matched room IDs. Exact ID, alias, DM user, or name matches win over
// substring matches so an autocompleted name does not pull in longer names.
func resolveMessageScope(filters []messageFilter, rooms, leftRooms []state.Room, spaceRooms func(id.RoomID) []id.RoomID) messageScope {
	if len(filters) == 0 {
		return messageScope{}
	}
	var roomPool, spacePool []state.Room
	for _, r := range rooms {
		if r.IsSpace {
			spacePool = append(spacePool, r)
		} else {
			roomPool = append(roomPool, r)
		}
	}
	for _, r := range leftRooms {
		if !r.IsSpace {
			roomPool = append(roomPool, r)
		}
	}

	matched := make(map[id.RoomID]struct{})
	for _, f := range filters {
		switch f.kind {
		case messageFilterRoom:
			for _, r := range matchFilterTargets(roomPool, f.value) {
				matched[r.ID] = struct{}{}
			}
		case messageFilterSpace:
			for _, sp := range matchFilterTargets(spacePool, f.value) {
				for _, rid := range spaceRooms(sp.ID) {
					matched[rid] = struct{}{}
				}
			}
		}
	}
	ids := make([]id.RoomID, 0, len(matched))
	for rid := range matched {
		ids = append(ids, rid)
	}
	slices.Sort(ids)
	return messageScope{filtered: true, rooms: ids}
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
