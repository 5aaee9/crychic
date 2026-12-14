// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/id"

	"crychic/internal/matrix"
	"crychic/internal/state"
)

const (
	paletteRecentLimit  = 8
	paletteRoomsLimit   = 6
	paletteSpacesLimit  = 3
	palettePeopleLimit  = 5
	paletteActionsLimit = 5
	// paletteJoinedLimit caps the joined rooms listed above the public
	// rooms, so the directory stays in view.
	paletteJoinedLimit = 8
)

// paletteMode is what the search palette searches, picked by the query's
// first character.
type paletteMode int

const (
	paletteAll paletteMode = iota
	paletteRooms
	palettePeople
	paletteCommands
	paletteMessages
)

var paletteModes = []paletteMode{paletteAll, paletteRooms, palettePeople, paletteCommands, paletteMessages}

func (m paletteMode) prefix() string {
	switch m {
	case paletteRooms:
		return "#"
	case palettePeople:
		return "@"
	case paletteCommands:
		return ">"
	case paletteMessages:
		return "?"
	}
	return ""
}

// parsePaletteQuerySpan splits query into the mode its prefix picks, the byte
// offset where the mode body starts in query, and the trimmed body text.
func parsePaletteQuerySpan(query string) (paletteMode, int, string) {
	i := 0
	for i < len(query) && (query[i] == ' ' || query[i] == '\t') {
		i++
	}
	for _, m := range paletteModes[1:] {
		if strings.HasPrefix(query[i:], m.prefix()) {
			start := i + len(m.prefix())
			return m, start, strings.TrimSpace(query[start:])
		}
	}
	return paletteAll, i, strings.TrimSpace(query[i:])
}

// parsePaletteQuery splits query into the mode its prefix picks and the text
// searched in it.
func parsePaletteQuery(query string) (paletteMode, string) {
	mode, _, text := parsePaletteQuerySpan(query)
	return mode, text
}

// paletteQuery is the query searching text in mode.
func paletteQuery(mode paletteMode, text string) string {
	if mode == paletteAll {
		return text
	}
	return mode.prefix() + " " + text
}

// paletteTarget is a room or a user a query names in full: by address, by
// ID, or by a link, which may point at an event too.
type paletteTarget struct {
	room  string
	user  id.UserID
	event id.EventID
	via   []string
}

func parsePaletteTarget(query string) (paletteTarget, bool) {
	q := strings.TrimSpace(query)
	if link, ok := matrix.ParseMatrixLink(q); ok {
		return paletteTarget{room: link.Room, user: link.User, event: link.Event, via: link.Via}, true
	}
	if r := roomAddress(q); r != "" {
		return paletteTarget{room: r}, true
	}
	uid := id.UserID(q)
	if _, _, err := uid.ParseAndValidateRelaxed(); err == nil && strings.HasPrefix(q, "@") {
		return paletteTarget{user: uid}, true
	}
	return paletteTarget{}, false
}

func (t paletteTarget) key() string {
	if t.user != "" {
		return "user:" + string(t.user)
	}
	return "target:" + t.room
}

// roomAddress returns query as a room address (#alias:server) or room ID
// (!id), or "" when it is neither.
func roomAddress(query string) string {
	q := strings.TrimSpace(query)
	switch {
	case strings.HasPrefix(q, "#") && strings.Contains(q, ":") && !strings.ContainsAny(q, " 	"):
		return q
	case strings.HasPrefix(q, "!") && len(q) > 1 && !strings.ContainsAny(q, " 	"):
		return q
	}
	return ""
}

// joinedRoomFor is the joined room address names, by ID or canonical alias.
func joinedRoomFor(rooms []state.Room, address string) (state.Room, bool) {
	i := slices.IndexFunc(rooms, func(r state.Room) bool {
		return string(r.ID) == address || (r.CanonicalAlias != "" && strings.EqualFold(string(r.CanonicalAlias), address))
	})
	if i < 0 {
		return state.Room{}, false
	}
	return rooms[i], true
}

// paletteSection is the heading a palette row is listed under.
type paletteSection int

const (
	paletteSectionTarget paletteSection = iota
	paletteSectionRecent
	paletteSectionRooms
	paletteSectionSpaces
	paletteSectionJoined
	paletteSectionPublic
	paletteSectionPeople
	paletteSectionMentions
	paletteSectionMessages
	paletteSectionCommands
	paletteSectionSettings
	paletteSectionFind
)

type paletteRowKind int

const (
	paletteRoomRow paletteRowKind = iota
	palettePublicRow
	// paletteTargetRow is a room named in full that the user has not joined.
	paletteTargetRow
	// paletteFilterRow completes an in-progress room: or space: message filter.
	paletteFilterRow
	paletteUserRow
	paletteHitRow
	paletteActionRow
	// paletteMoreRow loads the next page of its section.
	paletteMoreRow
	// paletteStatusRow closes a section whose results load, failed or are
	// empty.
	paletteStatusRow
)

// paletteAction is a command, a setting, or a search to narrow to.
type paletteAction struct {
	id          string
	label       string
	description string
	keywords    []string
	shortcut    string
	icon        func() *core.SVG
	// checked is the state of an action that switches something, nil for
	// any other.
	checked *bool
	// keepOpen leaves the palette open, as for an action that changes its
	// query.
	keepOpen bool
	run      func()
}

// paletteStatus is how the results of a section that loads stand.
type paletteStatus struct {
	loading bool
	err     string
}

type paletteRow struct {
	kind    paletteRowKind
	section paletteSection
	room    state.Room
	left    bool
	public  matrix.DirectoryRoom
	target  paletteTarget
	// preview is the summary of the target room, nil until it loads.
	preview *state.SpaceChildRoom
	user    matrix.DirectoryUser
	hit     state.SearchHit
	action  paletteAction
	status  paletteStatus
}

func (r paletteRow) id() string {
	switch r.kind {
	case paletteRoomRow:
		return "room:" + string(r.room.ID)
	case palettePublicRow:
		return "public:" + string(r.public.RoomID)
	case paletteTargetRow:
		return r.target.key()
	case paletteFilterRow:
		return "filter:" + string(r.room.ID)
	case paletteUserRow:
		return "user:" + string(r.user.UserID)
	case paletteHitRow:
		return "hit:" + string(r.hit.EventID)
	case paletteActionRow:
		return "action:" + r.action.id
	case paletteMoreRow:
		return "more:" + sectionKey(r.section)
	}
	return "status:" + sectionKey(r.section)
}

func sectionKey(s paletteSection) string {
	switch s {
	case paletteSectionPublic:
		return "public"
	case paletteSectionPeople:
		return "people"
	case paletteSectionMentions, paletteSectionMessages:
		return "messages"
	}
	return "results"
}

// paletteInput is what the palette knows for one query.
type paletteInput struct {
	mode   paletteMode
	text   string
	target *paletteTarget
	// preview and targetUser describe target once they load.
	preview    *state.SpaceChildRoom
	targetUser *matrix.DirectoryUser
	rooms      []state.Room
	leftRooms  []state.Room
	msg        parsedMessageQuery
	local      []matrix.DirectoryUser
	found      []matrix.DirectoryUser
	people     paletteStatus
	public     []matrix.DirectoryRoom
	publicNext bool
	directory  paletteStatus
	hits       []state.SearchHit
	hitsNext   bool
	messages   paletteStatus
	// commands and settings are the actions the text matches, best first.
	commands, settings []paletteAction
	// find narrows the search to another mode.
	find []paletteAction
}

// paletteRows lists what the palette shows for in, under their sections in
// the order they come.
func paletteRows(in paletteInput) []paletteRow {
	var rows []paletteRow
	listedRooms := make(map[id.RoomID]bool)
	listedUsers := make(map[id.UserID]bool)
	addRoom := func(section paletteSection, r state.Room, t paletteTarget) {
		if listedRooms[r.ID] {
			return
		}
		listedRooms[r.ID] = true
		rows = append(rows, paletteRow{kind: paletteRoomRow, section: section, room: r, target: t})
	}
	addUser := func(u matrix.DirectoryUser) {
		if u.UserID == "" || listedUsers[u.UserID] {
			return
		}
		listedUsers[u.UserID] = true
		rows = append(rows, paletteRow{kind: paletteUserRow, section: paletteSectionPeople, user: u})
	}
	addActions := func(section paletteSection, actions []paletteAction, limit int) {
		if limit > 0 && len(actions) > limit {
			actions = actions[:limit]
		}
		for _, a := range actions {
			rows = append(rows, paletteRow{kind: paletteActionRow, section: section, action: a})
		}
	}
	status := func(section paletteSection, st paletteStatus, empty bool) {
		if st.loading || st.err != "" || empty {
			rows = append(rows, paletteRow{kind: paletteStatusRow, section: section, status: st})
		}
	}
	if t := in.target; t != nil && t.room != "" {
		joined, ok := joinedRoomFor(in.rooms, t.room)
		// An alias the room does not publish as its canonical one is known
		// to be joined once its summary names the room.
		if !ok && in.preview != nil && in.preview.ID != "" {
			joined, ok = joinedRoomFor(in.rooms, string(in.preview.ID))
		}
		if ok {
			addRoom(paletteSectionTarget, joined, *t)
		} else {
			rows = append(rows, paletteRow{kind: paletteTargetRow, section: paletteSectionTarget, target: *t, preview: in.preview})
		}
	}
	addTargetUser := func() {
		if t := in.target; t != nil && t.user != "" {
			u := matrix.DirectoryUser{UserID: t.user}
			if in.targetUser != nil {
				u = *in.targetUser
			}
			addUser(u)
		}
	}

	if in.mode == paletteMessages || (in.mode == paletteAll && in.msg.hasFilters()) {
		if e := in.msg.editing; e != nil {
			section := paletteSectionRooms
			var pool []state.Room
			var leftSet map[id.RoomID]bool
			if e.kind == messageFilterSpace {
				section = paletteSectionSpaces
				for _, r := range in.rooms {
					if r.IsSpace {
						pool = append(pool, r)
					}
				}
			} else {
				for _, r := range in.rooms {
					if !r.IsSpace {
						pool = append(pool, r)
					}
				}
				if len(in.leftRooms) > 0 {
					leftSet = make(map[id.RoomID]bool, len(in.leftRooms))
					for _, r := range in.leftRooms {
						if !r.IsSpace {
							pool = append(pool, r)
							leftSet[r.ID] = true
						}
					}
				}
			}
			for i, r := range matchRooms(pool, e.value) {
				if i == paletteJoinedLimit {
					break
				}
				rows = append(rows, paletteRow{kind: paletteFilterRow, section: section, room: r, left: leftSet[r.ID]})
			}
			return rows
		}
		msgText := in.msg.text
		if !in.msg.hasFilters() && msgText == "" {
			msgText = in.text
		}
		section := paletteSectionMessages
		if msgText == "" {
			section = paletteSectionMentions
		}
		for _, h := range in.hits {
			rows = append(rows, paletteRow{kind: paletteHitRow, section: section, hit: h})
		}
		if in.hitsNext && !in.messages.loading && in.messages.err == "" {
			rows = append(rows, paletteRow{kind: paletteMoreRow, section: section})
		}
		status(section, in.messages, len(in.hits) == 0)
		return rows
	}

	switch in.mode {
	case paletteAll:
		if in.text == "" {
			n := 0
			for _, r := range roomsMatching(in.rooms, "", func(id.RoomID) bool { return true }) {
				if n == paletteRecentLimit {
					break
				}
				addRoom(paletteSectionRecent, r, paletteTarget{})
				n++
			}
			return rows
		}
		matched := matchRooms(slices.Clone(in.rooms), in.text)
		var rooms, spaces int
		for _, r := range matched {
			if r.IsSpace && spaces < paletteSpacesLimit {
				spaces++
				addRoom(paletteSectionSpaces, r, paletteTarget{})
			} else if !r.IsSpace && rooms < paletteRoomsLimit {
				rooms++
				addRoom(paletteSectionRooms, r, paletteTarget{})
			}
		}
		// Spaces come after the rooms whatever matched first.
		slices.SortStableFunc(rows, func(x, y paletteRow) int { return int(x.section) - int(y.section) })
		addTargetUser()
		for i, u := range in.local {
			if i == palettePeopleLimit {
				break
			}
			addUser(u)
		}
		addActions(paletteSectionCommands, in.commands, paletteActionsLimit)
		addActions(paletteSectionSettings, in.settings, paletteActionsLimit)
		addActions(paletteSectionFind, in.find, 0)
	case paletteRooms:
		if in.text != "" {
			for i, r := range matchRooms(slices.Clone(in.rooms), in.text) {
				if i == paletteJoinedLimit {
					break
				}
				addRoom(paletteSectionJoined, r, paletteTarget{})
			}
		}
		n := 0
		for _, d := range in.public {
			if listedRooms[d.RoomID] {
				continue
			}
			listedRooms[d.RoomID] = true
			rows = append(rows, paletteRow{kind: palettePublicRow, section: paletteSectionPublic, public: d})
			n++
		}
		if in.publicNext && !in.directory.loading && in.directory.err == "" {
			rows = append(rows, paletteRow{kind: paletteMoreRow, section: paletteSectionPublic})
		}
		status(paletteSectionPublic, in.directory, n == 0)
	case palettePeople:
		addTargetUser()
		for i, u := range in.local {
			if i == paletteJoinedLimit {
				break
			}
			addUser(u)
		}
		for _, u := range in.found {
			addUser(u)
		}
		status(paletteSectionPeople, in.people, in.text != "" && len(listedUsers) == 0)
	case paletteCommands:
		addActions(paletteSectionCommands, in.commands, 0)
		addActions(paletteSectionSettings, in.settings, 0)
	}
	return rows
}
