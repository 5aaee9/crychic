// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"slices"
	"strings"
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
	"crychic/internal/theme"
)

const globalSearchDebounce = 300 * time.Millisecond

// Prefix matches come first. Include the signed-in user even if the room's
// member list is incomplete.
func roomMembersMatching(st *state.Store, scope messageScope, query string, limit int) []matrix.DirectoryUser {
	q := strings.ToLower(query)
	if scope.filtered && len(scope.rooms) == 0 {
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
	if scope.filtered {
		for _, rid := range scope.rooms {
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

func (plan searchPlan) collectLocal(st *state.Store, scope messageScope, in *paletteInput) {
	if plan.members {
		in.local = roomMembersMatching(st, scope, plan.text, paletteJoinedLimit)
	}
	if !plan.rooms {
		return
	}
	visit := func(room *state.Room) {
		if room == nil || st.HiddenByUpgradeLocked(room) || room.IsSpace && (scope.filtered || plan.sender != "") {
			return
		}
		if plan.sender != "" && room.DMUserID != plan.sender && !slices.ContainsFunc(st.Members[room.ID], func(member state.Member) bool {
			return member.UserID == plan.sender
		}) {
			return
		}
		in.rooms = append(in.rooms, *room)
	}
	if scope.filtered {
		for _, rid := range scope.rooms {
			visit(st.Rooms[rid])
		}
	} else {
		for _, room := range st.Rooms {
			visit(room)
		}
	}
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

type paletteResults struct {
	items []base.CommandItem
	byID  map[string]*paletteRow
}

func (a *App) bindGlobalSearchShortcuts(cx *core.Scope) {
	for _, b := range []struct {
		key  string
		mode paletteMode
	}{
		{"mod+k", paletteAll},
		{"mod+p", paletteAll},
		{"mod+shift+p", paletteCommands},
	} {
		cx.OnKeyWith(b.key, core.KeyOptions{When: core.KeyAlways}, func() {
			a.openGlobalSearchIn(b.mode)
		})
	}
	cx.OnKeyWith("mod+f", core.KeyOptions{When: core.KeyAlways}, func() {
		a.openRoomMessageSearch(a.selectedRoom.GetUntracked())
	})
}

func (a *App) globalSearchDialog(cx *core.Scope, onClosed func()) core.Node {
	open := a.globalSearchOpen
	blocks := a.globalSearchBlocks
	mode := a.globalSearchMode
	query := a.globalSearchQuery

	highlightedID := core.NewSignal(cx, "")
	armedBlock := core.NewSignal(cx, false)
	caretAtEnd := core.NewSignal(cx, true)
	composing := false

	plan := core.NewMemoFunc(cx, func() searchPlan {
		if !open.Get() {
			return searchPlan{}
		}
		return paletteInput{mode: mode.Get(), blocks: blocks.Get(), text: query.Get()}.plan()
	}, nil)
	dirPage := core.NewSignalFunc(cx, matrix.DirectoryPage{}, nil)
	dirLoading := core.NewSignal(cx, false)
	dirErr := core.NewSignal(cx, "")

	peopleRes := core.NewSignalFunc[[]matrix.DirectoryUser](cx, nil, nil)
	peopleLoading := core.NewSignal(cx, false)
	peopleErr := core.NewSignal(cx, "")
	threePID := a.paletteThreePIDLookup(cx, plan.Get)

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

	scope := core.NewMemoFunc(cx, func() messageScope {
		p := plan.Get()
		if !p.rooms && !p.members && !p.messages {
			return messageScope{}
		}
		if p.space != "" && p.room == "" {
			a.observeRoomList()
		}
		return p.scope(a.store)
	}, messageScope.equal)

	// The order of the messages found starts as newest first each time the
	// palette opens.
	msgOrder := core.NewSignal(cx, matrix.SearchNewest)
	cx.Effect(func() {
		if !open.Get() {
			cx.Untrack(func() { msgOrder.Set(matrix.SearchNewest) })
		}
	})
	messages := a.newMessageSearch(cx, plan.Get, scope.Get, msgOrder.Get)

	loadPublic := func(text string, servers []string, previous matrix.DirectoryPage) {
		svc := a.matrix
		dirLoading.Set(true)
		dirErr.Set("")
		delay := globalSearchDebounce
		if previous.NextBatch != "" || text == "" {
			delay = 0
		}
		dirFetch.start(delay, func(ctx context.Context, post func(func())) {
			page, err := svc.SearchDirectoryPage(ctx, text, servers, matrix.DirectoryNetworkFilter{}, previous)
			post(func() {
				dirLoading.Set(false)
				if err != nil {
					dirErr.Set(locales.GlobalSearchPublicFailed(cx, a.inlineMatrixError(locales.For(cx), err)))
					return
				}
				dirPage.Set(page)
			})
		})
	}

	servers := core.NewMemoFunc(cx, func() []string {
		if !plan.Get().public {
			return nil
		}
		return a.accountSnapshot.Get().DirectoryServers
	}, slices.Equal[[]string])
	cx.Effect(func() {
		p := plan.Get()
		configured := servers.Get()
		cx.Untrack(func() {
			if p.public && a.matrix != nil {
				loadPublic(p.text, configured, matrix.DirectoryPage{})
				return
			}
			dirFetch.start(0, nil)
			dirLoading.Set(false)
			dirErr.Set("")
			dirPage.Set(matrix.DirectoryPage{})
		})
	})

	cx.Effect(func() {
		p := plan.Get()
		cx.Untrack(func() {
			svc := a.matrix
			if !p.people || svc == nil {
				peopleFetch.start(0, nil)
				peopleLoading.Set(false)
				peopleErr.Set("")
				peopleRes.Set(nil)
				return
			}
			peopleLoading.Set(true)
			peopleErr.Set("")
			peopleFetch.start(globalSearchDebounce, func(ctx context.Context, post func(func())) {
				users, err := svc.SearchDirectoryUsers(ctx, p.text)
				post(func() {
					peopleLoading.Set(false)
					if err != nil {
						peopleErr.Set(locales.GlobalSearchPeopleFailed(cx, a.inlineMatrixError(locales.For(cx), err)))
						return
					}
					peopleRes.Set(users)
				})
			})
		})
	})

	cx.Effect(func() {
		target := plan.Get().target
		cx.Untrack(func() {
			targetPreview.Set(nil)
			targetUser.Set(nil)
			svc := a.matrix
			if target == nil || svc == nil {
				targetFetch.start(0, nil)
				return
			}
			targetFetch.start(globalSearchDebounce, func(ctx context.Context, post func(func())) {
				if target.user != "" {
					if user, err := svc.LookupUser(ctx, target.user); err == nil {
						post(func() { targetUser.Set(&user) })
					}
				} else if preview, err := svc.GetRoomSummary(ctx, target.room, target.via); err == nil {
					post(func() { targetPreview.Set(preview) })
				}
			})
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

	removeBlock := func(target paletteBlock) {
		cur := blocks.GetUntracked()
		next := slices.DeleteFunc(slices.Clone(cur), func(b paletteBlock) bool { return b.key() == target.key() })
		blocks.Set(next)
		armedBlock.Set(false)
		commandRef.Focus()
	}

	activatePrefix := func(m paletteMode) {
		if !plan.Get().allowsPrefix(m) {
			return
		}
		mode.Set(m)
		query.Set("")
		commandRef.Focus()
	}

	local := core.NewMemoFunc(cx, func() paletteInput {
		p := plan.Get()
		var in paletteInput
		if p.rooms || p.members {
			a.observeRoomList()
			a.observeMembers()
			a.observeAccountState()
			sc := scope.Get()
			a.store.WithRLock(func(st *state.Store) { p.collectLocal(st, sc, &in) })
		}
		return in
	}, nil)

	results := core.NewMemoFunc(cx, func() paletteResults {
		if !open.Get() {
			return paletteResults{}
		}
		p := plan.Get()
		in := local.Get()
		if p.commands {
			// Guest and read-only checks in the command builders read the
			// global revision. Follow the command inputs instead of every sync.
			_ = a.accountRev.Get()
			if len(p.blocks) == 0 {
				_ = a.selectedRoom.Get()
				_ = a.notifyPermission.Get()
				_ = a.notifyPrefs.Get()
			}
			_ = locales.For(cx)
			commands := core.Untracked(cx, func() []paletteAction {
				return a.paletteCommandsFor(cx, p.blocks, func() {
					mode.Set(paletteAll)
					query.Set("")
				})
			})
			in.commands = matchPaletteActions(commands, p.text)
		}
		if p.settings {
			in.settings = matchPaletteActions(a.paletteSettings(cx), p.text)
		}
		if p.offerDirectory {
			in.publicAct = &paletteAction{
				id:       "public-rooms",
				label:    locales.GlobalSearchPublicRoomsAction(cx),
				icon:     lucide.Search,
				keepOpen: true,
				run: func() {
					mode.Set(palettePublicRooms)
					commandRef.Focus()
				},
			}
		}
		if p.target != nil {
			in.preview, in.targetUser = targetPreview.Get(), targetUser.Get()
		}
		if p.people {
			in.found = peopleRes.Get()
			in.people = paletteStatus{loading: peopleLoading.Get(), err: peopleErr.Get()}
			in.threePID = a.threePIDRows(cx, threePID())
		}
		if p.public {
			page := dirPage.Get()
			in.public, in.publicNext = page.Rooms, page.NextBatch != ""
			in.directory = paletteStatus{loading: dirLoading.Get(), err: dirErr.Get()}
		}
		if p.messages {
			in.hits, in.hitsNext = messages.hits.Get(), messages.next.Get() != ""
			in.messages = paletteStatus{loading: messages.loading.Get(), err: messages.errText.Get()}
		}
		rows := p.rows(in)
		items := make([]base.CommandItem, len(rows))
		byID := make(map[string]*paletteRow, len(rows))
		for i := range rows {
			items[i] = a.paletteItem(cx, rows[i])
			byID[items[i].ID] = &rows[i]
		}
		return paletteResults{items: items, byID: byID}
	}, nil)

	highlightedBlock := core.NewMemo(cx, func() *paletteBlock {
		return plan.Get().commitTarget(results.Get().byID[highlightedID.Get()])
	})
	canTabCommit := func() bool { return highlightedBlock.Get() != nil }
	tryCommitHighlighted := func() {
		if composing {
			return
		}
		armedBlock.Set(false)
		block := highlightedBlock.Get()
		if block == nil {
			return
		}
		blocks.Set(append(slices.Clone(blocks.GetUntracked()), *block))
		if m := mode.GetUntracked(); m == paletteRooms || m == palettePeople {
			mode.Set(paletteAll)
		}
		query.Set("")
		commandRef.Focus()
	}

	onSelect := func(itemID string) {
		r := results.Get().byID[itemID]
		if r == nil {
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
			ctxRoom := plan.Get().room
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
				if page := dirPage.GetUntracked(); page.NextBatch != "" && !dirLoading.GetUntracked() && a.matrix != nil {
					loadPublic(plan.Get().text, servers.Get(), page)
				}
			} else {
				messages.more()
			}
		}
	}

	editQuery := func(q string) {
		armedBlock.Set(false)
		for _, prefix := range []paletteMode{paletteRooms, palettePeople, paletteCommands} {
			if q == prefix.prefix() && plan.Get().allowsPrefix(prefix) {
				mode.Set(prefix)
				query.Set("")
				return
			}
		}
		query.Set(q)
	}

	command := base.Command{
		Items:    func() []base.CommandItem { return results.Get().items },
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
			p := plan.Get()
			switch p.mode {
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
			switch {
			case p.room != "" && p.sender != "":
				return locales.GlobalSearchMessagesPlaceholder(cx)
			case p.room != "":
				return locales.GlobalSearchRoomPlaceholder(cx)
			case p.sender != "":
				return locales.GlobalSearchUserPlaceholder(cx)
			case p.space != "":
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
				BorderColor: theme.ColorHairline,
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
						SVG:   lucide.Search(),
						Style: core.Style{FontSize: uiPt(17), Color: theme.ColorTextMuted, FlexShrink: core.NoShrink},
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
			in.Style = core.Style{
				FlexGrow:         1,
				FlexShrink:       core.Shrink(1),
				MinWidth:         core.Pt(uiPt(80)),
				Padding:          core.All(0),
				BorderWidth:      0,
				Background:       core.Transparent,
				FontSize:         uiPt(15),
				Color:            theme.ColorText,
				PlaceholderColor: theme.ColorTextMuted,
				CaretColor:       theme.ColorAccent,
				SelectionColor:   theme.ColorSelection,
			}
			return in
		},
		ListStyle: core.Style{FlexGrow: 1, Padding: core.Edges{Left: uiPt(8), Top: uiPt(4), Right: uiPt(8), Bottom: uiPt(8)}},
		ItemStyle: core.Style{
			Direction:    core.Row,
			AlignItems:   core.AlignCenter,
			Padding:      edgesXY(uiPt(8), uiPt(6)),
			CornerRadius: uiPt(8),
			Cursor:       core.CursorPointer,
			Focus:        &core.Style{Background: theme.ColorActive},
			Disabled:     &core.Style{Cursor: core.CursorDefault},
		},
		GroupStyle: core.Style{Padding: core.Edges{Left: uiPt(8), Top: uiPt(10), Right: uiPt(8), Bottom: uiPt(4)}},
		RenderGroup: func(g base.CommandGroup) core.Node {
			return core.Text{
				Content:  g.Heading,
				MaxLines: 1,
				Style:    core.Style{FontSize: uiPt(12), FontWeight: core.FontWeightBold, Color: theme.ColorTextMuted},
			}
		},
		RenderItem: func(e base.CommandEntry) core.Node {
			if row := results.Get().byID[e.ID]; row != nil {
				switch row.kind {
				case paletteStatusRow:
					return a.paletteStatusContent(e.Label, row.status)
				case paletteHitRow:
					return core.Func(func(cx *core.Scope) core.Node {
						return a.searchHitRow(cx, func() state.SearchHit { return row.hit }, func() bool { return len(scope.Get().rooms) != 1 })
					})
				}
			}
			if e.Leading == nil {
				return nsui.CommandRow(cx, e)
			}
			// CommandRow reserves only 20pt for Leading. Keep the 32pt avatar outside it.
			avatar := e.Leading
			e.Leading = nil
			return core.View{
				Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(10), FlexGrow: 1, MinWidth: core.Pt(0)},
				Children: []core.Node{avatar, nsui.CommandRow(cx, e)},
			}
		},
		Empty: core.View{
			Style: core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Padding: core.All(uiPt(24))},
			Children: []core.Node{
				core.Text{
					ContentFunc: func() string { return locales.GlobalSearchNoResults(cx) },
					Style:       core.Style{FontSize: uiPt(13), Color: theme.ColorTextMuted},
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
			if p := plan.Get(); p.room != "" && p.room == rid && p.mode == paletteAll {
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
	return a.adwPopup(cx, adwPopupSpec{
		Open: open.Get,
		OnOpenChange: func(isOpen bool, _ base.Reason) {
			if !isOpen {
				closeDialog()
			}
		},
		OnClosed:         onClosed,
		LabelFunc:        func() string { return locales.GlobalSearchTitle(cx) },
		Width:            uiPt(620),
		Height:           uiPt(520),
		Immersive:        true,
		CustomMobileBack: true,
		MobileFullScreen: true,
		Body: []core.Node{
			core.Func(func(modalCx *core.Scope) core.Node {
				bindPaletteKeys(modalCx)
				modalCx.OnKeyWith("tab", core.KeyOptions{When: core.KeyAlways}, tryCommitHighlighted)
				return core.Group{
					core.Show{
						When: func() bool {
							return open.Get() && (query.Get() == "" || caretAtEnd.Get()) && canTabCommit()
						},
						Then: func(keyCx *core.Scope) core.Node {
							keyCx.OnKeyWith("right", core.KeyOptions{When: core.KeyAlways}, tryCommitHighlighted)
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
				When: func() bool { return open.Get() && plan.Get().mode != paletteCommands },
				Then: func(*core.Scope) core.Node {
					return a.paletteFooterBar(cx, plan.Get, activatePrefix, canTabCommit, msgOrder, func() {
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
								bg := theme.ColorFill
								bc := theme.ColorHairline
								if isArmed() {
									bg = theme.ColorSelection
									bc = theme.ColorAccent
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
									Style: core.Style{
										FlexShrink: core.Shrink(1),
										MinWidth:   core.Pt(0),
										FontSize:   uiPt(13.5),
										FontWeight: core.FontWeightSemibold,
										Color:      theme.ColorText,
									},
								},
								core.View{
									NoFocus: true,
									OnPress: func(core.PressEvent) { onRemove(item()) },
									Style: core.Style{
										Width:          core.Pt(uiPt(22)),
										Height:         core.Pt(uiPt(22)),
										FlexShrink:     core.NoShrink,
										CornerRadius:   uiPt(5),
										AlignItems:     core.AlignCenter,
										JustifyContent: core.JustifyCenter,
										Cursor:         core.CursorPointer,
										Hover:          &core.Style{Background: theme.ColorFillStrong},
									},
									Children: []core.Node{
										core.Icon{
											SVG:   lucide.X(),
											Style: core.Style{FontSize: uiPt(13), Color: theme.ColorTextSecondary},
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
								Style: core.Style{
									Height:         core.Pt(uiPt(32)),
									MinWidth:       core.Pt(uiPt(32)),
									Padding:        edgesXY(uiPt(10), 0),
									CornerRadius:   uiPt(8),
									Direction:      core.Row,
									AlignItems:     core.AlignCenter,
									JustifyContent: core.JustifyCenter,
									Gap:            uiPt(5),
									Background:     theme.ColorAccent,
									Cursor:         core.CursorPointer,
									FlexShrink:     core.NoShrink,
									Hover:          &core.Style{Opacity: core.Alpha(0.9)},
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
										Style: core.Style{
											FontSize:   uiPt(14.5),
											FontWeight: core.FontWeightBold,
											Color:      theme.ColorOnAccent,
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
	plan func() searchPlan,
	activate func(paletteMode),
	canTabCommit func() bool,
	msgOrder *core.Signal[matrix.SearchOrder],
	openServerSettings func(),
) core.Node {
	hintBtn := func(testID string, label func() string, target paletteMode) core.Node {
		return core.View{
			TestID:  testID,
			NoFocus: true,
			OnPress: func(core.PressEvent) { activate(target) },
			Style: core.Style{
				Height:       core.Pt(uiPt(28)),
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				Gap:          uiPt(6),
				Padding:      edgesXY(uiPt(8), 0),
				CornerRadius: uiPt(7),
				Cursor:       core.CursorPointer,
				Hover:        &core.Style{Background: theme.ColorHover},
			},
			Children: []core.Node{
				core.View{
					Style: core.Style{
						MinWidth:       core.Pt(uiPt(22)),
						Height:         core.Pt(uiPt(22)),
						Padding:        edgesXY(uiPt(6), 0),
						CornerRadius:   uiPt(6),
						Background:     theme.ColorFill,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
					},
					Children: []core.Node{
						core.Text{
							Content: target.prefix(),
							Style:   core.Style{FontSize: uiPt(13), FontWeight: core.FontWeightBold, Color: theme.ColorTextSecondary},
						},
					},
				},
				core.Text{
					ContentFunc: label,
					MaxLines:    1,
					Style:       core.Style{FontSize: uiPt(13), Color: theme.ColorTextSecondary},
				},
			},
		}
	}

	return core.View{
		TestID: "global-search-footer",
		Style: core.Style{
			FlexShrink:     core.NoShrink,
			MinHeight:      core.Pt(uiPt(44)),
			Direction:      core.Row,
			Wrap:           core.Wrap,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifySpaceBetween,
			Gap:            uiPt(8),
			Padding:        edgesXY(uiPt(14), uiPt(8)),
			Borders:        core.Edges{Top: 1},
			BorderColor:    theme.ColorHairline,
		},
		Children: []core.Node{
			core.Show{
				When: func() bool { return plan().public },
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
								Style:       core.Style{FontSize: uiPt(13), Color: theme.ColorTextMuted},
							},
							core.View{
								TestID:  "global-search-manage-servers",
								NoFocus: true,
								OnPress: func(core.PressEvent) { openServerSettings() },
								Style: core.Style{
									Height:         core.Pt(uiPt(26)),
									Padding:        edgesXY(uiPt(6), 0),
									CornerRadius:   uiPt(6),
									AlignItems:     core.AlignCenter,
									JustifyContent: core.JustifyCenter,
									Cursor:         core.CursorPointer,
									Hover:          &core.Style{Background: theme.ColorHover},
								},
								Children: []core.Node{
									core.Text{
										ContentFunc: func() string { return locales.GlobalSearchSettings(cx) },
										MaxLines:    1,
										Style:       core.Style{FontSize: uiPt(13), FontWeight: core.FontWeightMedium, Color: theme.ColorAccent},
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
									When: func() bool { return plan().allowsPrefix(paletteRooms) },
									Then: func(*core.Scope) core.Node {
										return hintBtn("global-search-hint-rooms", func() string { return locales.GlobalSearchScopeRooms(cx) }, paletteRooms)
									},
								},
								core.Show{
									When: func() bool { return plan().allowsPrefix(palettePeople) },
									Then: func(*core.Scope) core.Node {
										return hintBtn("global-search-hint-users", func() string { return locales.GlobalSearchScopePeople(cx) }, palettePeople)
									},
								},
								core.Show{
									When: func() bool { return plan().allowsPrefix(paletteCommands) },
									Then: func(*core.Scope) core.Node {
										return hintBtn("global-search-hint-commands", func() string { return locales.GlobalSearchScopeCommands(cx) }, paletteCommands)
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
												Style: core.Style{
													MinWidth:       core.Pt(uiPt(22)),
													Height:         core.Pt(uiPt(22)),
													Padding:        edgesXY(uiPt(5), 0),
													CornerRadius:   uiPt(6),
													Background:     theme.ColorFill,
													AlignItems:     core.AlignCenter,
													JustifyContent: core.JustifyCenter,
												},
												Children: []core.Node{
													core.Icon{
														SVG:   svg(),
														Style: core.Style{FontSize: uiPt(12.5), Color: theme.ColorTextSecondary},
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
													Style:       core.Style{FontSize: uiPt(12.5), Color: theme.ColorTextMuted},
												},
												keycapIcon(lucide.ArrowRight),
												core.Text{
													ContentFunc: func() string { return locales.GlobalSearchHintTabFilter(cx) },
													MaxLines:    1,
													Style:       core.Style{FontSize: uiPt(12.5), Color: theme.ColorTextMuted},
												},
											},
										}
									},
								},
								core.Show{
									When: func() bool { return plan().orderedMessages() },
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
									When: func() bool { return plan().publicRoom != "" },
									Then: func(*core.Scope) core.Node {
										roomID := func() id.RoomID { return plan().publicRoom }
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
		Style: core.Style{
			Direction:    core.Row,
			AlignItems:   core.AlignCenter,
			Gap:          uiPt(4),
			Height:       core.Pt(uiPt(24)),
			Padding:      edgesXY(uiPt(8), 0),
			CornerRadius: uiPt(6),
			Background:   theme.ColorFill,
			Cursor:       core.CursorPointer,
			Hover:        &core.Style{Background: theme.ColorHover},
			Active:       &core.Style{Background: theme.ColorActive},
		},
		Children: []core.Node{
			core.Text{
				ContentFunc: current,
				MaxLines:    1,
				Style: core.Style{
					FontSize:   uiPt(12.5),
					FontWeight: core.FontWeightMedium,
					Color:      theme.ColorText,
				},
			},
			core.Icon{
				SVG:   lucide.ChevronDown(),
				Style: core.Style{FontSize: uiPt(12), Color: theme.ColorTextSecondary, FlexShrink: core.NoShrink},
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
				Style:       core.Style{FontSize: uiPt(12.5), Color: theme.ColorTextMuted},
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

func (a *App) paletteStatusContent(label string, status paletteStatus) core.Node {
	var content core.Node
	if status.loading {
		content = nsui.Spinner{Size: uiPt(18), LineWidth: uiPt(2), Tint: func() core.Color { return a.roles().TextMuted }}
	} else {
		color := theme.ColorTextMuted
		if status.err != "" {
			color = theme.ColorDanger
		}
		content = core.Text{
			Content:  label,
			MaxLines: 2,
			Style:    core.Style{FontSize: uiPt(13), Color: color, TextAlign: core.TextAlignCenter},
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
						SVG:   lucide.Check(),
						Style: core.Style{FontSize: uiPt(15), Color: theme.ColorText},
					}
				},
			},
		},
	}
}

// ownServerName returns the homeserver domain of the signed-in account.
func (a *App) ownServerName() string {
	return strings.TrimSpace(a.selfUserID().Homeserver())
}
