// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

const globalSearchDebounce = 300 * time.Millisecond

// localPeopleMatching lists members matching query, those starting with it
// first. When roomIDs is non-empty, only members of those rooms are searched
// (and an empty query lists them alphabetically). The signed-in user is
// included so they can find themselves in search.
func localPeopleMatching(st *state.Store, query string, limit int) []matrix.DirectoryUser {
	return roomMembersMatching(st, nil, query, limit)
}

func roomMembersMatching(st *state.Store, roomIDs []id.RoomID, query string, limit int) []matrix.DirectoryUser {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" && len(roomIDs) == 0 {
		return nil
	}
	seen := make(map[id.UserID]bool)
	var prefix, other []matrix.DirectoryUser
	visitMember := func(uid id.UserID, name string, avatar id.ContentURIString) {
		if uid == "" || seen[uid] {
			return
		}
		lowerName := strings.ToLower(name)
		uidLower := strings.ToLower(string(uid))
		u := matrix.DirectoryUser{UserID: uid, DisplayName: state.NameBesideUserID(name, uid), AvatarMXC: avatar}
		switch {
		case q == "":
			prefix = append(prefix, u)
		case strings.HasPrefix(lowerName, q), strings.HasPrefix(uidLower, q), strings.HasPrefix(strings.TrimPrefix(uidLower, "@"), q):
			prefix = append(prefix, u)
		case strings.Contains(lowerName, q), strings.Contains(uidLower, q):
			other = append(other, u)
		default:
			return
		}
		seen[uid] = true
	}
	visit := func(members []state.Member) {
		for _, m := range members {
			visitMember(m.UserID, m.DisplayName, m.AvatarMXC)
		}
	}
	if len(roomIDs) > 0 {
		for _, rid := range roomIDs {
			visit(st.Members[rid])
		}
	} else {
		for _, members := range st.Members {
			visit(members)
		}
	}
	visitMember(st.Account.UserID, st.Account.DisplayName, st.Account.AvatarMXC)
	byName := func(x, y matrix.DirectoryUser) int {
		if c := strings.Compare(strings.ToLower(x.DisplayName), strings.ToLower(y.DisplayName)); c != 0 {
			return c
		}
		return strings.Compare(string(x.UserID), string(y.UserID))
	}
	slices.SortFunc(prefix, byName)
	slices.SortFunc(other, byName)
	out := append(prefix, other...)
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

// roomsContainingUser returns joined non-space rooms (optionally inside
// allowedSpaceRooms) that uid is known to be a member of or DM partner with.
func roomsContainingUser(st *state.Store, uid id.UserID, allowedSpaceRooms map[id.RoomID]bool) []state.Room {
	var out []state.Room
	for rid, r := range st.Rooms {
		if r == nil || r.IsSpace || st.HiddenByUpgradeLocked(r) {
			continue
		}
		if allowedSpaceRooms != nil && !allowedSpaceRooms[rid] {
			continue
		}
		found := r.DMUserID == uid
		if !found {
			for _, m := range st.Members[rid] {
				if m.UserID == uid {
					found = true
					break
				}
			}
		}
		if found {
			out = append(out, *r)
		}
	}
	return out
}

func publicRoomName(d matrix.DirectoryRoom) string {
	switch {
	case d.Name != "":
		return d.Name
	case d.Alias != "":
		return string(d.Alias)
	}
	return string(d.RoomID)
}

// globalSearchPage is the public rooms loaded so far for one query.
type globalSearchPage struct {
	rooms []matrix.DirectoryRoom
	next  string
}

// paletteFetch runs one kind of remote search of the palette, which a newer
// one replaces.
type paletteFetch struct {
	cx       *core.Scope
	gen      uint64
	debounce *scopeTimer
	cancel   context.CancelFunc
}

func (f *paletteFetch) start(delay time.Duration, run func(ctx context.Context, post func(func()))) {
	if f.debounce != nil {
		f.debounce.Cancel()
	}
	if f.cancel != nil {
		f.cancel()
		f.cancel = nil
	}
	f.gen++
	if run == nil {
		return
	}
	mine := f.gen
	ctx, cancel := context.WithCancel(context.Background())
	f.cancel = cancel
	post := func(fn func()) {
		f.cx.Post(func() {
			if f.gen == mine {
				fn()
			}
		})
	}
	if f.debounce == nil {
		f.debounce = newScopeTimer(f.cx)
	}
	f.debounce.After(delay, func() {
		go run(ctx, post)
	})
}

func (a *App) openGlobalSearch() { a.openGlobalSearchIn(paletteAll) }

// openGlobalSearchIn opens the search palette in mode.
func (a *App) openGlobalSearchIn(mode paletteMode) {
	if a.globalSearchOpen == nil {
		return
	}
	a.globalSearchBlocks.Set(nil)
	a.globalSearchMode.Set(mode)
	a.globalSearchQuery.Set("")
	a.globalSearchOpen.Set(true)
}

// openRoomMessageSearch opens the search palette pre-scoped to roomID with a
// Room context block so the user immediately searches its messages and members.
func (a *App) openRoomMessageSearch(roomID id.RoomID) {
	if a.globalSearchOpen == nil {
		return
	}
	var blocks []paletteBlock
	if roomID != "" {
		a.store.WithRLock(func(st *state.Store) {
			if r := st.Rooms[roomID]; r != nil {
				blocks = []paletteBlock{paletteBlockFromRoom(*r)}
			} else if lr := st.LeftRooms[roomID]; lr != nil {
				blocks = []paletteBlock{paletteBlockFromRoom(lr.Room)}
			}
		})
	}
	a.globalSearchBlocks.Set(blocks)
	a.globalSearchMode.Set(paletteAll)
	a.globalSearchQuery.Set("")
	a.globalSearchOpen.Set(true)
}

func (a *App) openGlobalSearchFor(cx *core.Scope, roomID id.RoomID, target paletteTarget, preview *state.SpaceChildRoom) {
	if roomID != "" {
		a.navigateRoom(roomID)
		if target.event != "" {
			a.jumpToMessage(roomID, target.event)
		}
		return
	}
	if preview != nil && preview.ID != "" {
		ch := *preview
		if len(ch.Via) == 0 {
			ch.Via = target.via
		}
		a.openUnjoinedRoom(cx, ch)
		return
	}
	a.openUnjoinedTarget(cx, target.room, target.via)
}

func (a *App) openPublicRoom(cx *core.Scope, d matrix.DirectoryRoom) {
	if d.Joined {
		if d.IsSpace {
			a.navigateSpace(d.RoomID)
		} else {
			a.openRoom(d.RoomID)
		}
		return
	}
	var via []string
	if d.Via != "" {
		via = []string{d.Via}
	}
	a.openUnjoinedRoom(cx, state.SpaceChildRoom{
		ID:                 d.RoomID,
		CanonicalAlias:     d.Alias,
		Name:               d.Name,
		Topic:              d.Topic,
		AvatarMXC:          d.AvatarMXC,
		NumJoinedMembers:   d.Members,
		JoinRule:           d.JoinRule,
		IsSpace:            d.IsSpace,
		Via:                via,
		WorldReadable:      d.WorldReadable,
		WorldReadableKnown: true,
	})
}

func (a *App) openPaletteUser(cx *core.Scope, uid id.UserID, ctxRoom id.RoomID) {
	if uid == "" {
		return
	}
	a.openUserDetails(cx, uid, ctxRoom)
}

// searchPublicRoomsMultiServer queries the user's homeserver plus any
// configured directory servers concurrently, merging and deduplicating rooms.
func (a *App) searchPublicRoomsMultiServer(ctx context.Context, q string, servers []string, next string) (globalSearchPage, error) {
	if a.matrix == nil {
		return globalSearchPage{}, nil
	}
	// Deduplicate and sanitize configured remote servers, keeping "" (homeserver) first.
	home := strings.ToLower(strings.TrimSpace(a.selfUserID().Homeserver()))
	targets := []string{""}
	seenSrv := map[string]bool{"": true}
	if home != "" {
		seenSrv[home] = true
	}
	for _, raw := range servers {
		if len(targets) > maxDirectoryServers {
			break
		}
		if srv, ok := validSearchServerName(raw); ok && !seenSrv[srv] {
			seenSrv[srv] = true
			targets = append(targets, srv)
		}
	}

	// Single server (homeserver only): preserve native pagination token and bridged rooms.
	if len(targets) == 1 {
		reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		page, err := a.matrix.SearchRoomDirectory(reqCtx, q, "", matrix.DirectoryNetworkFilter{}, matrix.DirectoryAnyKind, next)
		if err != nil {
			return globalSearchPage{}, err
		}
		rooms := page.Rooms
		if next == "" {
			bridged, _ := a.matrix.SearchBridgedRooms(reqCtx, matrix.DirectoryNetworkFilter{}, strings.TrimSpace(q))
			rooms = mergeDirectoryRooms(bridged, rooms)
		}
		return globalSearchPage{rooms: rooms, next: page.NextBatch}, nil
	}

	type srvRes struct {
		idx   int
		rooms []matrix.DirectoryRoom
		err   error
	}
	results := make([]srvRes, len(targets))
	var wg sync.WaitGroup
	for i, srv := range targets {
		wg.Add(1)
		go func(idx int, host string) {
			defer wg.Done()
			reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
			defer cancel()
			page, err := a.matrix.SearchRoomDirectory(reqCtx, q, host, matrix.DirectoryNetworkFilter{}, matrix.DirectoryAnyKind, "")
			if err != nil {
				results[idx] = srvRes{idx: idx, err: err}
				return
			}
			rooms := page.Rooms
			if host == "" {
				bridged, _ := a.matrix.SearchBridgedRooms(reqCtx, matrix.DirectoryNetworkFilter{}, strings.TrimSpace(q))
				rooms = mergeDirectoryRooms(bridged, rooms)
			}
			results[idx] = srvRes{idx: idx, rooms: rooms}
		}(i, srv)
	}
	wg.Wait()

	byID := make(map[id.RoomID]matrix.DirectoryRoom)
	order := make([]id.RoomID, 0)
	var firstErr error
	succeeded := 0
	for _, r := range results {
		if r.err != nil {
			if firstErr == nil {
				firstErr = r.err
			}
			continue
		}
		succeeded++
		for _, room := range r.rooms {
			if room.RoomID == "" {
				continue
			}
			if prev, exists := byID[room.RoomID]; exists {
				merged := prev
				if room.Members > merged.Members || (merged.Name == "" && room.Name != "") {
					merged = room
				}
				if prev.Joined || room.Joined {
					merged.Joined = true
				}
				if merged.Via == "" {
					if prev.Via != "" {
						merged.Via = prev.Via
					} else {
						merged.Via = room.Via
					}
				}
				byID[room.RoomID] = merged
				continue
			}
			byID[room.RoomID] = room
			order = append(order, room.RoomID)
		}
	}
	if succeeded == 0 && firstErr != nil {
		return globalSearchPage{}, firstErr
	}
	merged := make([]matrix.DirectoryRoom, 0, len(order))
	for _, rid := range order {
		merged = append(merged, byID[rid])
	}
	slices.SortStableFunc(merged, func(x, y matrix.DirectoryRoom) int {
		return y.Members - x.Members
	})
	return globalSearchPage{rooms: merged}, nil
}

func (a *App) globalSearchDialog(cx *core.Scope) core.Node {
	open := a.globalSearchOpen
	blocks := a.globalSearchBlocks
	mode := a.globalSearchMode
	query := a.globalSearchQuery

	highlightedID := core.NewSignal(cx, "")
	armedBlock := core.NewSignal(cx, false)
	caretAtEnd := core.NewSignal(cx, true)
	composing := false

	dirPage := core.NewSignalFunc(cx, globalSearchPage{}, nil)
	dirLoading := core.NewSignal(cx, false)
	dirErr := core.NewSignal(cx, "")

	peopleRes := core.NewSignalFunc[[]matrix.DirectoryUser](cx, nil, nil)
	peopleLoading := core.NewSignal(cx, false)
	peopleErr := core.NewSignal(cx, "")

	threePID := a.paletteThreePIDLookup(cx, func() bool {
		return open.Get() && mode.Get() == palettePeople && !blocksHaveKind(blocks.Get(), paletteBlockRoom)
	}, query.Get)

	targetPreview := core.NewSignal[*state.SpaceChildRoom](cx, nil)
	targetUser := core.NewSignal[*matrix.DirectoryUser](cx, nil)

	dirFetch := &paletteFetch{cx: cx}
	peopleFetch := &paletteFetch{cx: cx}
	targetFetch := &paletteFetch{cx: cx}
	cx.Cleanup(func() {
		dirFetch.start(0, nil)
		peopleFetch.start(0, nil)
		targetFetch.start(0, nil)
	})

	msgScope := core.NewMemoFunc(cx, func() messageScope {
		_ = a.rev.Get()
		return resolvePaletteMessageScope(a.store, blocks.Get())
	}, messageScope.equal)

	msgSender := core.NewMemo(cx, func() id.UserID {
		if ub, ok := blocksUser(blocks.Get()); ok {
			return ub.userID
		}
		return ""
	})

	searchingMessages := core.NewMemo(cx, func() bool {
		if !open.Get() || mode.Get() != paletteAll {
			return false
		}
		blks := blocks.Get()
		if len(blks) == 0 {
			return false
		}
		hasRoom := blocksHaveKind(blks, paletteBlockRoom)
		hasUser := blocksHaveKind(blks, paletteBlockUser)
		hasSpace := blocksHaveKind(blks, paletteBlockSpace)
		q := strings.TrimSpace(query.Get())
		if hasUser {
			return true
		}
		return (hasRoom || hasSpace) && q != ""
	})

	msgOnServer := core.NewMemo(cx, func() bool {
		blks := blocks.Get()
		if !useServerMessageSearch(blks, strings.TrimSpace(query.Get())) {
			return false
		}
		return a.publicRoomSearchOnServer(publicRoomBlockID(blks))
	})

	// The order of the messages found starts as newest first each time the
	// palette opens.
	msgOrder := core.NewSignal(cx, matrix.SearchNewest)
	cx.Effect(func() {
		if !open.Get() {
			cx.Untrack(func() { msgOrder.Set(matrix.SearchNewest) })
		}
	})
	// Only a search for words has an order to choose: a sender's messages
	// without words are listed newest first.
	showMsgOrder := func() bool { return searchingMessages.Get() && strings.TrimSpace(query.Get()) != "" }

	messages := a.newMessageSearch(cx, msgScope.Get, msgSender.Get, query.Get, msgOnServer.Get, msgOrder.Get, searchingMessages.Get)

	// Fetch public rooms across own homeserver + configured search servers in # Public mode.
	loadPublic := func(q, next string) {
		if a.matrix == nil {
			dirLoading.Set(false)
			return
		}
		servers := a.accountPrefs().Get().DirectoryServers
		dirLoading.Set(true)
		dirErr.Set("")
		delay := globalSearchDebounce
		if next != "" || q == "" {
			delay = 0
		}
		dirFetch.start(delay, func(ctx context.Context, post func(func())) {
			page, err := a.searchPublicRoomsMultiServer(ctx, q, servers, next)
			post(func() {
				dirLoading.Set(false)
				if err != nil {
					dirErr.Set(locales.GlobalSearchPublicFailed(cx, a.inlineMatrixError(locales.For(cx), err)))
					return
				}
				if next != "" {
					prev := dirPage.GetUntracked()
					page.rooms = mergeDirectoryRooms(prev.rooms, page.rooms)
				}
				dirPage.Set(page)
			})
		})
	}

	cx.Effect(func() {
		isOpen := open.Get()
		m := mode.Get()
		q := strings.TrimSpace(query.Get())
		_ = a.accountSnapshot.Get().DirectoryServers
		cx.Untrack(func() {
			if !isOpen || m != palettePublicRooms {
				dirFetch.start(0, nil)
				dirLoading.Set(false)
				dirErr.Set("")
				dirPage.Set(globalSearchPage{})
				return
			}
			loadPublic(q, "")
		})
	})

	// Fetch directory users in @ mode when not scoped to a single room.
	cx.Effect(func() {
		isOpen := open.Get()
		m := mode.Get()
		q := strings.TrimSpace(query.Get())
		hasRoom := blocksHaveKind(blocks.Get(), paletteBlockRoom)
		cx.Untrack(func() {
			if !isOpen || m != palettePeople || hasRoom || q == "" || a.matrix == nil {
				peopleFetch.start(0, nil)
				peopleLoading.Set(false)
				peopleErr.Set("")
				peopleRes.Set(nil)
				return
			}
			peopleLoading.Set(true)
			peopleErr.Set("")
			peopleFetch.start(globalSearchDebounce, func(ctx context.Context, post func(func())) {
				res, err := a.matrix.SearchUserDirectory(ctx, q)
				if err == nil {
					bridged, _ := a.matrix.SearchBridgedUsers(ctx, q)
					res.Users = mergeDirectoryUsers(res.Users, bridged)
				}
				post(func() {
					peopleLoading.Set(false)
					if err != nil {
						peopleErr.Set(locales.GlobalSearchPeopleFailed(cx, a.inlineMatrixError(locales.For(cx), err)))
						return
					}
					peopleRes.Set(res.Users)
				})
			})
		})
	})

	// Resolve an explicit room alias / ID / user ID target when typed in full.
	cx.Effect(func() {
		isOpen := open.Get()
		m := mode.Get()
		q := strings.TrimSpace(query.Get())
		blks := blocks.Get()
		cx.Untrack(func() {
			targetPreview.Set(nil)
			targetUser.Set(nil)
			if !isOpen || len(blks) > 0 || a.matrix == nil {
				targetFetch.start(0, nil)
				return
			}
			tgt, ok := m.target(q)
			if !ok {
				targetFetch.start(0, nil)
				return
			}
			if tgt.user != "" {
				uid := tgt.user
				targetFetch.start(globalSearchDebounce, func(ctx context.Context, post func(func())) {
					u, err := a.matrix.LookupUser(ctx, uid)
					if err != nil {
						return
					}
					post(func() {
						targetUser.Set(&u)
					})
				})
				return
			}
			if tgt.room != "" {
				room := tgt.room
				via := tgt.via
				targetFetch.start(globalSearchDebounce, func(ctx context.Context, post func(func())) {
					summary, err := a.matrix.GetRoomSummary(ctx, room, via)
					if err != nil || summary == nil {
						return
					}
					post(func() { targetPreview.Set(summary) })
				})
				return
			}
			targetFetch.start(0, nil)
		})
	})

	commandRef := new(base.CommandRef)

	closeDialog := func() {
		open.Set(false)
		blocks.Set(nil)
		mode.Set(paletteAll)
		query.Set("")
		highlightedID.Set("")
		armedBlock.Set(false)
	}

	commitBlock := func(b paletteBlock) bool {
		cur := blocks.GetUntracked()
		if blocksHaveKind(cur, b.kind) {
			return false
		}
		blocks.Set(append(slices.Clone(cur), b))
		if b.kind == paletteBlockRoom || b.kind == paletteBlockSpace {
			if mode.GetUntracked() == paletteRooms {
				mode.Set(paletteAll)
			}
		} else if b.kind == paletteBlockUser {
			if mode.GetUntracked() == palettePeople {
				mode.Set(paletteAll)
			}
		}
		armedBlock.Set(false)
		query.Set("")
		commandRef.Focus()
		return true
	}

	removeBlock := func(target paletteBlock) {
		cur := blocks.GetUntracked()
		next := slices.DeleteFunc(slices.Clone(cur), func(b paletteBlock) bool { return b.key() == target.key() })
		blocks.Set(next)
		armedBlock.Set(false)
		commandRef.Focus()
	}

	canActivatePrefix := func(m paletteMode) bool {
		blks := blocks.GetUntracked()
		cur := mode.GetUntracked()
		if cur == paletteCommands || cur == palettePublicRooms {
			return false
		}
		switch m {
		case paletteRooms:
			return cur != paletteRooms && !blocksHaveKind(blks, paletteBlockRoom)
		case palettePeople:
			return cur != palettePeople && !blocksHaveKind(blks, paletteBlockUser)
		case paletteCommands:
			return true
		}
		return false
	}

	activatePrefix := func(m paletteMode) {
		if !canActivatePrefix(m) {
			return
		}
		mode.Set(m)
		query.Set("")
		commandRef.Focus()
	}

	var rowsByID func() map[string]paletteRow

	rowsMemo := core.NewMemoFunc(cx, func() []paletteRow {
		if !open.Get() {
			return nil
		}
		_ = a.rev.Get()
		blks := blocks.Get()
		m := mode.Get()
		text := strings.TrimSpace(query.Get())
		hasRoom := blocksHaveKind(blks, paletteBlockRoom)
		hasSpace := blocksHaveKind(blks, paletteBlockSpace)
		hasUser := blocksHaveKind(blks, paletteBlockUser)

		var tgt *paletteTarget
		if len(blks) == 0 {
			if t, ok := m.target(text); ok {
				tgt = &t
			}
		}

		// Compute candidate rooms and local users according to committed blocks.
		var spaceRoomSet map[id.RoomID]bool
		var spaceRoomList []id.RoomID
		if sb, ok := blocksSpace(blks); ok && sb.roomID != "" {
			spaceRoomList = a.store.SpaceRoomIDs(sb.roomID)
			spaceRoomSet = make(map[id.RoomID]bool, len(spaceRoomList))
			for _, rid := range spaceRoomList {
				spaceRoomSet[rid] = true
			}
		}
		var rooms []state.Room
		var localUsers []matrix.DirectoryUser
		a.store.WithRLock(func(st *state.Store) {
			switch {
			case hasUser && !hasRoom:
				ub, _ := blocksUser(blks)
				rooms = roomsContainingUser(st, ub.userID, spaceRoomSet)
			case hasSpace && !hasRoom:
				for _, rid := range spaceRoomList {
					if r := st.Rooms[rid]; r != nil && !r.IsSpace && !st.HiddenByUpgradeLocked(r) {
						rooms = append(rooms, *r)
					}
				}
			default:
				for _, r := range st.Rooms {
					if r != nil && !st.HiddenByUpgradeLocked(r) {
						rooms = append(rooms, *r)
					}
				}
			}

			switch {
			case hasRoom:
				rb, _ := blocksRoom(blks)
				if !hasUser {
					localUsers = roomMembersMatching(st, []id.RoomID{rb.roomID}, text, 20)
				}
			case hasSpace && m == palettePeople:
				localUsers = roomMembersMatching(st, spaceRoomList, text, 20)
			case m == palettePeople || (m == paletteAll && len(blks) == 0 && text != ""):
				localUsers = localPeopleMatching(st, text, 20)
			}
		})

		var cmds, settings []paletteAction
		if m == paletteCommands || (m == paletteAll && len(blks) == 0 && text != "") {
			cmds = matchPaletteActions(a.paletteCommandsFor(cx, blks, func() {
				mode.Set(paletteAll)
				query.Set("")
			}), text)
			if len(blks) == 0 {
				settings = matchPaletteActions(a.paletteSettings(cx), text)
			}
		}

		var publicAct *paletteAction
		if m == paletteRooms && len(blks) == 0 {
			act := paletteAction{
				id:       "public-rooms",
				label:    locales.GlobalSearchPublicRoomsAction(cx),
				icon:     lucide.Search,
				keepOpen: true,
				run: func() {
					mode.Set(palettePublicRooms)
					commandRef.Focus()
				},
			}
			publicAct = &act
		}

		dp := dirPage.Get()
		in := paletteInput{
			blocks:     blks,
			mode:       m,
			text:       text,
			target:     tgt,
			preview:    targetPreview.Get(),
			targetUser: targetUser.Get(),
			rooms:      rooms,
			local:      localUsers,
			found:      peopleRes.Get(),
			people:     paletteStatus{loading: peopleLoading.Get(), err: peopleErr.Get()},
			threePID:   a.threePIDRows(cx, threePID()),
			public:     dp.rooms,
			publicNext: dp.next != "",
			directory:  paletteStatus{loading: dirLoading.Get(), err: dirErr.Get()},
			hits:       messages.hits.Get(),
			hitsNext:   messages.next.Get() != "",
			messages:   paletteStatus{loading: messages.loading.Get(), err: messages.errText.Get()},
			commands:   cmds,
			settings:   settings,
			publicAct:  publicAct,
		}
		return paletteRows(in)
	}, nil)

	rowsByIDMemo := core.NewMemoFunc(cx, func() map[string]paletteRow {
		rows := rowsMemo.Get()
		if len(rows) == 0 {
			return nil
		}
		byID := make(map[string]paletteRow, len(rows))
		for _, r := range rows {
			byID[r.id()] = r
		}
		return byID
	}, nil)

	items := core.NewMemoFunc(cx, func() []base.CommandItem {
		rows := rowsMemo.Get()
		out := make([]base.CommandItem, 0, len(rows))
		for _, r := range rows {
			out = append(out, a.paletteItem(cx, r))
		}
		return out
	}, nil)

	rowsByID = rowsByIDMemo.Get

	tryCommitHighlighted := func() bool {
		hid := highlightedID.GetUntracked()
		if hid == "" {
			return false
		}
		byID := rowsByID()
		if byID == nil {
			return false
		}
		r, ok := byID[hid]
		if !ok {
			return false
		}
		blk, ok := r.committableBlock()
		if !ok {
			return false
		}
		return commitBlock(blk)
	}

	onSelect := func(itemID string) {
		byID := rowsByID()
		if byID == nil {
			return
		}
		r, ok := byID[itemID]
		if !ok {
			return
		}
		switch r.kind {
		case paletteRoomRow:
			a.closeMobilePopupInstant(closeDialog)
			if r.room.IsSpace {
				a.navigateSpace(r.room.ID)
			} else {
				a.openGlobalSearchFor(cx, r.room.ID, r.target, r.preview)
			}
		case palettePublicRow:
			a.closeMobilePopupInstant(closeDialog)
			a.openPublicRoom(cx, r.public)
		case paletteTargetRow:
			a.closeMobilePopupInstant(closeDialog)
			a.openGlobalSearchFor(cx, "", r.target, r.preview)
		case paletteUserRow:
			var ctxRoom id.RoomID
			if rb, ok := blocksRoom(blocks.GetUntracked()); ok {
				ctxRoom = rb.roomID
			}
			a.closeMobilePopupInstant(closeDialog)
			a.openPaletteUser(cx, r.user.UserID, ctxRoom)
		case paletteHitRow:
			a.closeMobilePopupInstant(closeDialog)
			a.openSearchHit(r.hit)
		case paletteActionRow:
			keep := r.action.keepOpen
			if !keep {
				closeDialog()
			}
			if r.action.run != nil {
				r.action.run()
			}
			if keep {
				commandRef.Focus()
			}
		case paletteMoreRow:
			if r.section == paletteSectionPublic {
				if next := dirPage.GetUntracked().next; next != "" {
					loadPublic(strings.TrimSpace(query.GetUntracked()), next)
				}
			} else {
				messages.more()
			}
		}
	}

	editQuery := func(q string) {
		armedBlock.Set(false)
		if q == "#" && canActivatePrefix(paletteRooms) {
			mode.Set(paletteRooms)
			query.Set("")
			return
		}
		if q == "@" && canActivatePrefix(palettePeople) {
			mode.Set(palettePeople)
			query.Set("")
			return
		}
		if q == "/" && canActivatePrefix(paletteCommands) {
			mode.Set(paletteCommands)
			query.Set("")
			return
		}
		query.Set(q)
	}

	command := base.Command{
		Items:    items.Get,
		NoFilter: true,
		Query:    func() *string { q := query.Get(); return &q },
		OnQueryChange: func(q string) {
			if composing {
				query.Set(q)
			} else {
				editQuery(q)
			}
		},
		OnHighlightChange: func(id *string) {
			if id == nil {
				highlightedID.Set("")
			} else {
				highlightedID.Set(*id)
			}
		},
		PlaceholderFunc: func() string {
			m := mode.Get()
			blks := blocks.Get()
			switch m {
			case paletteRooms:
				return locales.GlobalSearchRoomsPlaceholder(cx)
			case palettePublicRooms:
				return locales.GlobalSearchPublic(cx)
			case palettePeople:
				if a.hasIdentityServerConfigured() {
					return locales.GlobalSearchPeopleThreePIDPlaceholder(cx)
				}
				return locales.GlobalSearchPeoplePlaceholder(cx)
			case paletteCommands:
				return locales.GlobalSearchCommandsPlaceholder(cx)
			}
			hasRoom := blocksHaveKind(blks, paletteBlockRoom)
			hasUser := blocksHaveKind(blks, paletteBlockUser)
			switch {
			case hasRoom && hasUser:
				return locales.GlobalSearchMessagesPlaceholder(cx)
			case hasRoom:
				return locales.GlobalSearchRoomPlaceholder(cx)
			case hasUser:
				return locales.GlobalSearchUserPlaceholder(cx)
			case blocksHaveKind(blks, paletteBlockSpace):
				return locales.GlobalSearchRoomsPlaceholder(cx)
			default:
				return locales.GlobalSearchPlaceholder(cx)
			}
		},
		SearchLabelFunc: func() string { return locales.GlobalSearchTitle(cx) },
		AutoFocus:       true,
		NoSeparator:     true,
		Ref:             commandRef,
		OnSelect:        onSelect,
		OnCancel:        closeDialog,
		TestID:          "global-search",
		Style:           core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinHeight: core.Pt(0), Direction: core.Column},
		SearchBarStyleFunc: func() core.Style {
			pad := core.Edges{Left: uiPt(16), Right: uiPt(52), Top: uiPt(10), Bottom: uiPt(10)}
			if a.isMobileLayout() {
				pad = core.Edges{Left: uiPt(8), Right: uiPt(8), Top: uiPt(8), Bottom: uiPt(8)}
				if a.verticalBar.holdsBack() {
					pad.Left = uiPt(16)
				}
			}
			return core.Style{
				FlexShrink:  core.NoShrink,
				MinHeight:   core.Pt(uiPt(56)),
				Direction:   core.Row,
				AlignItems:  core.AlignCenter,
				Gap:         uiPt(8),
				Padding:     pad,
				Borders:     core.Edges{Bottom: 1},
				BorderColor: a.roles().Hairline,
			}
		},
		SearchPrefix: core.Group{
			core.Show{
				When: a.isMobileLayout,
				Then: func(cx *core.Scope) core.Node {
					return core.Show{
						When: func() bool { return !a.verticalBar.holdsBack() },
						Then: func(cx *core.Scope) core.Node {
							return a.adwIconButtonFunc(cx, lucide.ArrowLeft, func() string { return locales.CommonBack(cx) }, nil, closeDialog)
						},
					}
				},
				Else: func(cx *core.Scope) core.Node {
					return core.Icon{
						SVG: lucide.Search(),
						StyleFunc: func() core.Style {
							return core.Style{FontSize: uiPt(17), Color: a.roles().TextMuted, FlexShrink: core.NoShrink}
						},
					}
				},
			},
			a.paletteContextBar(cx, blocks.Get, mode.Get, armedBlock.Get, removeBlock, func() {
				armedBlock.Set(false)
				if mode.GetUntracked() == palettePublicRooms {
					mode.Set(paletteRooms)
				} else {
					mode.Set(paletteAll)
				}
				commandRef.Focus()
			}),
		},
		SearchSuffix: core.Show{
			When: a.isMobileLayout,
			Then: func(cx *core.Scope) core.Node {
				return withTestID(a.adwIconButtonFunc(cx, lucide.Search, func() string { return locales.GlobalSearchTitle(cx) }, nil, func() {
					if hid := highlightedID.GetUntracked(); hid != "" {
						onSelect(hid)
						return
					}
					commandRef.Focus()
				}), "global-search-submit")
			},
		},
		SearchField: func(in core.Input) core.Node {
			in.TestID = "global-search-input"
			composing = false
			onComposition := in.OnCompositionChange
			in.OnCompositionChange = func(e core.Composition) {
				composing = e.Composing
				if onComposition != nil {
					onComposition(e)
				}
				if !composing {
					editQuery(query.GetUntracked())
				}
			}
			onSel := in.OnSelectionChange
			in.OnSelectionChange = func(r core.TextRange) {
				if onSel != nil {
					onSel(r)
				}
				n := len(utf16.Encode([]rune(query.GetUntracked())))
				caretAtEnd.Set(r.Start == r.End && r.End >= n)
			}
			in.StyleFunc = func() core.Style {
				p := a.roles()
				return core.Style{
					FlexGrow:         1,
					FlexShrink:       core.Shrink(1),
					MinWidth:         core.Pt(uiPt(80)),
					Padding:          core.All(0),
					BorderWidth:      0,
					Background:       core.Transparent,
					FontSize:         uiPt(15),
					Color:            p.Text,
					PlaceholderColor: p.TextMuted,
					CaretColor:       p.Accent,
					SelectionColor:   p.Selection,
				}
			}
			return in
		},
		ListStyle: core.Style{FlexGrow: 1, Padding: core.Edges{Left: uiPt(8), Top: uiPt(4), Right: uiPt(8), Bottom: uiPt(8)}},
		ItemStyleFunc: func() core.Style {
			return core.Style{
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				Padding:      edgesXY(uiPt(8), uiPt(6)),
				CornerRadius: uiPt(8),
				Cursor:       core.CursorPointer,
				Focus:        &core.Style{Background: a.roles().Active},
				Disabled:     &core.Style{Cursor: core.CursorDefault},
			}
		},
		GroupStyle: core.Style{Padding: core.Edges{Left: uiPt(8), Top: uiPt(10), Right: uiPt(8), Bottom: uiPt(4)}},
		RenderGroup: func(g base.CommandGroup) core.Node {
			return core.Text{
				Content:  g.Heading,
				MaxLines: 1,
				StyleFunc: func() core.Style {
					return core.Style{FontSize: uiPt(12), FontWeight: core.FontWeightBold, Color: a.roles().TextMuted}
				},
			}
		},
		RenderItem: func(e base.CommandEntry) core.Node {
			r := rowsByID()[e.ID]
			switch r.kind {
			case paletteStatusRow:
				return a.paletteStatusContent(cx, r)
			case paletteHitRow:
				hit := r.hit
				return core.Func(func(cx *core.Scope) core.Node {
					return a.searchHitRow(cx, func() state.SearchHit { return hit }, func() bool { return len(msgScope.Get().rooms) != 1 })
				})
			case paletteMoreRow:
				if r.section == paletteSectionMessages || r.section == paletteSectionPartial {
					return core.View{
						OnLayout: func(core.Bounds) { messages.more() },
						Children: []core.Node{a.paletteRowContent(e)},
					}
				}
			}
			return a.paletteRowContent(e)
		},
		Empty: core.View{
			Style: core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Padding: core.All(uiPt(24))},
			Children: []core.Node{
				core.Text{
					ContentFunc: func() string { return locales.GlobalSearchNoResults(cx) },
					StyleFunc: func() core.Style {
						return core.Style{FontSize: uiPt(13), Color: a.roles().TextMuted}
					},
				},
			},
		},
	}

	togglePalette := func(target paletteMode) {
		if open.GetUntracked() {
			if target == paletteAll || mode.GetUntracked() == target {
				closeDialog()
				return
			}
			mode.Set(target)
			query.Set("")
			commandRef.Focus()
			return
		}
		a.openGlobalSearchIn(target)
	}

	toggleMessageSearch := func() {
		rid := a.selectedRoom.GetUntracked()
		if open.GetUntracked() {
			if rb, ok := blocksRoom(blocks.GetUntracked()); ok && rb.roomID == rid && mode.GetUntracked() == paletteAll {
				closeDialog()
				return
			}
		}
		a.openRoomMessageSearch(rid)
	}

	bindPaletteKeys := func(s *core.Scope) {
		for _, b := range []struct {
			key  string
			mode paletteMode
		}{
			{"mod+k", paletteAll},
			{"mod+p", paletteAll},
			{"mod+shift+p", paletteCommands},
		} {
			s.OnKeyWith(b.key, core.KeyOptions{When: core.KeyAlways}, func() {
				togglePalette(b.mode)
			})
		}
		s.OnKeyWith("mod+f", core.KeyOptions{When: core.KeyAlways}, toggleMessageSearch)
	}
	bindPaletteKeys(cx)

	canTabCommit := func() bool {
		hid := highlightedID.Get()
		if hid == "" {
			return false
		}
		byID := rowsByID()
		if byID == nil {
			return false
		}
		r, ok := byID[hid]
		if !ok {
			return false
		}
		blk, ok := r.committableBlock()
		return ok && !blocksHaveKind(blocks.Get(), blk.kind)
	}

	hasFooterContent := func() bool {
		if !open.Get() {
			return false
		}
		if mode.Get() == palettePublicRooms {
			return true
		}
		m := mode.Get()
		blks := blocks.Get()
		showRooms := m != paletteRooms && m != paletteCommands && !blocksHaveKind(blks, paletteBlockRoom)
		showUsers := m != palettePeople && m != paletteCommands && !blocksHaveKind(blks, paletteBlockUser)
		showCommands := m != paletteCommands
		showSearchSource := m == paletteAll && publicRoomBlockID(blks) != ""
		showTabHint := !a.isMobileLayout() && canTabCommit()
		return showRooms || showUsers || showCommands || showSearchSource || showTabHint || showMsgOrder()
	}

	return a.adwPopup(cx, adwPopupSpec{
		Open: open.Get,
		OnOpenChange: func(isOpen bool, _ base.Reason) {
			if !isOpen {
				closeDialog()
			}
		},
		LabelFunc:        func() string { return locales.GlobalSearchTitle(cx) },
		Width:            uiPt(620),
		Height:           uiPt(520),
		Immersive:        true,
		CustomMobileBack: true,
		MobileFullScreen: true,
		Body: []core.Node{
			core.Func(func(modalCx *core.Scope) core.Node {
				bindPaletteKeys(modalCx)
				modalCx.OnKeyWith("tab", core.KeyOptions{When: core.KeyAlways}, func() {
					if !composing {
						armedBlock.Set(false)
						tryCommitHighlighted()
					}
				})
				return core.Group{
					core.Show{
						When: func() bool {
							return open.Get() && (query.Get() == "" || caretAtEnd.Get()) && canTabCommit()
						},
						Then: func(keyCx *core.Scope) core.Node {
							keyCx.OnKeyWith("right", core.KeyOptions{When: core.KeyAlways}, func() {
								if !composing {
									armedBlock.Set(false)
									tryCommitHighlighted()
								}
							})
							return nil
						},
					},
					core.Show{
						When: func() bool {
							return open.Get() && query.Get() == "" && (mode.Get() != paletteAll || len(blocks.Get()) > 0)
						},
						Then: func(keyCx *core.Scope) core.Node {
							keyCx.OnKeyWith("backspace", core.KeyOptions{When: core.KeyAlways, Repeat: true}, func() {
								if composing {
									return
								}
								if m := mode.GetUntracked(); m == palettePublicRooms {
									mode.Set(paletteRooms)
								} else if m != paletteAll {
									mode.Set(paletteAll)
								} else if cur := blocks.GetUntracked(); len(cur) > 0 {
									if armedBlock.GetUntracked() {
										blocks.Set(slices.Clone(cur[:len(cur)-1]))
										armedBlock.Set(false)
									} else {
										armedBlock.Set(true)
									}
								}
							})
							return nil
						},
					},
					command,
				}
			}),
			core.Show{
				When: hasFooterContent,
				Then: func(*core.Scope) core.Node {
					return a.paletteFooterBar(cx, blocks.Get, mode.Get, activatePrefix, canTabCommit, showMsgOrder, msgOrder, func() {
						closeDialog()
						a.openSettingsTab("general")
					})
				},
			},
		},
	})
}

// paletteContextBar renders committed context blocks (Space / Room / User) as
// structured Libadwaita blocks, followed by the active accent prefix block (#/@//).
func (a *App) paletteContextBar(
	cx *core.Scope,
	blocks func() []paletteBlock,
	mode func() paletteMode,
	armed func() bool,
	onRemove func(paletteBlock),
	onClearPrefix func(),
) core.Node {
	return core.Show{
		When: func() bool { return len(blocks()) > 0 || mode() != paletteAll },
		Then: func(barCx *core.Scope) core.Node {
			blockLabel := func(b paletteBlock) string {
				if b.kind == paletteBlockRoom && b.direct && b.label != "" {
					return locales.GlobalSearchRoomWith(cx, b.label)
				}
				return b.label
			}
			return core.View{
				Style: core.Style{
					Direction:  core.Row,
					AlignItems: core.AlignCenter,
					Gap:        uiPt(6),
					FlexShrink: core.NoShrink,
				},
				Children: []core.Node{
					core.Each(blocks, func(b paletteBlock) string { return b.key() }, func(itemCx *core.Scope, item func() paletteBlock, idxFn func() int) core.Node {
						isArmed := func() bool {
							if !armed() || mode() != paletteAll {
								return false
							}
							cur := blocks()
							return len(cur) > 0 && idxFn() == len(cur)-1
						}
						return core.View{
							TestID:  "global-search-block-" + item().key(),
							Tooltip: a.tooltipFunc(func() string { return blockLabel(item()) }),
							StyleFunc: func() core.Style {
								p := a.roles()
								bg := p.Fill
								bc := p.Hairline
								if isArmed() {
									bg = p.Selection
									bc = p.Accent
								}
								maxW := uiPt(core.Points(180))
								switch len(blocks()) {
								case 2:
									maxW = uiPt(135)
								default:
									if len(blocks()) >= 3 {
										maxW = uiPt(105)
									}
								}
								return core.Style{
									Height:       core.Pt(uiPt(32)),
									MaxWidth:     core.Pt(maxW),
									Padding:      core.Edges{Left: uiPt(6), Right: uiPt(5)},
									CornerRadius: uiPt(8),
									Direction:    core.Row,
									AlignItems:   core.AlignCenter,
									Gap:          uiPt(7),
									Background:   bg,
									BorderWidth:  1,
									BorderColor:  bc,
									FlexShrink:   core.NoShrink,
								}
							},
							Children: []core.Node{
								core.View{
									Style: core.Style{FlexShrink: core.NoShrink},
									Children: []core.Node{
										core.Func(func(avCx *core.Scope) core.Node {
											b := item()
											radius := uiPt(core.Points(999))
											if b.kind == paletteBlockSpace {
												radius = uiPt(5)
											}
											return a.adwAvatar(
												avCx,
												func() id.ContentURIString { return item().avatarMXC },
												func() string { return item().abbr },
												func() int { return item().colorIdx },
												uiPt(22), radius, uiPt(10),
											)
										}),
									},
								},
								core.Text{
									ContentFunc:   func() string { return blockLabel(item()) },
									MaxLines:      1,
									EllipsizeMode: core.EllipsizeTail,
									StyleFunc: func() core.Style {
										return core.Style{
											FlexShrink: core.Shrink(1),
											MinWidth:   core.Pt(0),
											FontSize:   uiPt(13.5),
											FontWeight: core.FontWeightSemibold,
											Color:      a.roles().Text,
										}
									},
								},
								core.View{
									NoFocus: true,
									OnPress: func(core.PressEvent) { onRemove(item()) },
									StyleFunc: func() core.Style {
										return core.Style{
											Width:          core.Pt(uiPt(22)),
											Height:         core.Pt(uiPt(22)),
											FlexShrink:     core.NoShrink,
											CornerRadius:   uiPt(5),
											AlignItems:     core.AlignCenter,
											JustifyContent: core.JustifyCenter,
											Cursor:         core.CursorPointer,
											Hover:          &core.Style{Background: a.roles().FillStrong},
										}
									},
									Children: []core.Node{
										core.Icon{
											SVG: lucide.X(),
											StyleFunc: func() core.Style {
												return core.Style{FontSize: uiPt(13), Color: a.roles().TextSecondary}
											},
										},
									},
								},
							},
						}
					}),
					core.Show{
						When: func() bool { return mode() != paletteAll },
						Then: func(prefCx *core.Scope) core.Node {
							return core.View{
								TestID:  "global-search-prefix-block",
								NoFocus: true,
								OnPress: func(core.PressEvent) { onClearPrefix() },
								StyleFunc: func() core.Style {
									p := a.roles()
									return core.Style{
										Height:         core.Pt(uiPt(32)),
										MinWidth:       core.Pt(uiPt(32)),
										Padding:        edgesXY(uiPt(10), 0),
										CornerRadius:   uiPt(8),
										Direction:      core.Row,
										AlignItems:     core.AlignCenter,
										JustifyContent: core.JustifyCenter,
										Gap:            uiPt(5),
										Background:     p.Accent,
										Cursor:         core.CursorPointer,
										FlexShrink:     core.NoShrink,
										Hover:          &core.Style{Opacity: core.Alpha(0.9)},
									}
								},
								Children: []core.Node{
									core.Text{
										ContentFunc: func() string {
											switch mode() {
											case palettePublicRooms:
												return "# " + locales.GlobalSearchPublicBadge(cx)
											default:
												return mode().prefix()
											}
										},
										MaxLines: 1,
										StyleFunc: func() core.Style {
											return core.Style{
												FontSize:   uiPt(14.5),
												FontWeight: core.FontWeightBold,
												Color:      a.roles().OnAccent,
											}
										},
									},
								},
							}
						},
					},
				},
			}
		},
	}
}

// paletteFooterBar shows remaining prefix hints (# rooms, @ users, / commands)
// on the left, or the public-directory settings tip when in public room search.
func (a *App) paletteFooterBar(
	cx *core.Scope,
	blocks func() []paletteBlock,
	mode func() paletteMode,
	activate func(paletteMode),
	canTabCommit func() bool,
	showMsgOrder func() bool,
	msgOrder *core.Signal[matrix.SearchOrder],
	openServerSettings func(),
) core.Node {
	hintBtn := func(testID, sym string, label func() string, target paletteMode) core.Node {
		return core.View{
			TestID:  testID,
			NoFocus: true,
			OnPress: func(core.PressEvent) { activate(target) },
			StyleFunc: func() core.Style {
				return core.Style{
					Height:       core.Pt(uiPt(28)),
					Direction:    core.Row,
					AlignItems:   core.AlignCenter,
					Gap:          uiPt(6),
					Padding:      edgesXY(uiPt(8), 0),
					CornerRadius: uiPt(7),
					Cursor:       core.CursorPointer,
					Hover:        &core.Style{Background: a.roles().Hover},
				}
			},
			Children: []core.Node{
				core.View{
					StyleFunc: func() core.Style {
						p := a.roles()
						return core.Style{
							MinWidth:       core.Pt(uiPt(22)),
							Height:         core.Pt(uiPt(22)),
							Padding:        edgesXY(uiPt(6), 0),
							CornerRadius:   uiPt(6),
							Background:     p.Fill,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
						}
					},
					Children: []core.Node{
						core.Text{
							Content: sym,
							StyleFunc: func() core.Style {
								return core.Style{FontSize: uiPt(13), FontWeight: core.FontWeightBold, Color: a.roles().TextSecondary}
							},
						},
					},
				},
				core.Text{
					ContentFunc: label,
					MaxLines:    1,
					StyleFunc: func() core.Style {
						return core.Style{FontSize: uiPt(13), Color: a.roles().TextSecondary}
					},
				},
			},
		}
	}

	return core.View{
		TestID: "global-search-footer",
		StyleFunc: func() core.Style {
			return core.Style{
				FlexShrink:     core.NoShrink,
				MinHeight:      core.Pt(uiPt(44)),
				Direction:      core.Row,
				Wrap:           core.Wrap,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifySpaceBetween,
				Gap:            uiPt(8),
				Padding:        edgesXY(uiPt(14), uiPt(8)),
				Borders:        core.Edges{Top: 1},
				BorderColor:    a.roles().Hairline,
			}
		},
		Children: []core.Node{
			core.Show{
				When: func() bool { return mode() == palettePublicRooms },
				Then: func(tipCx *core.Scope) core.Node {
					return core.View{
						TestID: "global-search-public-tip",
						Style: core.Style{
							Direction:  core.Row,
							AlignItems: core.AlignCenter,
							Gap:        uiPt(4),
						},
						Children: []core.Node{
							core.Text{
								ContentFunc: func() string { return locales.GlobalSearchTipServers(cx) },
								MaxLines:    1,
								StyleFunc: func() core.Style {
									return core.Style{FontSize: uiPt(13), Color: a.roles().TextMuted}
								},
							},
							core.View{
								TestID:  "global-search-manage-servers",
								NoFocus: true,
								OnPress: func(core.PressEvent) { openServerSettings() },
								StyleFunc: func() core.Style {
									return core.Style{
										Height:         core.Pt(uiPt(26)),
										Padding:        edgesXY(uiPt(6), 0),
										CornerRadius:   uiPt(6),
										AlignItems:     core.AlignCenter,
										JustifyContent: core.JustifyCenter,
										Cursor:         core.CursorPointer,
										Hover:          &core.Style{Background: a.roles().Hover},
									}
								},
								Children: []core.Node{
									core.Text{
										ContentFunc: func() string { return locales.GlobalSearchSettings(cx) },
										MaxLines:    1,
										StyleFunc: func() core.Style {
											return core.Style{FontSize: uiPt(13), FontWeight: core.FontWeightMedium, Color: a.roles().Accent}
										},
									},
								},
							},
						},
					}
				},
				Else: func(hintsCx *core.Scope) core.Node {
					return core.Group{
						core.View{
							Style: core.Style{
								Direction:  core.Row,
								AlignItems: core.AlignCenter,
								Gap:        uiPt(6),
							},
							Children: []core.Node{
								core.Show{
									When: func() bool {
										m := mode()
										return m != paletteRooms && m != paletteCommands && !blocksHaveKind(blocks(), paletteBlockRoom)
									},
									Then: func(*core.Scope) core.Node {
										return hintBtn("global-search-hint-rooms", "#", func() string { return locales.GlobalSearchScopeRooms(cx) }, paletteRooms)
									},
								},
								core.Show{
									When: func() bool {
										m := mode()
										return m != palettePeople && m != paletteCommands && !blocksHaveKind(blocks(), paletteBlockUser)
									},
									Then: func(*core.Scope) core.Node {
										return hintBtn("global-search-hint-users", "@", func() string { return locales.GlobalSearchScopePeople(cx) }, palettePeople)
									},
								},
								core.Show{
									When: func() bool { return mode() != paletteCommands },
									Then: func(*core.Scope) core.Node {
										return hintBtn("global-search-hint-commands", "/", func() string { return locales.GlobalSearchScopeCommands(cx) }, paletteCommands)
									},
								},
							},
						},
						core.View{
							Style: core.Style{
								Direction:  core.Row,
								Wrap:       core.Wrap,
								FlexShrink: core.Shrink(1),
								MinWidth:   core.Pt(0),
								AlignItems: core.AlignCenter,
								Gap:        uiPt(10),
							},
							Children: []core.Node{
								core.Show{
									When: func() bool { return !a.isMobileLayout() && canTabCommit() },
									Then: func(*core.Scope) core.Node {
										keycapIcon := func(svg func() *core.SVG) core.Node {
											return core.View{
												StyleFunc: func() core.Style {
													return core.Style{
														MinWidth:       core.Pt(uiPt(22)),
														Height:         core.Pt(uiPt(22)),
														Padding:        edgesXY(uiPt(5), 0),
														CornerRadius:   uiPt(6),
														Background:     a.roles().Fill,
														AlignItems:     core.AlignCenter,
														JustifyContent: core.JustifyCenter,
													}
												},
												Children: []core.Node{
													core.Icon{
														SVG: svg(),
														StyleFunc: func() core.Style {
															return core.Style{FontSize: uiPt(12.5), Color: a.roles().TextSecondary}
														},
													},
												},
											}
										}
										return core.View{
											TestID: "global-search-hint-tab",
											Style: core.Style{
												Direction:  core.Row,
												AlignItems: core.AlignCenter,
												Gap:        uiPt(5),
											},
											Children: []core.Node{
												keycapIcon(lucide.ArrowRightToLine),
												core.Text{
													ContentFunc: func() string { return locales.GlobalSearchHintOr(cx) },
													MaxLines:    1,
													StyleFunc: func() core.Style {
														return core.Style{FontSize: uiPt(12.5), Color: a.roles().TextMuted}
													},
												},
												keycapIcon(lucide.ArrowRight),
												core.Text{
													ContentFunc: func() string { return locales.GlobalSearchHintTabFilter(cx) },
													MaxLines:    1,
													StyleFunc: func() core.Style {
														return core.Style{FontSize: uiPt(12.5), Color: a.roles().TextMuted}
													},
												},
											},
										}
									},
								},
								core.Show{
									When: showMsgOrder,
									Then: func(*core.Scope) core.Node {
										newest := func() string { return locales.GlobalSearchSortNewest(cx) }
										relevant := func() string { return locales.GlobalSearchSortRelevant(cx) }
										is := func(o matrix.SearchOrder) func() bool { return func() bool { return msgOrder.Get() == o } }
										return a.paletteFooterSelect("global-search-sort",
											func() string { return locales.GlobalSearchSort(cx) },
											func() string {
												if msgOrder.Get() == matrix.SearchRelevance {
													return relevant()
												}
												return newest()
											},
											a.adwContextMenuRadioItemFunc(nil, newest, is(matrix.SearchNewest), func() { msgOrder.Set(matrix.SearchNewest) }),
											a.adwContextMenuRadioItemFunc(nil, relevant, is(matrix.SearchRelevance), func() { msgOrder.Set(matrix.SearchRelevance) }),
										)
									},
								},
								core.Show{
									When: func() bool { return mode() == paletteAll && publicRoomBlockID(blocks()) != "" },
									Then: func(*core.Scope) core.Node {
										roomID := func() id.RoomID { return publicRoomBlockID(blocks()) }
										onServer := func() bool { return a.publicRoomSearchOnServer(roomID()) }
										server := func() string { return locales.SettingsPublicRoomSearchServer(cx) }
										local := func() string { return locales.SettingsPublicRoomSearchLocal(cx) }
										return a.paletteFooterSelect("global-search-source",
											func() string { return locales.GlobalSearchSource(cx) },
											func() string {
												if onServer() {
													return server()
												}
												return local()
											},
											a.adwContextMenuRadioItemFunc(nil, server, onServer, func() { a.setPublicRoomSearchOverride(roomID(), true) }),
											a.adwContextMenuRadioItemFunc(nil, local, func() bool { return !onServer() }, func() { a.setPublicRoomSearchOverride(roomID(), false) }),
										)
									},
								},
							},
						},
					}
				},
			},
		},
	}
}

// paletteFooterSelect is a setting of the search in the footer: its label, and
// a dropdown of choices that shows the current one. testID names the setting,
// and testID-select its dropdown.
func (a *App) paletteFooterSelect(testID string, label, current func() string, choices ...core.Node) core.Node {
	trigger := core.View{
		NoFocus: true,
		StyleFunc: func() core.Style {
			p := a.roles()
			return core.Style{
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				Gap:          uiPt(4),
				Height:       core.Pt(uiPt(24)),
				Padding:      edgesXY(uiPt(8), 0),
				CornerRadius: uiPt(6),
				Background:   p.Fill,
				Cursor:       core.CursorPointer,
				Hover:        &core.Style{Background: p.Hover},
				Active:       &core.Style{Background: p.Active},
			}
		},
		Children: []core.Node{
			core.Text{
				ContentFunc: current,
				MaxLines:    1,
				StyleFunc: func() core.Style {
					return core.Style{
						FontSize:   uiPt(12.5),
						FontWeight: core.FontWeightMedium,
						Color:      a.roles().Text,
					}
				},
			},
			core.Icon{
				SVG: lucide.ChevronDown(),
				StyleFunc: func() core.Style {
					return core.Style{FontSize: uiPt(12), Color: a.roles().TextSecondary, FlexShrink: core.NoShrink}
				},
			},
		},
	}
	return core.View{
		TestID: testID,
		Style: core.Style{
			Direction:  core.Row,
			AlignItems: core.AlignCenter,
			Gap:        uiPt(6),
		},
		Children: []core.Node{
			core.Text{
				ContentFunc: label,
				MaxLines:    1,
				StyleFunc: func() core.Style {
					return core.Style{FontSize: uiPt(12.5), Color: a.roles().TextMuted}
				},
			},
			a.adwDropdownMenu(core.Style{}, core.AlignEnd, label, testID+"-select", trigger, choices...),
		},
	}
}

func paletteHeading(cx *core.Scope, s paletteSection) string {
	switch s {
	case paletteSectionRecent:
		return locales.GlobalSearchRecent(cx)
	case paletteSectionRooms:
		return locales.GlobalSearchScopeRooms(cx)
	case paletteSectionSpaces:
		return locales.GlobalSearchSpaces(cx)
	case paletteSectionJoined:
		return locales.GlobalSearchJoined(cx)
	case paletteSectionPublic:
		return locales.GlobalSearchPublic(cx)
	case paletteSectionPeople:
		return locales.GlobalSearchScopePeople(cx)
	case paletteSectionMessages:
		return locales.GlobalSearchScopeMessages(cx)
	case paletteSectionPartial:
		return locales.GlobalSearchPartialMatches(cx)
	case paletteSectionCommands:
		return locales.GlobalSearchScopeCommands(cx)
	case paletteSectionSettings:
		return locales.GlobalSearchSettings(cx)
	case paletteSectionFind:
		return ""
	}
	return ""
}

func (a *App) paletteItem(cx *core.Scope, r paletteRow) base.CommandItem {
	item := base.CommandItem{ID: r.id(), Group: paletteHeading(cx, r.section)}
	avatar := func(mxc id.ContentURIString, abbr string, color int, square bool) core.Node {
		radius := uiPt(core.Points(999))
		if square {
			radius = uiPt(8)
		}
		return core.Func(func(cx *core.Scope) core.Node {
			return a.adwAvatar(cx, func() id.ContentURIString { return mxc }, func() string { return abbr }, func() int { return color }, uiPt(32), radius, uiPt(13))
		})
	}
	join := func(parts ...string) string {
		return strings.Join(slices.DeleteFunc(parts, func(s string) bool { return s == "" }), " · ")
	}
	switch r.kind {
	case paletteRoomRow:
		item.Label = paletteRoomBlockLabel(cx, r.room)
		item.Description = forwardRoomSubtitle(r.room)
		if r.room.IsSpace {
			item.Description = join(locales.GlobalSearchSpace(cx), string(r.room.CanonicalAlias))
		} else if r.left {
			item.Description = join(locales.SidebarLeftRooms(cx), item.Description)
		}
		item.Leading = avatar(r.room.AvatarMXC, r.room.Abbr, r.room.ColorIndex, r.room.IsSpace)
	case palettePublicRow:
		d := r.public
		item.Label = publicRoomName(d)
		space := ""
		if d.IsSpace {
			space = locales.GlobalSearchSpace(cx)
		}
		item.Description = join(space, string(d.Alias), locales.MembersCount(cx, d.Members))
		item.Leading = avatar(d.AvatarMXC, state.AbbrFor(item.Label), state.ColorIndexFor(string(d.RoomID)), d.IsSpace)
	case paletteTargetRow:
		item.Label = r.target.room
		item.Description = locales.GlobalSearchRoomAddress(cx)
		item.Leading = avatar("", state.AbbrFor(r.target.room), state.ColorIndexFor(r.target.room), false)
		if p := r.preview; p != nil {
			item.Label = p.Name
			space := ""
			if p.IsSpace {
				space = locales.GlobalSearchSpace(cx)
			}
			item.Description = join(space, r.target.room, locales.MembersCount(cx, p.NumJoinedMembers))
			item.Leading = avatar(p.AvatarMXC, p.Abbr, p.ColorIndex, p.IsSpace)
		}
	case paletteUserRow:
		u := r.user
		item.Label, item.Description = string(u.UserID), r.address
		if u.DisplayName != "" {
			item.Label, item.Description = u.DisplayName, join(string(u.UserID), r.address)
		}
		item.Leading = avatar(u.AvatarMXC, state.AbbrFor(item.Label), state.ColorIndexFor(string(u.UserID)), false)
	case paletteHitRow:
		item.Label = r.hit.SenderName + ": " + r.hit.Body
	case paletteActionRow:
		item.Label = r.action.label
		item.Description = r.action.description
		item.Keywords = r.action.keywords
		item.Shortcut = r.action.shortcut
		if r.action.icon != nil {
			item.Icon = r.action.icon()
		}
		if c := r.action.checked; c != nil {
			item.Checked = *c
			item.Trailing = a.paletteCheck(*c)
		}
	case paletteMoreRow:
		item.Label = locales.GlobalSearchShowMore(cx)
		item.Icon = lucide.ChevronDown()
		if r.status.loading {
			item.Disabled = true
			item.Trailing = nsui.Spinner{
				Size:      uiPt(14),
				LineWidth: uiPt(2),
				Tint:      func() core.Color { return a.roles().TextMuted },
			}
		}
	case paletteStatusRow:
		item.Label = paletteStatusText(cx, r)
		item.Disabled = true
	}
	return item
}

func paletteStatusText(cx *core.Scope, r paletteRow) string {
	switch {
	case r.status.err != "":
		return r.status.err
	case r.status.loading:
		return locales.ModalLoading(cx)
	}
	switch r.section {
	case paletteSectionPublic:
		return locales.GlobalSearchNoPublic(cx)
	case paletteSectionPeople:
		return locales.GlobalSearchNoPeople(cx)
	}
	return locales.ModalNoMatchingMessages(cx)
}

func (a *App) paletteStatusContent(cx *core.Scope, r paletteRow) core.Node {
	var content core.Node
	if r.status.loading {
		content = nsui.Spinner{Size: uiPt(18), LineWidth: uiPt(2), Tint: func() core.Color { return a.roles().TextMuted }}
	} else {
		failed := r.status.err != ""
		text := paletteStatusText(cx, r)
		content = core.Text{
			Content:  text,
			MaxLines: 2,
			StyleFunc: func() core.Style {
				c := a.roles().TextMuted
				if failed {
					c = a.roles().Danger
				}
				return core.Style{FontSize: uiPt(13), Color: c, TextAlign: core.TextAlignCenter}
			},
		}
	}
	return core.View{
		Style:    core.Style{FlexGrow: 1, Height: core.Pt(uiPt(44)), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
		Children: []core.Node{content},
	}
}

func (a *App) paletteCheck(on bool) core.Node {
	return core.View{
		Style: core.Style{Width: core.Pt(uiPt(18)), Height: core.Pt(uiPt(18)), FlexShrink: core.NoShrink, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
		Children: []core.Node{
			core.Show{
				When: func() bool { return on },
				Then: func(*core.Scope) core.Node {
					return core.Icon{
						SVG: lucide.Check(),
						StyleFunc: func() core.Style {
							return core.Style{FontSize: uiPt(15), Color: a.roles().Text}
						},
					}
				},
			},
		},
	}
}

func (a *App) paletteRowContent(e base.CommandEntry) core.Node {
	var lead core.Node
	switch {
	case e.Leading != nil:
		lead = e.Leading
	case e.Icon != nil:
		icon := e.Icon
		lead = core.Icon{
			SVG: icon,
			StyleFunc: func() core.Style {
				return core.Style{FontSize: uiPt(16), Color: a.roles().TextSecondary}
			},
		}
	}
	text := []core.Node{
		core.Text{
			Content:       e.Label,
			MaxLines:      1,
			EllipsizeMode: core.EllipsizeTail,
			StyleFunc: func() core.Style {
				return core.Style{FontSize: uiPt(13.5), FontWeight: core.FontWeightMedium, Color: a.roles().Text}
			},
		},
	}
	if e.Description != "" {
		text = append(text, core.Text{
			Content:       e.Description,
			MaxLines:      1,
			EllipsizeMode: core.EllipsizeTail,
			StyleFunc: func() core.Style {
				return core.Style{FontSize: uiPt(12), Color: a.roles().TextMuted}
			},
		})
	}
	children := []core.Node{
		core.View{
			Style:    core.Style{Width: core.Pt(uiPt(32)), Height: core.Pt(uiPt(32)), FlexShrink: core.NoShrink, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
			Children: []core.Node{lead},
		},
		core.View{
			Style:    core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Gap: 1},
			Children: text,
		},
	}
	if e.Trailing != nil {
		children = append(children, e.Trailing)
	}
	if e.ShortcutLabel != "" {
		children = append(children, core.Text{
			Content:  e.ShortcutLabel,
			MaxLines: 1,
			StyleFunc: func() core.Style {
				return core.Style{FlexShrink: core.NoShrink, FontSize: uiPt(12), Color: a.roles().TextMuted}
			},
		})
	}
	return core.View{
		Style:    core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(10)},
		Children: children,
	}
}

// ownServerName returns the homeserver domain of the signed-in account.
func (a *App) ownServerName() string {
	return strings.TrimSpace(a.selfUserID().Homeserver())
}

// mergeDirectoryRooms lists first then the rooms of rest it lacks, preserving
// Joined and Via metadata when a duplicate appears later.
func mergeDirectoryRooms(first, rest []matrix.DirectoryRoom) []matrix.DirectoryRoom {
	if len(first) == 0 {
		return rest
	}
	out := make([]matrix.DirectoryRoom, len(first))
	copy(out, first)
	for _, r := range rest {
		idx := slices.IndexFunc(out, func(f matrix.DirectoryRoom) bool { return f.RoomID == r.RoomID })
		if idx < 0 {
			out = append(out, r)
			continue
		}
		if r.Joined {
			out[idx].Joined = true
		}
		if out[idx].Via == "" {
			out[idx].Via = r.Via
		}
	}
	return out
}

// mergeDirectoryUsers lists first then the users of rest it lacks.
func mergeDirectoryUsers(first, rest []matrix.DirectoryUser) []matrix.DirectoryUser {
	out := first
	for _, u := range rest {
		if !slices.ContainsFunc(first, func(f matrix.DirectoryUser) bool { return f.UserID == u.UserID }) {
			out = append(out, u)
		}
	}
	return out
}
