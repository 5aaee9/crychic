// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

// paletteRoomBlockLabel returns the display label for a room in search rows
// and context blocks (a 2-member direct room is shown as "Room with <name>").
func paletteRoomBlockLabel(cx *core.Scope, r state.Room) string {
	label := r.Name
	if label == "" {
		label = string(r.CanonicalAlias)
	}
	if label == "" {
		label = string(r.ID)
	}
	if r.IsDirect() && r.Name != "" {
		return locales.GlobalSearchRoomWith(cx, r.Name)
	}
	return label
}

type paletteBlockKind uint8

const (
	paletteBlockSpace paletteBlockKind = iota
	paletteBlockRoom
	paletteBlockUser
)

// paletteBlock is a committed filter/target context block in the global search
// bar (a Space, a Room, or a User), added via Tab / Right-Arrow.
type paletteBlock struct {
	kind      paletteBlockKind
	roomID    id.RoomID
	userID    id.UserID
	label     string
	abbr      string
	avatarMXC id.ContentURIString
	colorIdx  int
	isPublic  bool
	direct    bool
}

func (b paletteBlock) key() string {
	switch b.kind {
	case paletteBlockSpace:
		return "space:" + string(b.roomID)
	case paletteBlockRoom:
		return "room:" + string(b.roomID)
	case paletteBlockUser:
		return "user:" + string(b.userID)
	}
	return ""
}

func paletteBlockFromRoom(r state.Room) paletteBlock {
	kind := paletteBlockRoom
	if r.IsSpace {
		kind = paletteBlockSpace
	}
	label := r.Name
	if label == "" {
		label = string(r.CanonicalAlias)
	}
	if label == "" {
		label = string(r.ID)
	}
	abbr := r.Abbr
	if abbr == "" {
		abbr = state.AbbrFor(label)
	}
	return paletteBlock{
		kind:      kind,
		roomID:    r.ID,
		label:     label,
		abbr:      abbr,
		avatarMXC: r.AvatarMXC,
		colorIdx:  r.ColorIndex,
		isPublic:  !r.IsSpace && !r.IsEncrypted && !r.IsDirect(),
		direct:    r.IsDirect() && r.Name != "",
	}
}

func paletteBlockFromUser(u matrix.DirectoryUser) paletteBlock {
	label := u.DisplayName
	if label == "" {
		label = string(u.UserID)
	}
	return paletteBlock{
		kind:      paletteBlockUser,
		userID:    u.UserID,
		label:     label,
		abbr:      state.AbbrFor(label),
		avatarMXC: u.AvatarMXC,
		colorIdx:  state.ColorIndexFor(string(u.UserID)),
	}
}

func blocksRoom(blocks []paletteBlock) (paletteBlock, bool) {
	for _, b := range blocks {
		if b.kind == paletteBlockRoom {
			return b, true
		}
	}
	return paletteBlock{}, false
}

// searchPlan separates the query's sources from results that arrive later.
type searchPlan struct {
	mode       paletteMode
	blocks     []paletteBlock
	text       string
	room       id.RoomID
	space      id.RoomID
	sender     id.UserID
	publicRoom id.RoomID
	target     *paletteTarget

	rooms, members, messages bool
	commands, settings       bool
	public, people           bool
	offerDirectory           bool
}

func (in paletteInput) plan() searchPlan {
	mode, blocks := in.mode, in.blocks
	plan := searchPlan{mode: mode, blocks: blocks, text: strings.TrimSpace(in.text)}
	for _, block := range blocks {
		switch block.kind {
		case paletteBlockRoom:
			plan.room = block.roomID
			if mode == paletteAll && block.isPublic {
				plan.publicRoom = block.roomID
			}
		case paletteBlockSpace:
			plan.space = block.roomID
		case paletteBlockUser:
			plan.sender = block.userID
		}
	}
	unscoped := len(blocks) == 0
	words := plan.text != ""
	switch mode {
	case paletteCommands:
		plan.commands = true
	case palettePublicRooms:
		plan.public = true
	case paletteRooms:
		plan.rooms = true
		plan.offerDirectory = unscoped
	case palettePeople:
		plan.members = words || plan.room != "" || plan.space != ""
		plan.people = words && plan.room == ""
	case paletteAll:
		plan.rooms = plan.room == ""
		plan.members = (unscoped && words) || (plan.room != "" && plan.sender == "")
		plan.messages = plan.sender != "" || (!unscoped && words)
		plan.commands = unscoped && words
	}
	plan.settings = unscoped && plan.commands
	if unscoped && words && mode != paletteCommands {
		target, ok := mode.target(plan.text)
		switch {
		case ok && target.room != "" && mode != palettePeople:
			plan.target = &target
			plan.rooms = true
		case ok && target.user != "" && (mode == palettePeople || mode == paletteAll):
			plan.target = &target
		}
	}
	return plan
}

func (plan searchPlan) allowsPrefix(mode paletteMode) bool {
	if plan.mode == paletteCommands || plan.mode == palettePublicRooms || plan.mode == mode {
		return false
	}
	switch mode {
	case paletteRooms:
		return plan.room == ""
	case palettePeople:
		return plan.sender == ""
	case paletteCommands:
		return true
	}
	return false
}

// Sender-only matches always use newest-first order.
func (plan searchPlan) orderedMessages() bool {
	return plan.messages && plan.text != ""
}

func (plan searchPlan) serverEligible() bool {
	return plan.publicRoom != "" && plan.text != ""
}

// A room narrows a space. An empty space must never expand to all rooms.
func (plan searchPlan) scope(store *state.Store) messageScope {
	if plan.room != "" {
		return messageScope{filtered: true, rooms: []id.RoomID{plan.room}}
	}
	if plan.space != "" {
		ids := store.SpaceRoomIDs(plan.space)
		slices.Sort(ids)
		return messageScope{filtered: true, rooms: ids}
	}
	return messageScope{}
}

type messageScope struct {
	filtered bool
	rooms    []id.RoomID
}

func (s messageScope) equal(o messageScope) bool {
	return s.filtered == o.filtered && slices.Equal(s.rooms, o.rooms)
}
