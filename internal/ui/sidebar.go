// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"cmp"
	"fmt"
	"slices"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/base/dragdrop"
	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/mobile"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"github.com/nsgo-dev/nsgo/updater"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/state"
	"crychic/internal/theme"
)

func (a *App) sidebarMatrixSpace() bool {
	sid := a.selectedSpace.Get()
	return sid != "" && sid != state.SpaceIDHome && sid != state.SpaceIDDMs
}

func (a *App) roomSidebar(cx *core.Scope) core.Node {
	spaceName := func() string {
		sid := a.selectedSpace.Get()
		space := readRoomList(a, func(st *state.Store) state.Space {
			for _, sp := range st.Spaces {
				if sp.ID == sid {
					return sp
				}
			}
			// The selected space can become a sub-space and leave the rail while selected.
			if r := st.Rooms[sid]; r != nil && r.IsSpace {
				return state.Space{ID: sid, Kind: state.SpaceMatrix, Name: r.Name}
			}
			return state.Space{Kind: state.SpaceHome}
		})
		return a.spaceDisplayName(cx, space)
	}

	cx.Effect(func() {
		if a.sidebarMatrixSpace() && a.matrix != nil && !a.unjoinedCollapsed.Get() {
			a.matrix.EnsureSpaceHierarchy(a.selectedSpace.Get())
		}
	})

	showRailToggle := func() bool {
		return !a.sidebarMatrixSpace() || a.isSpaceRailCollapsed()
	}

	titleStyle := navigationTitleStyle(cx)
	actions := core.Style{Direction: core.Row, Gap: uiPt(2)}
	if touchInput(cx) {
		actions.AlignItems = core.AlignCenter
		actions.Wrap = core.Wrap
		actions.MaxWidth = core.Pct(100)
	}

	return core.View{
		StyleFunc: func() core.Style {
			return core.Style{
				FlexGrow:   1,
				MinWidth:   core.Pt(0),
				Direction:  core.Column,
				PaddingEnv: core.EnvEdges{Top: core.EnvSafeArea, Right: a.leftPaneRight()},
			}
		},
		Children: []core.Node{
			// AdwHeaderBar for Space
			core.View{
				TestID:  "sidebar-header",
				Desktop: windowDragHandle(cx),
				StyleFunc: func() core.Style {
					padLeft := uiPt(core.Points(14))
					if showRailToggle() {
						padLeft = uiPt(8)
					}
					style := core.Style{
						Margin:         a.sidebarTitleInset(cx),
						Direction:      core.Row,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifySpaceBetween,
						Padding:        core.Edges{Left: padLeft, Right: uiPt(8)},
						Gap:            uiPt(6),
						Borders:        core.Edges{Bottom: 1},
						BorderColor:    theme.ColorHairline,
						Position:       core.Relative,
					}
					if touchInput(cx) {
						style.MinHeight = core.Pt(uiPt(headerBarHeight))
						style.Wrap = core.Wrap
						style.AlignContent = core.AlignCenter
					} else {
						style.Height = core.Pt(uiPt(headerBarHeight))
					}
					return style
				},
				Children: []core.Node{
					core.Show{
						When: showRailToggle,
						Then: func(cx *core.Scope) core.Node {
							return withTestID(
								a.adwIconButtonFunc(
									cx,
									lucide.PanelLeft,
									func() string {
										if a.isSpaceRailCollapsed() {
											return locales.SidebarShowSpaces(cx)
										}
										return locales.SidebarHideSpaces(cx)
									},
									a.isSpaceRailCollapsed,
									a.toggleSpaceRailCollapsed,
								),
								"sidebar-toggle-rail",
							)
						},
					},
					core.View{
						StyleFunc: func() core.Style {
							style := core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Direction: core.Column}
							if touchInput(cx) {
								// Reserve an ellipsis before wrapping the actions to another line.
								style.FlexBasis = core.Pt(0)
								style.MinWidth = core.Pt(titleStyle.FontSize * core.Points(cx.Env().FontScale()))
							}
							return style
						},
						Children: []core.Node{
							core.Text{
								ContentFunc:           spaceName,
								MaxLines:              1,
								EllipsizeMode:         core.EllipsizeTail,
								MaxFontSizeMultiplier: flexibleChromeMaxFontScale(cx),
								Style:                 titleStyle,
							},
							// Single-pane layouts hide the chat pane that shows
							// room list loading, so the header reports it.
							core.Show{
								When: func() bool { return a.isSinglePane() && a.roomListLoading() },
								Then: func(cx *core.Scope) core.Node {
									return core.Text{
										ContentFunc: func() string {
											if count := a.roomListProgressCount(cx); count != "" {
												return locales.RoomListSyncing(cx) + " " + count
											}
											return locales.RoomListSyncing(cx)
										},
										MaxLines: 1,
										Style:    core.Style{FontSize: uiPt(11.5), Color: theme.ColorTextSecondary},
									}
								},
							},
						},
					},
					core.View{
						Style: actions,
						Children: []core.Node{
							a.sidebarAddButton(cx),
							withTestID(
								a.adwIconButtonFunc(cx, lucide.Search, func() string { return locales.SidebarSearch(cx) }, nil, a.openGlobalSearch),
								"sidebar-search",
							),
							a.sidebarViewMenu(cx),
							core.Show{
								When: a.sidebarMatrixSpace,
								Then: func(cx *core.Scope) core.Node {
									return a.adwIconButtonFunc(cx, lucide.EllipsisVertical, func() string { return locales.SpaceDetailsTooltip(cx) }, nil, func() {
										a.openDetails(cx, a.selectedSpace.Get())
									})
								},
							},
						},
					},
					a.roomListSyncLine(cx),
				},
			},

			a.sidebarFilterPillRow(cx),
			a.sidebarList(cx),
		},
	}
}

type sidebarRowKind uint8

const (
	sidebarRoom sidebarRowKind = iota + 1
	sidebarInviteHeader
	sidebarInvite
	sidebarInviteSummary
	sidebarTagHeader
	sidebarRoomsHeader
	sidebarHomeDivider
	sidebarSubSpaceHeader
	sidebarUnjoinedSubSpaceHeader
	sidebarUnjoinedHeader
	sidebarUnjoinedRoom
	sidebarUnjoinedSpace
	sidebarUnjoinedParent
	sidebarUnjoinedLoading
	sidebarUnjoinedEmpty
	sidebarLowPriorityHeader
	sidebarLeftHeader
	sidebarLeftRoom
	sidebarLeftSpace
)

type sidebarRowKey struct {
	kind   sidebarRowKind
	group  string
	roomID id.RoomID
}

// The store already copies the rooms under its lock. Keep those snapshots
// shared even when a room appears under several tags or sub-spaces.
type sidebarRow struct {
	kind     sidebarRowKind
	group    string
	room     *state.Room
	invite   *state.Invite
	unjoined *state.SpaceChildRoom
	left     *state.LeftRoom
	// depth indents a Not Joined row below its sub-space.
	depth int
}

func (row sidebarRow) key() sidebarRowKey {
	key := sidebarRowKey{kind: row.kind, group: row.group}
	switch {
	case row.room != nil:
		key.roomID = row.room.ID
	case row.invite != nil:
		key.roomID = row.invite.RoomID
	case row.unjoined != nil:
		key.roomID = row.unjoined.ID
	case row.left != nil:
		key.roomID = row.left.ID
	}
	return key
}

func (a *App) sidebarRows(groups state.RoomGroups, invites []state.Invite, left []state.LeftRoom) []sidebarRow {
	rows := make([]sidebarRow, 0, len(groups.Rooms)+len(groups.ServerNotices)+len(groups.Favourites))
	add := func(kind sidebarRowKind) { rows = append(rows, sidebarRow{kind: kind}) }
	addRooms := func(group string, rooms []*state.Room) {
		for _, room := range rooms {
			rows = append(rows, sidebarRow{kind: sidebarRoom, group: group, room: room})
		}
	}
	switch {
	case len(invites) > 2:
		add(sidebarInviteSummary)
	case len(invites) > 0:
		add(sidebarInviteHeader)
		if !a.inviteCollapsed.Get() {
			for i := range invites {
				rows = append(rows, sidebarRow{kind: sidebarInvite, invite: &invites[i]})
			}
		}
	}
	addRooms("notices", groups.ServerNotices)
	addRooms("favourites", groups.Favourites)
	for _, group := range groups.Tags {
		tag := string(group.Tag)
		rows = append(rows, sidebarRow{kind: sidebarTagHeader, group: tag})
		if !slices.Contains(a.collapsedTags.Get(), tag) {
			addRooms("tag:"+tag, group.Rooms)
		}
	}
	if a.selectedSpace.Get() == state.SpaceIDHome {
		if len(rows) > 0 && len(groups.Rooms) > 0 {
			add(sidebarHomeDivider)
		}
		addRooms("rooms", groups.Rooms)
	} else if len(groups.Rooms) > 0 || len(groups.SubSpaces) == 0 {
		add(sidebarRoomsHeader)
		if !a.roomCollapsed.Get() {
			addRooms("rooms", groups.Rooms)
		}
	}
	for i := range groups.SubSpaces {
		group := &groups.SubSpaces[i]
		if group.Unjoined != nil {
			rows = append(rows, sidebarRow{kind: sidebarUnjoinedSubSpaceHeader, room: &group.Space, unjoined: group.Unjoined})
		} else {
			rows = append(rows, sidebarRow{kind: sidebarSubSpaceHeader, room: &group.Space})
		}
		if !slices.Contains(a.collapsedSubSpaces.Get(), string(group.Space.ID)) {
			addRooms("space:"+string(group.Space.ID), group.Rooms)
		}
	}
	if filter := a.roomFilter.Get(); a.sidebarMatrixSpace() && !filter.UnreadOnly && !filter.MentionsOnly {
		add(sidebarUnjoinedHeader)
		if !a.unjoinedCollapsed.Get() {
			if len(groups.Unjoined) == 0 {
				if !groups.HierarchyLoaded && a.matrix != nil {
					add(sidebarUnjoinedLoading)
				} else {
					add(sidebarUnjoinedEmpty)
				}
			}
			for i := range groups.Unjoined {
				entry := &groups.Unjoined[i]
				kind := sidebarUnjoinedRoom
				switch {
				case entry.Parent:
					kind = sidebarUnjoinedParent
				case entry.IsSpace:
					kind = sidebarUnjoinedSpace
				}
				rows = append(rows, sidebarRow{kind: kind, unjoined: &entry.SpaceChildRoom, depth: entry.Depth})
			}
		}
	}
	if len(groups.LowPriority) > 0 {
		add(sidebarLowPriorityHeader)
		if !a.lowPrioCollapsed.Get() {
			addRooms("low-priority", groups.LowPriority)
		}
	}
	if len(left) > 0 {
		add(sidebarLeftHeader)
		if !a.leftRoomsCollapsed.Get() {
			for i := range left {
				kind := sidebarLeftRoom
				if left[i].IsSpace {
					kind = sidebarLeftSpace
				}
				rows = append(rows, sidebarRow{kind: kind, left: &left[i]})
			}
		}
	}
	return rows
}

func (a *App) sidebarList(cx *core.Scope) core.List {
	groups := core.NewMemoFunc(cx, func() state.RoomGroups {
		a.observeRoomList()
		if a.store == nil {
			return state.RoomGroups{}
		}
		return a.store.RoomGroupsForSpace(a.selectedSpace.Get(), stateRoomFilter(a.roomFilter.Get()), roomOrder(a.roomSort.Get()))
	}, nil)
	invites := core.NewMemoFunc(cx, a.pendingRoomInvites, slices.Equal)
	left := core.NewMemoFunc(cx, func() []state.LeftRoom {
		if a.selectedSpace.Get() != state.SpaceIDHome {
			return nil
		}
		a.observeRoomList()
		if a.store == nil {
			return nil
		}
		return a.store.LeftRoomList()
	}, nil)
	rows := core.NewMemoFunc(cx, func() []sidebarRow {
		return a.sidebarRows(groups.Get(), invites.Get(), left.Get())
	}, nil)
	rowAt := func(index int) sidebarRow {
		snapshot := rows.Get()
		if index < 0 || index >= len(snapshot) {
			return sidebarRow{}
		}
		return snapshot[index]
	}
	// A context menu belongs to the occurrence that opened it, not its recycled cell.
	openMenu := core.NewSignal(cx, sidebarRowKey{})
	return core.List{
		TestID:        "room-sidebar-list",
		Behavior:      listDismissScrollBehavior(),
		EstimatedSize: uiPt(60),
		StyleFunc: func() core.Style {
			padX := uiPt(core.Points(10))
			if a.isSinglePane() {
				padX = 0
			}
			return core.Style{
				FlexGrow:  1,
				MinHeight: core.Pt(0),
				Padding:   core.Edges{Left: padX, Top: uiPt(6), Right: padX, Bottom: uiPt(12)},
			}
		},
		Separator: func(*core.Scope) core.Node {
			return core.View{StyleFunc: func() core.Style { return core.Style{Height: core.Pt(a.sidebarListGap())} }}
		},
		Count:   func() int { return len(rows.Get()) },
		Key:     func(i int) any { return rowAt(i).key() },
		RowType: func(i int) any { return rowAt(i).kind },
		Row: func(cx *core.Scope, slot core.ListRow) core.Node {
			kind, _ := slot.Type().(sidebarRowKind)
			row := core.NewMemoFunc(cx, func() sidebarRow { return rowAt(slot.Index()) }, sameSidebarRow)
			menuOpen := func() bool {
				key := openMenu.Get()
				return key.kind != 0 && key == row.Get().key()
			}
			content := a.sidebarCell(cx, kind, row.Get, menuOpen)
			menu, ok := content.(base.ContextMenu)
			if !ok {
				return content
			}
			onChange := menu.OnOpenChange
			menu.Open = menuOpen
			menu.OnOpenChange = func(open bool, reason base.Reason) {
				if open {
					openMenu.Set(row.Get().key())
				} else if menuOpen() {
					openMenu.Set(sidebarRowKey{})
				}
				onChange(open, reason)
			}
			return menu
		},
		OnViewableItemsChange: func(items core.ViewableItems) {
			key := openMenu.GetUntracked()
			if key.kind != 0 && !slices.ContainsFunc(items.Viewable, func(item core.ViewToken) bool { return item.Key == key }) {
				openMenu.Set(sidebarRowKey{})
			}
		},
	}
}

func sameSidebarRow(x, y sidebarRow) bool {
	if x == y {
		return true
	}
	return x.room != nil && y.room != nil && x.kind == y.kind && x.group == y.group && state.SameRoomSummary(*x.room, *y.room)
}

func sidebarValue[T any](item *T) T {
	if item != nil {
		return *item
	}
	var zero T
	return zero
}

func (a *App) sidebarCell(cx *core.Scope, kind sidebarRowKind, row func() sidebarRow, menuOpen func() bool) core.Node {
	switch kind {
	case sidebarRoom:
		return a.roomRow(cx, func() state.Room { return sidebarValue(row().room) }, menuOpen)
	case sidebarInviteHeader:
		return a.sectionHeader(cx, func() string { return locales.SidebarInvites(cx) }, a.inviteCollapsed.Get, a.inviteCollapsed.Set)
	case sidebarInvite:
		return a.inviteRow(cx, func() state.Invite { return sidebarValue(row().invite) })
	case sidebarInviteSummary:
		return a.inviteSidebarSection(cx)
	case sidebarTagHeader:
		collapsed := func() bool { return slices.Contains(a.collapsedTags.Get(), row().group) }
		return a.sectionHeader(cx, func() string { return event.RoomTag(row().group).Name() }, collapsed, func(c bool) {
			a.setTagCollapsed(event.RoomTag(row().group), c)
		})
	case sidebarRoomsHeader:
		return a.sectionHeader(cx, func() string { return locales.SidebarRooms(cx) }, a.roomCollapsed.Get, a.setRoomsCollapsed)
	case sidebarHomeDivider:
		return core.View{
			TestID: "home-timeline-divider",
			StyleFunc: func() core.Style {
				marginX := uiPt(core.Points(6))
				if a.isSinglePane() {
					marginX = uiPt(10)
				}
				return core.Style{Height: core.Pt(1), Background: theme.ColorHairline, Margin: edgesXY(marginX, uiPt(6))}
			},
		}
	case sidebarSubSpaceHeader:
		space := func() state.Room { return sidebarValue(row().room) }
		return a.subSpaceHeader(cx, space, func() bool { return slices.Contains(a.collapsedSubSpaces.Get(), string(space().ID)) })
	case sidebarUnjoinedSubSpaceHeader:
		space := func() state.SpaceChildRoom { return sidebarValue(row().unjoined) }
		return a.unjoinedSubSpaceHeader(cx, space, func() bool { return slices.Contains(a.collapsedSubSpaces.Get(), string(space().ID)) })
	case sidebarUnjoinedHeader:
		return a.sectionHeader(cx, func() string { return locales.SidebarNotJoined(cx) }, a.unjoinedCollapsed.Get, a.setNotJoinedCollapsed)
	case sidebarUnjoinedRoom, sidebarUnjoinedSpace:
		return a.unjoinedRoomRow(cx, func() state.SpaceChildRoom { return sidebarValue(row().unjoined) }, func() int { return row().depth }, kind == sidebarUnjoinedSpace, menuOpen)
	case sidebarUnjoinedParent:
		return a.unjoinedParentRow(cx, func() state.SpaceChildRoom { return sidebarValue(row().unjoined) }, func() int { return row().depth })
	case sidebarUnjoinedLoading:
		return core.View{
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(8), Padding: edgesXY(uiPt(10), uiPt(6))},
			Children: []core.Node{
				nsui.Spinner{Size: uiPt(13), LineWidth: uiPt(1.8), Tint: func() core.Color { return a.roles().TextMuted }},
				core.Text{
					ContentFunc: func() string { return locales.ModalLoading(cx) },
					Style:       core.Style{FontSize: uiPt(12.5), Color: theme.ColorTextSubtle},
				},
			},
		}
	case sidebarUnjoinedEmpty:
		return core.Text{
			ContentFunc: func() string { return locales.SidebarNotJoinedEmpty(cx) },
			Style:       core.Style{Padding: edgesXY(uiPt(10), uiPt(6)), FontSize: uiPt(12.5), Color: theme.ColorTextSubtle},
		}
	case sidebarLowPriorityHeader:
		return a.sectionHeader(cx, func() string { return locales.SidebarLowPriority(cx) }, a.lowPrioCollapsed.Get, a.setLowPriorityCollapsed)
	case sidebarLeftHeader:
		header := a.sectionHeader(cx, func() string { return locales.SidebarLeftRooms(cx) }, a.leftRoomsCollapsed.Get, a.setLeftRoomsCollapsed)
		return withTestID(header, "sidebar-left-rooms")
	case sidebarLeftRoom, sidebarLeftSpace:
		return a.leftRoomRow(cx, func() state.LeftRoom { return sidebarValue(row().left) })
	}
	return nil
}

// sidebarViewMenu holds the room sort order options.
func (a *App) sidebarViewMenu(cx *core.Scope) core.Node {
	label := func() string { return locales.SidebarSort(cx) }
	return a.adwDropdownMenu(core.Style{}, core.AlignEnd, label, "sidebar-view", a.sidebarMenuTrigger(lucide.ListFilter, label),
		a.adwContextMenuHeading(func() string { return locales.SidebarSort(cx) }),
		a.roomSortItem(cx, config.RoomSortActivity, func() string { return locales.SidebarSortActivity(cx) }),
		a.roomSortItem(cx, config.RoomSortUnreadFirst, func() string { return locales.SidebarSortUnreadFirst(cx) }),
		a.roomSortItem(cx, config.RoomSortName, func() string { return locales.SidebarSortName(cx) }),
		a.roomSortItem(cx, config.RoomSortSpace, func() string { return locales.SidebarSortSpace(cx) }),
	)
}

func (a *App) toggleHomeSpaceRooms() {
	a.saveAccountPrefs(func(p *config.AccountPreferences) { p.HomeHideSpaceRooms = !p.HomeHideSpaceRooms })
}

// sidebarFilterDragData identifies a dragged sidebar filter chip so no other
// drop target accepts it.
type sidebarFilterDragData string

// sidebarFilterPill is one toggleable filter chip shown above the room list.
type sidebarFilterPill struct {
	key    string
	label  func(*core.Scope) string
	active func() bool
	toggle func()
}

func (a *App) setRoomFilterOrder(order []string) {
	a.saveAccountPrefs(func(p *config.AccountPreferences) { p.RoomFilterOrder = slices.Clone(order) })
}

// sidebarFilterPillRow renders the horizontally scrollable, reorderable row of
// filter chips above the room list, inset from the sidebar borders with soft
// fade gradients on clipped edges.
func (a *App) sidebarFilterPillRow(cx *core.Scope) core.Node {
	toggleFilter := func(fn func(*config.RoomFilter)) func() {
		return func() {
			f := a.roomFilter.Get()
			fn(&f)
			a.setRoomFilter(f)
		}
	}

	dragOrder := core.NewSignalFunc(cx, []string(nil), slices.Equal)
	dragging := core.NewSignal(cx, "")
	var beforeOrder []string
	var dragFrom int

	scrollRef := new(core.Ref)
	fadeLeft := core.NewSignal(cx, false)
	fadeRight := core.NewSignal(cx, false)
	cx.WatchScroll(func() *core.Ref { return scrollRef }, func(e core.ScrollEvent) {
		fadeLeft.Set(e.Offset.X > 1)
		fadeRight.Set(e.Size.Width > 0 && e.ContentSize.Width > e.Size.Width+e.Offset.X+1)
	})

	allPills := func() []sidebarFilterPill {
		out := []sidebarFilterPill{
			{
				key:    "unread",
				label:  locales.SidebarChipUnread,
				active: func() bool { return a.roomFilter.Get().UnreadOnly },
				toggle: toggleFilter(func(f *config.RoomFilter) { f.UnreadOnly = !f.UnreadOnly }),
			},
			{
				key:    "mentions",
				label:  locales.SidebarChipMentions,
				active: func() bool { return a.roomFilter.Get().MentionsOnly },
				toggle: toggleFilter(func(f *config.RoomFilter) { f.MentionsOnly = !f.MentionsOnly }),
			},
			{
				key:    "muted",
				label:  locales.SidebarChipHideMuted,
				active: func() bool { return a.roomFilter.Get().HideMuted },
				toggle: toggleFilter(func(f *config.RoomFilter) { f.HideMuted = !f.HideMuted }),
			},
		}
		if a.selectedSpace.Get() == state.SpaceIDHome {
			out = append(out,
				sidebarFilterPill{
					key:    "groups",
					label:  locales.SidebarChipGroups,
					active: func() bool { return a.roomFilter.Get().Kind == config.RoomKindGroup },
					toggle: toggleFilter(func(f *config.RoomFilter) {
						if f.Kind == config.RoomKindGroup {
							f.Kind = config.RoomKindAll
						} else {
							f.Kind = config.RoomKindGroup
						}
					}),
				},
				sidebarFilterPill{
					key:    "space-rooms",
					label:  locales.SidebarChipNoSpaceRooms,
					active: a.homeHideSpaceRooms.Get,
					toggle: a.toggleHomeSpaceRooms,
				},
			)
		}
		return out
	}

	sortByOrder := func(base []sidebarFilterPill, order []string) []sidebarFilterPill {
		if len(order) == 0 {
			return base
		}
		rank := make(map[string]int, len(order))
		for i, k := range order {
			rank[k] = i
		}
		out := slices.Clone(base)
		slices.SortStableFunc(out, func(x, y sidebarFilterPill) int {
			rx, okx := rank[x.key]
			ry, oky := rank[y.key]
			switch {
			case okx && oky:
				return cmp.Compare(rx, ry)
			case okx:
				return -1
			case oky:
				return 1
			}
			return 0
		})
		return out
	}

	pills := func() []sidebarFilterPill {
		base := allPills()
		order := dragOrder.Get()
		if order == nil && a.roomFilterOrder != nil {
			order = a.roomFilterOrder.Get()
		}
		return sortByOrder(base, order)
	}

	shownKeys := func() []string {
		var keys []string
		for _, p := range core.Untracked(cx, pills) {
			keys = append(keys, p.key)
		}
		return keys
	}

	mergeFullOrder := func(visible []string) []string {
		var prev []string
		if a.roomFilterOrder != nil {
			prev = a.roomFilterOrder.GetUntracked()
		}
		out := slices.Clone(visible)
		for _, k := range prev {
			if !slices.Contains(out, k) {
				out = append(out, k)
			}
		}
		return out
	}

	startDrag := func(key string) {
		beforeOrder = dragOrder.GetUntracked()
		keys := shownKeys()
		dragFrom = slices.Index(keys, key)
		dragOrder.Set(keys)
		dragging.Set(key)
	}

	enterDrag := func(to string) {
		key := dragging.GetUntracked()
		if key == "" || key == to {
			return
		}
		order := slices.Clone(dragOrder.GetUntracked())
		from, at := slices.Index(order, key), slices.Index(order, to)
		if from < 0 || at < 0 || from == at {
			return
		}
		order = slices.Insert(slices.Delete(order, from, from+1), at, key)
		dragOrder.Set(order)
		mobile.PlayHaptic(cx, mobile.HapticSelection)
	}

	dropDrag := func() {
		key := dragging.GetUntracked()
		if key == "" {
			return
		}
		order := dragOrder.GetUntracked()
		to := slices.Index(order, key)
		dragging.Set("")
		dragOrder.Set(nil)
		beforeOrder = nil
		if to < 0 || to == dragFrom {
			return
		}
		a.setRoomFilterOrder(mergeFullOrder(order))
	}

	endDrag := func() {
		if dragging.GetUntracked() == "" {
			return
		}
		dragging.Set("")
		dragOrder.Set(beforeOrder)
		beforeOrder = nil
	}

	acceptDrag := func(data any) bool {
		_, ok := data.(sidebarFilterDragData)
		return ok
	}

	chipVisual := func(cx *core.Scope, pill sidebarFilterPill, interactive bool) core.Node {
		text := func() string { return pill.label(cx) }
		v := core.View{
			StyleFunc: func() core.Style {
				p := a.roles()
				bg, selected := core.Transparent, p.Active
				if cx.Env().OS() == core.OSAndroid {
					bg, selected = p.Fill, p.Selection
				}
				hover := p.Hover
				if pill.active() {
					bg, hover = selected, selected
				}
				if !interactive {
					bg = bg.Over(p.Fill)
				}
				st := core.Style{
					Direction:    core.Row,
					AlignItems:   core.AlignCenter,
					FlexShrink:   core.NoShrink,
					Padding:      edgesXY(uiPt(10), uiPt(5)),
					CornerRadius: uiPt(8),
					Background:   bg,
				}
				if interactive {
					st.Cursor = core.CursorPointer
					st.Hover = &core.Style{Background: hover}
				}
				return st
			},
			Children: []core.Node{
				core.Text{
					ContentFunc: text,
					MaxLines:    1,
					StyleFunc: func() core.Style {
						p := a.roles()
						c := p.TextSecondary
						if pill.active() {
							c = p.Text
						}
						return core.Style{
							FontSize:   uiPt(12.5),
							FontWeight: core.FontWeightMedium,
							Color:      c,
						}
					},
				},
			},
		}
		if interactive {
			v.TestID = "sidebar-filter-" + pill.key
			v.Role = core.RoleButton
			v.LabelFunc = text
			v.OnPress = func(core.PressEvent) { pill.toggle() }
		}
		return v
	}

	return dragdrop.Area{Children: []core.Node{core.View{
		Style: core.Style{
			Position:   core.Relative,
			FlexShrink: core.NoShrink,
			Margin:     core.Edges{Left: uiPt(10), Top: uiPt(6), Right: uiPt(10), Bottom: uiPt(4)},
			Overflow:   core.Hidden,
		},
		Children: []core.Node{
			core.Scroll{
				Horizontal:    true,
				HideIndicator: true,
				NoShrink:      true,
				Ref:           scrollRef,
				Style:         core.Style{FlexShrink: core.NoShrink},
				Children: []core.Node{
					core.View{
						Style: core.Style{
							Direction:  core.Row,
							AlignItems: core.AlignCenter,
							Gap:        uiPt(6),
						},
						Children: []core.Node{
							core.Each(pills, func(p sidebarFilterPill) string { return p.key }, func(cx *core.Scope, item func() sidebarFilterPill, _ func() int) core.Node {
								pill := item()
								key := pill.key
								activation := dragActivation(cx)
								srcView := core.View{
									DelayLongPress: touchDragHoldDelay,
									StyleFunc: func() core.Style {
										if dragging.Get() == key {
											return core.Style{Opacity: core.Alpha(0.35), FlexShrink: core.NoShrink}
										}
										return core.Style{FlexShrink: core.NoShrink}
									},
									Children: []core.Node{
										core.View{
											StyleFunc: func() core.Style {
												if dragging.Get() != "" {
													return core.Style{PointerEvents: core.PointerEventsNone}
												}
												return core.Style{}
											},
											Children: []core.Node{chipVisual(cx, pill, true)},
										},
									},
								}
								if activation == dragdrop.AfterLongPress {
									attachTouchDragArmHaptic(cx, &srcView, touchDragHoldDelay)
								}
								return dragdrop.Target{
									View: core.View{
										Style: core.Style{FlexShrink: core.NoShrink},
										Children: []core.Node{
											dragdrop.Source{
												Activation: activation,
												View:       srcView,
												Data:       func() any { return sidebarFilterDragData(key) },
												Preview:    func(any) core.Node { return chipVisual(cx, pill, false) },
												OnStart:    func(any) { startDrag(key) },
												OnEnd:      func(dragdrop.Result) { endDrag() },
											},
										},
									},
									Accept:  acceptDrag,
									OnEnter: func(dragdrop.Event) { enterDrag(key) },
									OnDrop:  func(dragdrop.Event) { dropDrag() },
								}
							}),
						},
					},
				},
			},
			core.Show{
				When: fadeLeft.Get,
				Then: func(*core.Scope) core.Node {
					return core.View{Style: core.Style{
						Position:      core.Absolute,
						Left:          core.Pt(0),
						Top:           core.Pt(0),
						Bottom:        core.Pt(0),
						Width:         core.Pt(uiPt(20)),
						PointerEvents: core.PointerEventsNone,
						Gradients:     []core.Gradient{core.LinearGradient(90, theme.ColorSidebar, core.Transparent)},
					}}
				},
			},
			core.Show{
				When: fadeRight.Get,
				Then: func(*core.Scope) core.Node {
					return core.View{Style: core.Style{
						Position:      core.Absolute,
						Right:         core.Pt(0),
						Top:           core.Pt(0),
						Bottom:        core.Pt(0),
						Width:         core.Pt(uiPt(24)),
						PointerEvents: core.PointerEventsNone,
						Gradients:     []core.Gradient{core.LinearGradient(90, core.Transparent, theme.ColorSidebar)},
					}}
				},
			},
		},
	}}}
}

// sidebarMenuTrigger is the icon button that opens a sidebar header menu.
func (a *App) sidebarMenuTrigger(svg func() *core.SVG, label func() string) core.Node {
	return core.View{
		Tooltip: a.tooltipFunc(label),
		Style: core.Style{
			Width:          core.Pt(uiPt(32)),
			Height:         core.Pt(uiPt(32)),
			CornerRadius:   uiPt(7),
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			Hover:          &core.Style{Background: theme.ColorHover},
		},
		Children: []core.Node{
			core.Icon{SVG: svg(), Style: core.Style{FontSize: uiPt(16), Color: theme.ColorTextSecondary}},
		},
	}
}

func (a *App) roomSortItem(cx *core.Scope, sort config.RoomSort, label func() string) core.Node {
	return a.adwContextMenuRadioItemFunc(nil, label, func() bool { return a.roomSort.Get() == sort }, func() { a.setRoomSort(sort) })
}

func (a *App) setRoomSort(sort config.RoomSort) {
	a.saveAccountPrefs(func(p *config.AccountPreferences) { p.RoomSort = sort })
}

func (a *App) setRoomFilter(f config.RoomFilter) {
	a.saveAccountPrefs(func(p *config.AccountPreferences) { p.RoomFilter = f })
}

func stateRoomFilter(f config.RoomFilter) state.RoomFilter {
	out := state.RoomFilter{UnreadOnly: f.UnreadOnly, MentionsOnly: f.MentionsOnly, HideMuted: f.HideMuted}
	switch f.Kind {
	case config.RoomKindDirect:
		out.Kind = state.RoomKindDirect
	case config.RoomKindGroup:
		out.Kind = state.RoomKindGroup
	}
	return out
}

func roomOrder(sort config.RoomSort) state.RoomOrder {
	switch sort {
	case config.RoomSortUnreadFirst:
		return state.RoomOrderUnreadFirst
	case config.RoomSortName:
		return state.RoomOrderName
	case config.RoomSortSpace:
		return state.RoomOrderSpace
	}
	return state.RoomOrderActivity
}

// subSpaceHeader folds a sub-space group, and its context menu opens or
// leaves the sub-space.
func (a *App) subSpaceHeader(cx *core.Scope, space func() state.Room, collapsed func() bool) core.Node {
	return a.adwContextMenu(
		core.Style{},
		nil,
		a.sectionHeader(cx, func() string { return space().Name }, collapsed, func(c bool) { a.setSubSpaceCollapsed(space().ID, c) }),
		a.adwContextMenuItemFunc(lucide.Info, func() string { return locales.SpaceDetails(cx) }, func() {
			a.openDetails(cx, space().ID)
		}),
		a.adwContextMenuItemFunc(lucide.Copy, func() string { return locales.SpaceCopyID(cx) }, func() {
			cx.SetClipboard(string(space().ID))
			a.showToast(locales.SpaceCopiedID(cx))
		}),
		a.adwContextMenuSeparator(),
		a.adwContextMenuDestructiveItemFunc(lucide.LogOut, func() string { return locales.DetailsLeaveSpace(cx) }, func() {
			a.openLeaveRoom(space().ID)
		}),
		a.spaceChildMenuItems(func() id.RoomID { return space().ID }, func() string { return space().Name }),
	)
}

// unjoinedSubSpaceHeader folds the joined rooms below a sub-space the user has
// not joined, and offers to join it.
func (a *App) unjoinedSubSpaceHeader(cx *core.Scope, space func() state.SpaceChildRoom, collapsed func() bool) core.Node {
	busy := core.NewSignal(cx, false)
	label := func() string { return locales.ModalJoinButton(cx) }
	join := core.View{
		LabelFunc: label,
		Tooltip:   a.tooltipFunc(label),
		HitSlop:   rowTouchHitSlop(cx, 32, 4),
		OnPress: func(core.PressEvent) {
			a.joinSpaceChild(cx, space(), busy)
		},
		Style: core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Cursor: core.CursorPointer},
		Children: []core.Node{core.Dynamic(func(cx *core.Scope) core.Node {
			if busy.Get() {
				return nsui.Spinner{Size: uiPt(13), LineWidth: uiPt(1.8), Tint: func() core.Color { return a.roles().TextMuted }}
			}
			return core.Icon{SVG: lucide.LogIn(), Style: core.Style{FontSize: uiPt(13), Color: theme.ColorTextSubtle}}
		})},
	}
	return a.adwContextMenu(
		core.Style{},
		nil,
		a.sectionHeaderWith(cx, func() string { return space().Name }, collapsed, func(c bool) { a.setSubSpaceCollapsed(space().ID, c) }, join),
		a.adwContextMenuItemFunc(lucide.Info, func() string { return locales.SpaceDetails(cx) }, func() {
			a.openUnjoinedRoom(cx, space())
		}),
		a.adwContextMenuItemFunc(lucide.Copy, func() string { return locales.SpaceCopyID(cx) }, func() {
			cx.SetClipboard(string(space().ID))
			a.showToast(locales.SpaceCopiedID(cx))
		}),
		a.spaceChildMenuItems(func() id.RoomID { return space().ID }, func() string { return space().Name }),
	)
}

func sidebarRowColors(selected, menuOpen bool) (bg, hoverBG, activeBG core.Color) {
	bg = core.Transparent
	hoverBG = theme.ColorHover
	if selected || menuOpen {
		bg = theme.ColorActive
	}
	if menuOpen {
		hoverBG = theme.ColorActive
	}
	return bg, hoverBG, theme.ColorActive
}

// sidebarTreeIndent is how far a Not Joined row sits in from its sub-space.
const sidebarTreeIndent = 14

// unjoinedParentRow names a sub-space the user is already in, or invited to,
// above the unjoined rooms below it, and opens it.
func (a *App) unjoinedParentRow(cx *core.Scope, item func() state.SpaceChildRoom, depth func() int) core.Node {
	return core.View{
		LabelFunc: func() string { return item().Name },
		OnPress: func(core.PressEvent) {
			if ch := item(); a.isKnownRoom(ch.ID) {
				a.openDetails(cx, ch.ID)
			} else {
				a.openUnjoinedRoom(cx, ch)
			}
		},
		StyleFunc: func() core.Style {
			return core.Style{
				Padding:      core.Edges{Left: uiPt(core.Points(10 + sidebarTreeIndent*depth())), Top: uiPt(6), Right: uiPt(10), Bottom: uiPt(3)},
				CornerRadius: a.sidebarRowRadius(8),
				Cursor:       core.CursorPointer,
				Hover:        &core.Style{Background: theme.ColorHover},
			}
		},
		Children: []core.Node{core.Text{
			ContentFunc: func() string { return item().Name },
			MaxLines:    1,
			Style:       core.Style{FontSize: uiPt(12), FontWeight: core.FontWeightSemibold, Color: theme.ColorTextSubtle},
		}},
	}
}

func (a *App) unjoinedRoomRow(cx *core.Scope, item func() state.SpaceChildRoom, depth func() int, isSpace bool, menuOpen func() bool) core.Node {
	openPreview := func() {
		a.openUnjoinedRoom(cx, item())
	}
	avatarRadius := uiPt(core.Points(999))
	if isSpace {
		avatarRadius = uiPt(6)
	}

	row := core.View{
		LabelFunc: func() string { return item().Name },
		Tooltip: a.tooltipFunc(func() string {
			r := item()
			if r.Topic != "" {
				return r.Name + "\n" + r.Topic
			}
			if r.CanonicalAlias != "" && string(r.CanonicalAlias) != r.Name {
				return r.Name + "\n" + string(r.CanonicalAlias)
			}
			return ""
		}),
		OnPress: func(core.PressEvent) { openPreview() },
		StyleFunc: func() core.Style {
			bg, hoverBG, activeBG := sidebarRowColors(a.listSelectedRoom() == item().ID, menuOpen())
			return core.Style{
				Background:   bg,
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				Gap:          uiPt(9),
				Padding:      core.Edges{Left: uiPt(core.Points(10 + sidebarTreeIndent*depth())), Top: uiPt(5), Right: uiPt(10), Bottom: uiPt(5)},
				CornerRadius: a.sidebarRowRadius(8),
				Cursor:       core.CursorPointer,
				Hover:        &core.Style{Background: hoverBG},
				Active:       &core.Style{Background: activeBG},
			}
		},
		Children: []core.Node{
			a.adwAvatar(
				cx,
				func() id.ContentURIString { return item().AvatarMXC },
				func() string { return item().Abbr },
				func() int { return item().ColorIndex },
				uiPt(22), avatarRadius, uiPt(10),
			),
			core.Text{
				ContentFunc: func() string { return item().Name },
				MaxLines:    1,
				Style: core.Style{
					FlexGrow:   1,
					FlexShrink: core.Shrink(1),
					MinWidth:   core.Pt(0),
					FontSize:   uiPt(13),
					FontWeight: core.FontWeightMedium,
					Color:      theme.ColorTextSecondary,
				},
			},
		},
	}

	return a.adwContextMenu(
		core.Style{},
		nil,
		row,
		a.adwContextMenuItemFunc(lucide.ArrowUpRight, func() string {
			if isSpace {
				return locales.SpaceOpen(cx)
			}
			return locales.RoomOpen(cx)
		}, openPreview),
		a.adwContextMenuSeparator(),
		core.Show{
			When: func() bool { return item().CanonicalAlias != "" },
			Then: func(menuCx *core.Scope) core.Node {
				return a.adwContextMenuItemFunc(lucide.Copy, func() string { return locales.RoomCopyAddress(menuCx) }, func() {
					if alias := item().CanonicalAlias; alias != "" {
						menuCx.SetClipboard(string(alias))
						a.showToast(locales.RoomCopiedAddress(menuCx))
					}
				})
			},
		},
		a.adwContextMenuItemFunc(lucide.Copy, func() string {
			if isSpace {
				return locales.SpaceCopyID(cx)
			}
			return locales.RoomCopyID(cx)
		}, func() {
			if rid := item().ID; rid != "" {
				cx.SetClipboard(string(rid))
				if isSpace {
					a.showToast(locales.SpaceCopiedID(cx))
				} else {
					a.showToast(locales.RoomCopiedID(cx))
				}
			}
		}),
		a.spaceChildMenuItems(func() id.RoomID { return item().ID }, func() string { return item().Name }),
	)
}

func (a *App) policyRoomBadge(visible func() bool) core.Node {
	return core.Show{When: visible, Then: func(cx *core.Scope) core.Node {
		label := func() string { return locales.SidebarPolicyRoom(cx) }
		return core.View{LabelFunc: label, Tooltip: a.tooltipFunc(label), Children: []core.Node{core.Icon{SVG: lucide.Shield(), Style: core.Style{FontSize: uiPt(14), Color: theme.ColorTextSecondary}}}}
	}}
}

func (a *App) sidebarRowRadius(r core.Points) core.Points {
	if a.isSinglePane() {
		return 0
	}
	return uiPt(r)
}

func (a *App) sidebarListGap() core.Points {
	if a.isSinglePane() {
		return 0
	}
	return uiPt(2)
}

func (a *App) sidebarSectionStyle() core.Style {
	return core.Style{Gap: a.sidebarListGap()}
}

func (a *App) roomRow(cx *core.Scope, item func() state.Room, menuOpen func() bool) core.Node {
	isSelected := func() bool { return a.listSelectedRoom() == item().ID }

	row := core.View{
		OnPress: func(core.PressEvent) { a.openRoom(item().ID) },
		StyleFunc: func() core.Style {
			bg, hoverBG, activeBG := sidebarRowColors(isSelected(), menuOpen())
			return core.Style{
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				Gap:          uiPt(11),
				Padding:      edgesXY(uiPt(10), uiPt(8)),
				CornerRadius: a.sidebarRowRadius(9),
				Background:   bg,
				Cursor:       core.CursorPointer,
				Hover:        &core.Style{Background: hoverBG},
				Active:       &core.Style{Background: activeBG},
			}
		},
		Children: []core.Node{
			// Larger circular AdwAvatar (40pt, async MXC fetch + initials fallback)
			core.View{
				Style: core.Style{
					Width:      core.Pt(uiPt(40)),
					Height:     core.Pt(uiPt(40)),
					FlexShrink: core.NoShrink,
					Position:   core.Relative,
				},
				Children: []core.Node{
					a.adwAvatarWithPresence(
						cx,
						func() id.UserID {
							it := item()
							if it.Bridge.Network != "" {
								return ""
							}
							return it.DMUserID
						},
						func() id.ContentURIString { return item().AvatarMXC },
						func() string { return item().Abbr },
						func() int { return item().ColorIndex },
						uiPt(40), uiPt(15),
						func() core.Color { return a.roles().Sidebar },
					),
					core.Show{
						When: func() bool { return item().Bridge.AvatarMXC != "" },
						Then: func(cx *core.Scope) core.Node {
							network := func() string { return item().Bridge.Network }
							return a.adwAvatarBadge(
								cx,
								func() id.ContentURIString { return item().Bridge.AvatarMXC },
								func() string { return state.AbbrFor(network()) },
								func() int { return item().ColorIndex },
								uiPt(16),
								func() core.Color { return a.roles().Sidebar },
								func() string { return locales.SidebarBridgedFrom(cx, network()) },
							)
						},
					},
				},
			},
			// Two-line room info: Title + timestamp on top, "Sender: preview" + badge below
			core.View{
				Style: core.Style{
					FlexGrow:   1,
					FlexShrink: core.Shrink(1),
					MinWidth:   core.Pt(0),
					Gap:        uiPt(2),
				},
				Children: []core.Node{
					// Top row: Room title + timestamp
					core.View{
						Style: core.Style{
							Direction:  core.Row,
							AlignItems: core.AlignCenter,
							Gap:        uiPt(6),
						},
						Children: []core.Node{
							a.policyRoomBadge(func() bool { return item().IsPolicy }),
							core.Text{
								ContentFunc: func() string { return item().Name },
								MaxLines:    1,
								StyleFunc: func() core.Style {
									s := roomListHeading(cx)
									s.Color = theme.ColorText
									if r := item(); isSelected() || r.IsUnread() {
										s.FontWeight = core.FontWeightBold
									}
									return s
								},
							},
							a.roomCallIndicator(cx, func() id.RoomID { return item().ID }),
							core.Show{
								When: func() bool { return !item().SortingTimestamp.IsZero() },
								Then: func(cx *core.Scope) core.Node {
									return core.Text{
										ContentFunc: func() string { return formatSidebarTimestamp(locales.For(cx), item().SortingTimestamp) },
										MaxLines:    1,
										Style:       timestampStyle(),
									}
								},
							},
						},
					},
					// Bottom row: "Sender: preview text" + unread pill / muted icon
					core.View{
						Style: core.Style{
							Direction:  core.Row,
							AlignItems: core.AlignCenter,
							Gap:        uiPt(6),
							MinHeight:  core.Pt(uiPt(18)),
						},
						Children: []core.Node{
							a.richPreviewTextView(
								func() (textview.Document, []state.PreviewThumb) {
									p := a.roles()
									r := item()
									bodyColor := p.TextMuted
									if r.IsUnread() {
										bodyColor = p.TextSecondary
									}
									msgs := locales.For(cx)
									// The open room's composer shows its draft itself.
									if !isSelected() {
										if draft := a.roomListDraft(r.ID); !draft.IsEmpty() {
											return prependInline(draftPreviewDocument(draft, p.Sidebar, bodyColor), textview.Custom{
												Name: "preview_draft",
												Text: msgs.PreviewDraft(),
											}), nil
										}
									}
									previewSender, previewText := formatMessagePreview(msgs, r.Preview)
									if previewText == "" {
										return textview.Document{Blocks: []textview.Block{textview.Paragraph{
											Content: []textview.Inline{textview.Span{
												Color:   p.TextSubtle,
												Content: []textview.Inline{textview.Text{Text: msgs.SidebarNoMessagesYet()}},
											}},
										}}}, nil
									}
									doc, thumbs := a.messagePreviewDoc(r.ID, "", r.Preview, previewText, p.Sidebar, bodyColor)
									if previewSender != "" {
										doc = prependInline(doc, textview.Custom{
											Name: "preview_sender",
											Text: msgs.PreviewSenderColon(previewSender),
										})
									}
									return doc, thumbs
								},
								1,
								func() core.Style {
									s := roomListPreview(cx)
									if r := item(); r.IsUnread() {
										s.Color = theme.ColorTextSecondary
									} else {
										s.Color = theme.ColorTextMuted
									}
									return s
								},
								uiPt(16),
							),
							core.Show{
								When: func() bool { return a.roomUpdating(item().ID) },
								Then: func(*core.Scope) core.Node {
									return nsui.Spinner{Size: uiPt(14), LineWidth: uiPt(2), Tint: func() core.Color { return a.roles().TextMuted }}
								},
								Else: func(*core.Scope) core.Node {
									return core.Show{
										When: func() bool {
											r := item()
											return r.UnreadNotifs > 0 || r.UnreadMessages > 0
										},
										Then: func(*core.Scope) core.Node {
											return core.View{
												Style: core.Style{
													Direction:  core.Row,
													AlignItems: core.AlignCenter,
													Gap:        uiPt(6),
													FlexShrink: core.NoShrink,
												},
												Children: []core.Node{
													core.Show{
														When: func() bool { r := item(); return r.UnreadMentions > 0 || r.UnreadHighlights > 0 },
														Then: func(*core.Scope) core.Node {
															return core.Icon{
																TestID: "room-mention-icon",
																SVG:    lucide.AtSign(),
																Style: core.Style{
																	FontSize:   uiPt(15),
																	Color:      theme.ColorAccent,
																	FlexShrink: core.NoShrink,
																},
															}
														},
													},
													core.View{
														TestID: "room-unread-badge",
														StyleFunc: func() core.Style {
															p := a.roles()
															r := item()
															bg := p.FillStrong
															switch a.unreadBadge(r) {
															case unreadBadgeHighlight, unreadBadgeNotify:
																bg = p.Accent
															}
															return core.Style{
																MinWidth:       core.Pt(uiPt(19)),
																MinHeight:      core.Pt(uiPt(18)),
																Padding:        edgesXY(uiPt(6), uiPt(1)),
																CornerRadius:   uiPt(999),
																Background:     bg,
																AlignItems:     core.AlignCenter,
																JustifyContent: core.JustifyCenter,
																FlexShrink:     core.NoShrink,
															}
														},
														Children: []core.Node{
															core.Text{
																MaxFontSizeMultiplier: chromeMaxFontScale,
																ContentFunc: func() string {
																	r := item()
																	unread := r.UnreadNotifs
																	if unread == 0 {
																		unread = r.UnreadMessages
																	}
																	if r.UnreadLowerBound {
																		return fmt.Sprintf("%d+", unread)
																	}
																	return fmt.Sprintf("%d", unread)
																},
																StyleFunc: func() core.Style {
																	p := a.roles()
																	fg := p.OnAccent
																	if a.unreadBadge(item()) == unreadBadgeQuiet {
																		fg = p.TextSecondary
																	}
																	return core.Style{
																		Color:      fg,
																		FontSize:   uiPt(11),
																		FontWeight: core.FontWeightBold,
																	}
																},
															},
														},
													},
												},
											}
										},
										Else: func(*core.Scope) core.Node {
											return core.Show{
												When: func() bool { return item().MarkedUnread },
												Then: func(*core.Scope) core.Node {
													return core.View{
														Style: core.Style{
															Width:        core.Pt(uiPt(8)),
															Height:       core.Pt(uiPt(8)),
															CornerRadius: uiPt(999),
															Background:   theme.ColorAccent,
															FlexShrink:   core.NoShrink,
														},
													}
												},
												Else: func(*core.Scope) core.Node {
													return core.Show{
														When: func() bool { it := item(); return a.displayNotifyLevel(it.ID, it.NotifyLevel) == state.RoomNotifyMute },
														Then: func(*core.Scope) core.Node {
															return core.Icon{
																SVG: lucide.BellOff(),
																Style: core.Style{
																	FontSize:   uiPt(12.5),
																	Color:      theme.ColorTextSubtle,
																	Opacity:    core.Alpha(0.6),
																	FlexShrink: core.NoShrink,
																},
															}
														},
													}
												},
											}
										},
									}
								},
							},
						},
					},
				},
			},
		},
	}

	roomIDFn := func() id.RoomID { return item().ID }
	return a.adwContextMenu(
		core.Style{},
		nil,
		row,
		a.adwRoomToggleMenuItem(cx, roomIDFn, roomUnreadToggle),
		a.adwRoomToggleMenuItem(cx, roomIDFn, roomFavouriteToggle),
		a.adwContextMenuSubmenuFunc(
			cx,
			"room-organize",
			lucide.SlidersHorizontal,
			func() string { return locales.RoomOrganizeMenu(cx) },
			a.adwRoomToggleMenuItem(cx, roomIDFn, roomLowPriorityToggle),
			a.adwContextMenuItemFunc(lucide.Tag, func() string { return locales.RoomTagsMenu(cx) }, func() {
				if rid := item().ID; rid != "" {
					a.openDetails(cx, rid)
				}
			}),
			a.addToSpaceMenuItem(item),
			a.spaceChildMenuItems(func() id.RoomID { return item().ID }, func() string { return item().Name }),
		),
		a.adwRoomNotifySubmenu(cx, roomIDFn),
		a.adwContextMenuSeparator(),
		a.adwContextMenuItemFunc(lucide.Info, func() string { return locales.RoomDetails(cx) }, func() {
			if rid := item().ID; rid != "" {
				a.openDetails(cx, rid)
			}
		}),
		core.Show{
			When: func() bool { return item().DMUserID != "" },
			Then: func(cx *core.Scope) core.Node {
				return a.adwContextMenuItemFunc(lucide.User, func() string { return locales.UserDetails(cx) }, func() {
					it := item()
					if it.DMUserID != "" {
						a.openUserDetails(cx, it.DMUserID, it.ID)
					}
				})
			},
		},
		a.adwContextMenuSubmenuFunc(
			cx,
			"room-more",
			lucide.Ellipsis,
			func() string { return locales.RoomMoreMenu(cx) },
			a.adwContextMenuItemFunc(lucide.Copy, func() string { return locales.RoomCopyID(cx) }, func() {
				if rid := item().ID; rid != "" {
					cx.SetClipboard(string(rid))
					a.showToast(locales.RoomCopiedID(cx))
				}
			}),
			a.adwContextMenuItemFunc(lucide.Flag, func() string { return locales.ReportRoom(cx) }, func() {
				a.openReportRoom(item().ID, false)
			}),
		),
		a.adwContextMenuSeparator(),
		a.adwContextMenuDestructiveItemFunc(lucide.LogOut, func() string { return locales.RoomLeave(cx) }, func() {
			if rid := item().ID; rid != "" {
				a.openLeaveRoom(rid)
			}
		}),
	)
}

func (a *App) userBar(cx *core.Scope) core.Node {
	userID := func() string {
		return string(a.ownUserID())
	}

	return core.View{
		TestID:        "user-bar",
		PanActivation: core.PanActivation{ActiveOffsetY: 10, FailOffsetX: 12},
		OnPan: func(e core.PanEvent) {
			if !a.usesUserDeck() || e.Phase != core.GestureEnded {
				return
			}
			dy := e.Translation.Y
			vy := e.Velocity.Y
			if a.userDeckMode() == userDeckClosed {
				if dy <= -uiPt(userDeckSwipeThreshold) || vy <= -userDeckSwipeVelocity {
					a.toggleUserDeck(userDeckAccount)
				}
				return
			}
			if dy >= uiPt(userDeckSwipeThreshold) || vy >= userDeckSwipeVelocity {
				a.closeUserDeck()
			}
		},
		StyleFunc: func() core.Style {
			p := a.roles()
			deckOpen := a.isUserDeckOpen()
			h := uiPt(60)
			bottomEnv := core.EnvSafeArea
			if deckOpen {
				bottomEnv = 0
			} else {
				h += core.Insets(cx).Bottom
			}
			style := core.Style{
				Direction:      core.Row,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifySpaceBetween,
				Gap:            uiPt(4),
				Padding:        edgesXY(uiPt(10), 0),
				PaddingEnv:     core.EnvEdges{Right: a.leftPaneRight(), Bottom: bottomEnv, Left: core.EnvSafeArea},
				Background:     p.Rail,
				Borders:        core.Edges{Top: 1},
				BorderColor:    p.Hairline,
			}
			if touchInput(cx) {
				style.MinHeight = core.Pt(h)
			} else {
				style.Height = core.Pt(h)
			}
			return style
		},
		Children: []core.Node{
			// Account switcher chip (left-click) with quick context menu (right-click)
			a.adwContextMenu(
				core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
				nil,
				a.userAccountChip(cx),
				a.adwContextMenuItemFunc(lucide.User, func() string { return locales.SidebarEditProfile(cx) }, func() {
					a.openSettingsTab("profile")
				}),
				a.adwContextMenuItemFunc(lucide.Shield, func() string { return locales.SidebarDevicesSecurity(cx) }, func() {
					a.openSettingsTab("devices")
				}),
				a.adwContextMenuItemFunc(lucide.Settings, func() string { return locales.SidebarPreferences(cx) }, func() {
					a.openSettings()
				}),
				a.adwContextMenuSeparator(),
				a.adwContextMenuItemFunc(lucide.SunMoon, func() string { return locales.ThemeSwitchMenu(cx) }, func() {
					a.toggleTheme(cx)
				}),
				a.adwContextMenuItemFunc(lucide.Copy, func() string { return locales.SidebarCopyMatrixID(cx) }, func() {
					if uid := userID(); uid != "" {
						cx.SetClipboard(uid)
						a.showToast(locales.SidebarCopiedMatrixID(cx))
					}
				}),
				a.adwContextMenuItemFunc(lucide.QrCode, func() string { return locales.ShareQRShow(cx) }, func() {
					a.showShareQR(a.ownShareQR())
				}),
				core.Show{
					When: cx.Env().CanScanCode,
					Then: func(menuCx *core.Scope) core.Node {
						return a.adwContextMenuItemFunc(lucide.ScanQrCode, func() string { return locales.ScanQRCode(menuCx) }, func() {
							a.scanQR(cx)
						})
					},
				},
				core.Show{
					When: func() bool { return a.nfcSupported(cx) },
					Then: func(menuCx *core.Scope) core.Node {
						return a.adwContextMenuItemFunc(lucide.Nfc, func() string { return locales.NfcTapMenu(menuCx) }, func() {
							a.openNFCTap()
						})
					},
				},
				a.adwContextMenuSeparator(),
				a.adwContextMenuDestructiveItemFunc(lucide.LogOut, func() string { return locales.CommonLogOut(cx) }, a.openLogoutDialog),
			),
			// Action buttons: Transfers manager, Settings
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(2), FlexShrink: core.NoShrink},
				Children: []core.Node{
					// Connection status, left of Transfers.
					a.connStatusButton(cx),
					// Transfers manager button (shows live ProgressRing while downloading or uploading)
					core.View{
						TestID:    "sidebar-transfers",
						LabelFunc: func() string { return locales.SidebarTransfers(cx) },
						Tooltip: a.tooltipFunc(func() string {
							switch a.updatePhase(cx) {
							case updater.PhaseReady:
								return locales.UpdateReadyTitle(cx)
							case updater.PhaseIdle:
								if a.update.offer.Get() != nil {
									return locales.UpdateDetailsTitle(cx)
								}
							}
							return locales.SidebarTransfers(cx)
						}),
						OnPress: func(core.PressEvent) {
							if a.usesUserDeck() {
								a.toggleUserDeck(userDeckTransfers)
								return
							}
							a.downloadsOpen.Set(!a.downloadsOpen.Get())
						},
						StyleFunc: func() core.Style {
							p := a.roles()
							bg := core.Transparent
							if a.downloadsOpen.Get() || (a.usesUserDeck() && a.userDeckMode() == userDeckTransfers) {
								bg = p.Active
							}
							return core.Style{
								Width:          core.Pt(uiPt(32)),
								Height:         core.Pt(uiPt(32)),
								CornerRadius:   uiPt(7),
								Background:     bg,
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
								Cursor:         core.CursorPointer,
								Hover:          &core.Style{Background: p.Hover},
							}
						},
						Children: []core.Node{
							core.Show{
								When: func() bool {
									active, _, _ := a.activeDownloadSummary()
									return active > 0 || a.updatePhase(cx) == updater.PhaseDownloading
								},
								Then: func(cx *core.Scope) core.Node {
									return nsui.ProgressRing{
										Value: func() float32 {
											if active, pct, _ := a.activeDownloadSummary(); active > 0 {
												return pct
											}
											return a.updateProgress(cx)
										},
										Indeterminate: func() bool {
											if active, _, ind := a.activeDownloadSummary(); active > 0 {
												return ind
											}
											return updater.Status(cx).Total <= 0
										},
										Size:      uiPt(17),
										LineWidth: uiPt(2.2),
										Tint:      func() core.Color { return a.roles().Accent },
									}
								},
								Else: func(cx *core.Scope) core.Node {
									return core.Icon{
										SVG: lucide.ArrowDownUp(),
										StyleFunc: func() core.Style {
											p := a.roles()
											c := p.TextSecondary
											if a.downloadsOpen.Get() || (a.usesUserDeck() && a.userDeckMode() == userDeckTransfers) {
												c = p.Text
											}
											return core.Style{FontSize: uiPt(16), Color: c}
										},
									}
								},
							},
							core.Show{
								When: func() bool {
									active, _, _ := a.activeDownloadSummary()
									return active == 0 && a.updateWaiting(cx)
								},
								Then: func(cx *core.Scope) core.Node {
									return withTestID(core.View{
										Style: core.Style{
											Position:      core.Absolute,
											Top:           core.Pt(uiPt(4)),
											Right:         core.Pt(uiPt(4)),
											Width:         core.Pt(uiPt(8)),
											Height:        core.Pt(uiPt(8)),
											CornerRadius:  uiPt(4),
											Background:    theme.ColorAccent,
											BorderWidth:   uiPt(1.5),
											BorderColor:   theme.ColorRail,
											PointerEvents: core.PointerEventsNone,
										},
									}, "sidebar-update-badge")
								},
							},
						},
					},
					a.adwIconButtonFunc(cx, lucide.Settings, func() string { return locales.SidebarAccountSettings(cx) }, a.settingsOpen.Get, a.openSettings),
				},
			},
		},
	}
}
