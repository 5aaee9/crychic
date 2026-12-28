// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/id"

	"crychic/internal/matrix"
	"crychic/internal/matrix/mxlink"
	"crychic/internal/state"
)

const (
	paletteRecentLimit  = 8
	paletteRoomsLimit   = 6
	paletteSpacesLimit  = 3
	palettePeopleLimit  = 5
	paletteActionsLimit = 5
	paletteJoinedLimit  = 12
)

// paletteMode is the active prefix mode in the search bar.
type paletteMode int

const (
	paletteAll paletteMode = iota
	paletteRooms
	palettePublicRooms
	palettePeople
	paletteCommands
)

func (m paletteMode) prefix() string {
	switch m {
	case paletteRooms, palettePublicRooms:
		return "#"
	case palettePeople:
		return "@"
	case paletteCommands:
		return "/"
	}
	return ""
}

// paletteTarget is a room or a user a query names in full: by address, by
// ID, or by a link, which may point at an event too.
type paletteTarget struct {
	room  string
	user  id.UserID
	event id.EventID
	via   []string
}

func (m paletteMode) target(text string) (paletteTarget, bool) {
	if m == paletteCommands {
		return paletteTarget{}, false
	}
	target, ok := parsePaletteTarget(text)
	// A consumed # or @ may also be the first character of a Matrix address.
	if !ok && m != paletteAll && !strings.HasPrefix(text, m.prefix()) {
		return parsePaletteTarget(m.prefix() + text)
	}
	return target, ok
}

func parsePaletteTarget(query string) (paletteTarget, bool) {
	q := strings.TrimSpace(query)
	// A permalink copied or printed without its scheme reads as one too.
	for _, raw := range []string{q, "https://" + q} {
		if link, ok := mxlink.Parse(raw); ok {
			return paletteTarget{room: link.Room, user: link.User, event: link.Event, via: link.Via}, true
		}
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
	case strings.HasPrefix(q, "#") && strings.Contains(q, ":") && !strings.ContainsAny(q, " \t"):
		return q
	case strings.HasPrefix(q, "!") && len(q) > 1 && !strings.ContainsAny(q, " \t"):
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
	paletteSectionMessages
	// paletteSectionPartial holds the messages with only some of the words
	// searched for, after those with every word.
	paletteSectionPartial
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
	paletteUserRow
	paletteHitRow
	paletteActionRow
	// paletteMoreRow loads the next page of its section.
	paletteMoreRow
	// paletteStatusRow closes a section whose results load, failed or are
	// empty.
	paletteStatusRow
)

// paletteAction is a command, a setting, or an action row.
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
	// query or mode.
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
	// address is the email address or phone number user was found by.
	address string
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

func (r paletteRow) committableBlock() (paletteBlock, bool) {
	switch r.kind {
	case paletteRoomRow:
		return paletteBlockFromRoom(r.room), true
	case paletteUserRow:
		return paletteBlockFromUser(r.user), true
	}
	return paletteBlock{}, false
}

func sectionKey(s paletteSection) string {
	switch s {
	case paletteSectionPublic:
		return "public"
	case paletteSectionPeople:
		return "people"
	case paletteSectionMessages:
		return "messages"
	case paletteSectionPartial:
		return "partial"
	}
	return "results"
}

// paletteInput is what the palette knows for one query.
type paletteInput struct {
	blocks     []paletteBlock
	mode       paletteMode
	text       string
	target     *paletteTarget
	preview    *state.SpaceChildRoom
	targetUser *matrix.DirectoryUser
	rooms      []state.Room
	local      []matrix.DirectoryUser
	found      []matrix.DirectoryUser
	people     paletteStatus
	threePID   paletteThreePIDRows
	public     []matrix.DirectoryRoom
	publicNext bool
	directory  paletteStatus
	hits       []state.SearchHit
	hitsNext   bool
	messages   paletteStatus
	commands   []paletteAction
	settings   []paletteAction
	publicAct  *paletteAction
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
	addTargetRoom := func() {
		if t := in.target; t != nil && t.room != "" {
			joined, ok := joinedRoomFor(in.rooms, t.room)
			if !ok && in.preview != nil && in.preview.ID != "" {
				joined, ok = joinedRoomFor(in.rooms, string(in.preview.ID))
			}
			if ok {
				addRoom(paletteSectionTarget, joined, *t)
			} else {
				rows = append(rows, paletteRow{kind: paletteTargetRow, section: paletteSectionTarget, target: *t, preview: in.preview})
			}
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
	addMessages := func(showEmpty bool) {
		// The next page continues the section of the last hit.
		last := paletteSectionMessages
		for _, h := range in.hits {
			last = paletteSectionMessages
			if h.Partial {
				last = paletteSectionPartial
			}
			rows = append(rows, paletteRow{kind: paletteHitRow, section: last, hit: h})
		}
		if in.messages.err != "" {
			rows = append(rows, paletteRow{kind: paletteStatusRow, section: last, status: in.messages})
			return
		}
		if in.hitsNext {
			rows = append(rows, paletteRow{kind: paletteMoreRow, section: last, status: in.messages})
			return
		}
		if len(in.hits) == 0 && (in.messages.loading || showEmpty) {
			rows = append(rows, paletteRow{kind: paletteStatusRow, section: paletteSectionMessages, status: in.messages})
		}
	}

	switch in.mode {
	case paletteCommands:
		addActions(paletteSectionCommands, in.commands, 0)
		if len(in.blocks) == 0 {
			addActions(paletteSectionSettings, in.settings, 0)
		}
		return rows

	case palettePublicRooms:
		addTargetRoom()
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
		return rows

	case paletteRooms:
		addTargetRoom()
		var matched []state.Room
		if in.text != "" {
			matched = matchRooms(slices.Clone(in.rooms), in.text)
		} else {
			matched = roomsMatching(in.rooms, "", func(id.RoomID) bool { return true })
		}
		var spaces, rooms int
		for _, r := range matched {
			if r.IsSpace {
				if spaces < paletteJoinedLimit {
					spaces++
					addRoom(paletteSectionSpaces, r, paletteTarget{})
				}
			} else if rooms < paletteJoinedLimit {
				rooms++
				addRoom(paletteSectionRooms, r, paletteTarget{})
			}
		}
		slices.SortStableFunc(rows, func(x, y paletteRow) int { return int(x.section) - int(y.section) })
		if len(in.blocks) == 0 && in.publicAct != nil {
			rows = append(rows, paletteRow{kind: paletteActionRow, section: paletteSectionFind, action: *in.publicAct})
		}
		return rows

	case palettePeople:
		addTargetUser()
		if u := in.threePID.user; u != nil && !listedUsers[u.UserID] {
			listedUsers[u.UserID] = true
			rows = append(rows, paletteRow{kind: paletteUserRow, section: paletteSectionPeople, user: *u, address: in.threePID.address})
		}
		for i, u := range in.local {
			if i == paletteJoinedLimit {
				break
			}
			addUser(u)
		}
		for _, u := range in.found {
			addUser(u)
		}
		people := in.people
		people.loading = people.loading || in.threePID.status.loading
		if people.err == "" && len(listedUsers) == 0 {
			people.err = in.threePID.status.err
		}
		status(paletteSectionPeople, people, in.text != "" && len(listedUsers) == 0)
		if act := in.threePID.action; act != nil {
			rows = append(rows, paletteRow{kind: paletteActionRow, section: paletteSectionFind, action: *act})
		}
		return rows
	}

	// paletteAll (no active prefix): behavior depends on committed context blocks.
	hasRoom := blocksHaveKind(in.blocks, paletteBlockRoom)
	hasSpace := blocksHaveKind(in.blocks, paletteBlockSpace)
	hasUser := blocksHaveKind(in.blocks, paletteBlockUser)

	switch {
	case hasRoom && hasUser:
		addMessages(true)
		return rows

	case hasRoom:
		if in.text != "" {
			for i, u := range in.local {
				if i == palettePeopleLimit {
					break
				}
				addUser(u)
			}
			addMessages(len(listedUsers) == 0)
		} else {
			for i, u := range in.local {
				if i == palettePeopleLimit {
					break
				}
				addUser(u)
			}
		}
		return rows

	case hasUser:
		var matched []state.Room
		if in.text != "" {
			matched = matchRooms(slices.Clone(in.rooms), in.text)
		} else {
			matched = roomsMatching(in.rooms, "", func(id.RoomID) bool { return true })
		}
		for i, r := range matched {
			if i == paletteRoomsLimit {
				break
			}
			addRoom(paletteSectionRooms, r, paletteTarget{})
		}
		addMessages(len(listedRooms) == 0)
		return rows

	case hasSpace:
		var matched []state.Room
		if in.text != "" {
			matched = matchRooms(slices.Clone(in.rooms), in.text)
		} else {
			matched = roomsMatching(in.rooms, "", func(id.RoomID) bool { return true })
		}
		for i, r := range matched {
			if i == paletteRoomsLimit {
				break
			}
			addRoom(paletteSectionRooms, r, paletteTarget{})
		}
		if in.text != "" {
			addMessages(len(listedRooms) == 0)
		}
		return rows
	}

	// Blank open-ended search (no blocks, no prefix): rooms, spaces, users, commands, settings (NO messages).
	addTargetRoom()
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
	return rows
}
