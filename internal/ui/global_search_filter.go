// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"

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

func blocksHaveKind(blocks []paletteBlock, kind paletteBlockKind) bool {
	return slices.ContainsFunc(blocks, func(b paletteBlock) bool { return b.kind == kind })
}

func blocksRoom(blocks []paletteBlock) (paletteBlock, bool) {
	for _, b := range blocks {
		if b.kind == paletteBlockRoom {
			return b, true
		}
	}
	return paletteBlock{}, false
}

func blocksSpace(blocks []paletteBlock) (paletteBlock, bool) {
	for _, b := range blocks {
		if b.kind == paletteBlockSpace {
			return b, true
		}
	}
	return paletteBlock{}, false
}

func blocksUser(blocks []paletteBlock) (paletteBlock, bool) {
	for _, b := range blocks {
		if b.kind == paletteBlockUser {
			return b, true
		}
	}
	return paletteBlock{}, false
}

type messageScope struct {
	filtered bool
	rooms    []id.RoomID
}

func (s messageScope) equal(o messageScope) bool {
	return s.filtered == o.filtered && slices.Equal(s.rooms, o.rooms)
}

// resolvePaletteMessageScope computes the room IDs covered by blocks for
// message search: a specific Room block takes precedence over a Space block;
// a Space block expands to all descendant non-space rooms; otherwise unfiltered.
func resolvePaletteMessageScope(st *state.Store, blocks []paletteBlock) messageScope {
	if rb, ok := blocksRoom(blocks); ok && rb.roomID != "" {
		return messageScope{filtered: true, rooms: []id.RoomID{rb.roomID}}
	}
	if sb, ok := blocksSpace(blocks); ok && sb.roomID != "" {
		ids := st.SpaceRoomIDs(sb.roomID)
		slices.Sort(ids)
		return messageScope{filtered: true, rooms: ids}
	}
	return messageScope{}
}

// publicRoomBlockID returns the room ID when blocks are scoped to a single
// public (unencrypted, non-DM) room, or "" otherwise.
func publicRoomBlockID(blocks []paletteBlock) id.RoomID {
	rb, ok := blocksRoom(blocks)
	if !ok || !rb.isPublic {
		return ""
	}
	return rb.roomID
}

// useServerMessageSearch reports whether message search can run on the
// homeserver: true only when scoped to a single public (unencrypted, non-DM)
// room with non-empty query text.
func useServerMessageSearch(blocks []paletteBlock, queryText string) bool {
	if queryText == "" {
		return false
	}
	return publicRoomBlockID(blocks) != ""
}
