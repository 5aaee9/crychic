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
)

func (a *App) roomSidebar(cx *core.Scope) core.Node {
	spaceName := func() string {
		_ = a.roomListRev.Get()
		sid := a.selectedSpace.Get()
		var found state.Space
		var ok bool
		a.store.WithRLock(func(st *state.Store) {
			for _, sp := range st.Spaces {
				if sp.ID == sid {
					found = sp
					ok = true
					break
				}
			}
			// The selected space can become a sub-space and leave the rail while selected.
			if r, joined := st.Rooms[sid]; !ok && joined && r.IsSpace {
				found = state.Space{ID: sid, Kind: state.SpaceMatrix, Name: r.Name}
				ok = true
			}
		})
		if ok {
			return a.spaceDisplayName(cx, found)
		}
		return locales.SpaceHome(cx)
	}

	isMatrixSpace := func() bool {
		sid := a.selectedSpace.Get()
		return sid != "" && sid != state.SpaceIDHome && sid != state.SpaceIDDMs
	}

	cx.Effect(func() {
		sid := a.selectedSpace.Get()
		if a.matrix != nil && !a.unjoinedCollapsed.Get() && sid != "" && sid != state.SpaceIDHome && sid != state.SpaceIDDMs {
			a.matrix.EnsureSpaceHierarchy(sid)
		}
	})

	groups := core.NewMemoFunc(cx, func() sidebarGroups {
		_ = a.roomListRev.Get()
		_ = a.selectedSpace.Get()
		g := a.store.RoomGroupsForSpace(a.selectedSpace.Get(), stateRoomFilter(a.roomFilter.Get()), roomOrder(a.roomSort.Get()))
		out := sidebarGroups{
			serverNotices:   sidebarRoomList(g.ServerNotices),
			favourites:      sidebarRoomList(g.Favourites),
			rooms:           sidebarRoomList(g.Rooms),
			unjoined:        g.UnjoinedRooms,
			hierarchyLoaded: g.HierarchyLoaded,
			lowPriority:     sidebarRoomList(g.LowPriority),
		}
		for _, tg := range g.Tags {
			out.tags = append(out.tags, sidebarTagGroup{tag: tg.Tag, rooms: sidebarRoomList(tg.Rooms)})
		}
		for _, sg := range g.SubSpaces {
			out.subSpaces = append(out.subSpaces, sidebarSubSpace{space: sg.Space, rooms: sidebarRoomList(sg.Rooms)})
		}
		return out
	}, nil)
	noticesFn := func() []state.Room { return groups.Get().serverNotices }
	favsFn := func() []state.Room { return groups.Get().favourites }
	tagsFn := func() []sidebarTagGroup { return groups.Get().tags }
	roomsFn := func() []state.Room { return groups.Get().rooms }
	subSpacesFn := func() []sidebarSubSpace { return groups.Get().subSpaces }
	unjoinedFn := func() []state.SpaceChildRoom { return groups.Get().unjoined }
	hierarchyLoadedFn := func() bool { return groups.Get().hierarchyLoaded }
	lowPrioFn := func() []state.Room { return groups.Get().lowPriority }
	leftRooms := core.NewMemoFunc(cx, func() []state.LeftRoom {
		_ = a.roomListRev.Get()
		if a.store == nil || a.selectedSpace.Get() != state.SpaceIDHome {
			return nil
		}
		return a.store.LeftRoomList()
	}, nil)
	leftRoomsFn := leftRooms.Get

	showRailToggle := func() bool {
		return !isMatrixSpace() || a.isSpaceRailCollapsed()
	}

	return core.View{
		StyleFunc: func() core.Style {
			return core.Style{
				FlexGrow:   1,
				MinWidth:   core.Pt(0),
				Direction:  core.Column,
				PaddingEnv: core.EnvEdges{Top: core.EnvSafeArea, Right: a.leftPaneRight()},
				Background: a.roles().Sidebar,
			}
		},
		Children: []core.Node{
			// AdwHeaderBar for Space
			core.View{
				StyleFunc: func() core.Style {
					p := a.roles()
					padLeft := uiPt(core.Points(14))
					if showRailToggle() {
						padLeft = uiPt(8)
					}
					return core.Style{
						Height:         core.Pt(uiPt(48)),
						Direction:      core.Row,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifySpaceBetween,
						Padding:        core.Edges{Left: padLeft, Right: uiPt(8)},
						Gap:            uiPt(6),
						Borders:        core.Edges{Bottom: 1},
						BorderColor:    p.Hairline,
						Position:       core.Relative,
					}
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
						Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Direction: core.Column},
						Children: []core.Node{
							core.Text{
								ContentFunc:           spaceName,
								MaxLines:              1,
								MaxFontSizeMultiplier: chromeMaxFontScale,
								StyleFunc: func() core.Style {
									return core.Style{
										FontSize:   uiPt(14.5),
										FontWeight: core.FontWeightBold,
										Color:      a.roles().Text,
									}
								},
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
										StyleFunc: func() core.Style {
											return core.Style{FontSize: uiPt(11.5), Color: a.roles().TextSecondary}
										},
									}
								},
							},
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, Gap: uiPt(2)},
						Children: []core.Node{
							a.sidebarAddButton(cx),
							withTestID(
								a.adwIconButtonFunc(cx, lucide.Search, func() string { return locales.SidebarSearch(cx) }, nil, a.openGlobalSearch),
								"sidebar-search",
							),
							a.sidebarViewMenu(cx),
							core.Show{
								When: func() bool {
									sid := a.selectedSpace.Get()
									return sid != "" && sid != state.SpaceIDHome && sid != state.SpaceIDDMs
								},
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

			// Scrollable room sections.
			core.View{
				TestID: "room-sidebar-list",
				Style:  core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
				Children: []core.Node{

					core.Scroll{
						Behavior: listDismissScrollBehavior(),
						Style:    core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
						Children: []core.Node{
							core.View{
								StyleFunc: func() core.Style {
									padX := uiPt(core.Points(10))
									if a.isSinglePane() {
										padX = 0
									}
									return core.Style{
										Padding: core.Edges{Left: padX, Top: uiPt(6), Right: padX, Bottom: uiPt(12)},
										Gap:     a.sidebarListGap(),
									}
								},
								Children: []core.Node{
									a.inviteSidebarSection(cx),

									// Pinned rows: server notices, then favourites. They stay visible, so they have no header to collapse.
									core.Each(noticesFn, func(r state.Room) id.RoomID { return r.ID }, func(cx *core.Scope, item func() state.Room, _ func() int) core.Node {
										return a.roomRow(cx, item)
									}),
									core.Each(favsFn, func(r state.Room) id.RoomID { return r.ID }, func(cx *core.Scope, item func() state.Room, _ func() int) core.Node {
										return a.roomRow(cx, item)
									}),

									// One section per user-defined tag
									core.Each(tagsFn, func(g sidebarTagGroup) event.RoomTag { return g.tag }, func(cx *core.Scope, item func() sidebarTagGroup, _ func() int) core.Node {
										tag := item().tag
										collapsed := func() bool { return slices.Contains(a.collapsedTags.Get(), string(tag)) }
										return core.View{
											StyleFunc: a.sidebarSectionStyle,
											Children: []core.Node{
												a.sectionHeader(cx, tag.Name, collapsed, func(c bool) { a.setTagCollapsed(tag, c) }),
												core.Show{
													When: func() bool { return !collapsed() },
													Then: func(cx *core.Scope) core.Node {
														return core.Each(func() []state.Room { return item().rooms }, func(r state.Room) id.RoomID { return r.ID }, func(cx *core.Scope, item func() state.Room, _ func() int) core.Node {
															return a.roomRow(cx, item)
														})
													},
												},
											},
										}
									}),

									// Rooms section, left out when every room of the space sits in a sub-space group.
									// Home lists them as one timeline without a header.
									core.Show{
										When: func() bool { return len(roomsFn()) > 0 || len(subSpacesFn()) == 0 },
										Then: func(cx *core.Scope) core.Node {
											isHome := func() bool { return a.selectedSpace.Get() == state.SpaceIDHome }
											return core.View{
												StyleFunc: a.sidebarSectionStyle,
												Children: []core.Node{
													core.Show{
														When: func() bool { return !isHome() },
														Then: func(cx *core.Scope) core.Node {
															return a.sectionHeader(cx, func() string { return locales.SidebarRooms(cx) }, a.roomCollapsed.Get, a.setRoomsCollapsed)
														},
													},
													// Without a header, a divider ends the sections above.
													core.Show{
														When: func() bool {
															if !isHome() || len(roomsFn()) == 0 {
																return false
															}
															_ = a.roomListRev.Get()
															return len(favsFn()) > 0 || len(noticesFn()) > 0 || len(tagsFn()) > 0 || len(a.store.InvitesForSpace(state.SpaceIDHome, stateRoomFilter(a.roomFilter.Get()).Kind)) > 0
														},
														Then: func(cx *core.Scope) core.Node {
															return core.View{
																TestID: "home-timeline-divider",
																StyleFunc: func() core.Style {
																	marginX := uiPt(core.Points(6))
																	if a.isSinglePane() {
																		marginX = uiPt(10)
																	}
																	return core.Style{
																		Height:     core.Pt(1),
																		Background: a.roles().Hairline,
																		Margin:     edgesXY(marginX, uiPt(6)),
																	}
																},
															}
														},
													},
													core.Show{
														When: func() bool { return isHome() || !a.roomCollapsed.Get() },
														Then: func(cx *core.Scope) core.Node {
															return core.Each(roomsFn, func(r state.Room) id.RoomID { return r.ID }, func(cx *core.Scope, item func() state.Room, _ func() int) core.Node {
																return a.roomRow(cx, item)
															})
														},
													},
												},
											}
										},
									},

									// One section per first-level sub-space
									core.Each(subSpacesFn, func(g sidebarSubSpace) id.RoomID { return g.space.ID }, func(cx *core.Scope, item func() sidebarSubSpace, _ func() int) core.Node {
										collapsed := func() bool { return slices.Contains(a.collapsedSubSpaces.Get(), string(item().space.ID)) }
										return core.View{
											StyleFunc: a.sidebarSectionStyle,
											Children: []core.Node{
												a.subSpaceHeader(cx, func() state.Room { return item().space }, collapsed),
												core.Show{
													When: func() bool { return !collapsed() },
													Then: func(cx *core.Scope) core.Node {
														return core.Each(func() []state.Room { return item().rooms }, func(r state.Room) id.RoomID { return r.ID }, func(cx *core.Scope, item func() state.Room, _ func() int) core.Node {
															return a.roomRow(cx, item)
														})
													},
												},
											},
										}
									}),

									// Not Joined section (always visible in Matrix spaces; hierarchy loads lazily on expand)
									core.Show{
										When: func() bool { f := a.roomFilter.Get(); return isMatrixSpace() && !f.UnreadOnly && !f.MentionsOnly },
										Then: func(cx *core.Scope) core.Node {
											return core.View{
												StyleFunc: a.sidebarSectionStyle,
												Children: []core.Node{
													a.sectionHeader(cx, func() string { return locales.SidebarNotJoined(cx) }, a.unjoinedCollapsed.Get, a.setNotJoinedCollapsed),
													core.Show{
														When: func() bool { return !a.unjoinedCollapsed.Get() },
														Then: func(cx *core.Scope) core.Node {
															return core.Show{
																When: func() bool { return len(unjoinedFn()) > 0 },
																Then: func(cx *core.Scope) core.Node {
																	return core.Each(unjoinedFn, func(r state.SpaceChildRoom) id.RoomID { return r.ID }, func(cx *core.Scope, item func() state.SpaceChildRoom, _ func() int) core.Node {
																		return a.unjoinedRoomRow(cx, item)
																	})
																},
																Else: func(cx *core.Scope) core.Node {
																	return core.Show{
																		When: func() bool { return !hierarchyLoadedFn() && a.matrix != nil },
																		Then: func(cx *core.Scope) core.Node {
																			return core.View{
																				Style: core.Style{
																					Direction:  core.Row,
																					AlignItems: core.AlignCenter,
																					Gap:        uiPt(8),
																					Padding:    edgesXY(uiPt(10), uiPt(6)),
																				},
																				Children: []core.Node{
																					nsui.Spinner{Size: uiPt(13), LineWidth: uiPt(1.8), Tint: func() core.Color { return a.roles().TextMuted }},
																					core.Text{
																						ContentFunc: func() string { return locales.ModalLoading(cx) },
																						StyleFunc: func() core.Style {
																							return core.Style{FontSize: uiPt(12.5), Color: a.roles().TextSubtle}
																						},
																					},
																				},
																			}
																		},
																		Else: func(cx *core.Scope) core.Node {
																			return core.Text{
																				ContentFunc: func() string { return locales.SidebarNotJoinedEmpty(cx) },
																				StyleFunc: func() core.Style {
																					return core.Style{
																						Padding:  edgesXY(uiPt(10), uiPt(6)),
																						FontSize: uiPt(12.5),
																						Color:    a.roles().TextSubtle,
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
											}
										},
									},

									// Low Priority section
									core.Show{
										When: func() bool { return len(lowPrioFn()) > 0 },
										Then: func(cx *core.Scope) core.Node {
											return core.View{
												StyleFunc: a.sidebarSectionStyle,
												Children: []core.Node{
													a.sectionHeader(cx, func() string { return locales.SidebarLowPriority(cx) }, a.lowPrioCollapsed.Get, a.setLowPriorityCollapsed),
													core.Show{
														When: func() bool { return !a.lowPrioCollapsed.Get() },
														Then: func(cx *core.Scope) core.Node {
															return core.Each(lowPrioFn, func(r state.Room) id.RoomID { return r.ID }, func(cx *core.Scope, item func() state.Room, _ func() int) core.Node {
																return a.roomRow(cx, item)
															})
														},
													},
												},
											}
										},
									},

									// Left Rooms archive section (Home only)
									core.Show{
										When: func() bool { return len(leftRoomsFn()) > 0 },
										Then: func(cx *core.Scope) core.Node {
											return core.View{
												TestID:    "sidebar-left-rooms",
												StyleFunc: a.sidebarSectionStyle,
												Children: []core.Node{
													a.sectionHeader(cx, func() string { return locales.SidebarLeftRooms(cx) }, a.leftRoomsCollapsed.Get, a.setLeftRoomsCollapsed),
													core.Show{
														When: func() bool { return !a.leftRoomsCollapsed.Get() },
														Then: func(cx *core.Scope) core.Node {
															return core.Each(leftRoomsFn, func(r state.LeftRoom) id.RoomID { return r.ID }, func(cx *core.Scope, item func() state.LeftRoom, _ func() int) core.Node {
																return a.leftRoomRow(cx, item)
															})
														},
													},
												},
											}
										},
									},
								},
							},
						},
					},
				},
			},
		},
	}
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

	scrollX := core.NewSignal[core.Points](cx, 0)
	viewportW := core.NewSignal[core.Points](cx, 0)
	contentW := core.NewSignal[core.Points](cx, 0)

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
				bg := p.Fill
				hover := p.Hover
				if pill.active() {
					bg = p.Selection
					hover = p.Selection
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
				OnLayout: func(b core.Bounds) {
					viewportW.Set(b.Size.Width)
				},
				OnScroll: func(e core.ScrollEvent) {
					scrollX.Set(e.Offset.X)
					if e.Size.Width > 0 {
						viewportW.Set(e.Size.Width)
					}
					if e.ContentSize.Width > 0 {
						contentW.Set(e.ContentSize.Width)
					}
				},
				Style: core.Style{FlexShrink: core.NoShrink},
				Children: []core.Node{
					core.View{
						OnLayout: func(b core.Bounds) {
							contentW.Set(b.Size.Width)
						},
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
				When: func() bool { return scrollX.Get() > 1 },
				Then: func(*core.Scope) core.Node {
					return core.View{
						StyleFunc: func() core.Style {
							bg := a.roles().Sidebar
							return core.Style{
								Position:      core.Absolute,
								Left:          core.Pt(0),
								Top:           core.Pt(0),
								Bottom:        core.Pt(0),
								Width:         core.Pt(uiPt(20)),
								PointerEvents: core.PointerEventsNone,
								Gradients:     []core.Gradient{core.LinearGradient(90, bg, core.Transparent)},
							}
						},
					}
				},
			},
			core.Show{
				When: func() bool {
					vw := viewportW.Get()
					cw := contentW.Get()
					return vw > 0 && cw > vw+scrollX.Get()+1
				},
				Then: func(*core.Scope) core.Node {
					return core.View{
						StyleFunc: func() core.Style {
							bg := a.roles().Sidebar
							return core.Style{
								Position:      core.Absolute,
								Right:         core.Pt(0),
								Top:           core.Pt(0),
								Bottom:        core.Pt(0),
								Width:         core.Pt(uiPt(24)),
								PointerEvents: core.PointerEventsNone,
								Gradients:     []core.Gradient{core.LinearGradient(90, core.Transparent, bg)},
							}
						},
					}
				},
			},
		},
	}}}
}

// sidebarMenuTrigger is the icon button that opens a sidebar header menu.
func (a *App) sidebarMenuTrigger(svg func() *core.SVG, label func() string) core.Node {
	return core.View{
		Tooltip: a.tooltipFunc(label),
		StyleFunc: func() core.Style {
			p := a.roles()
			return core.Style{
				Width:          core.Pt(uiPt(32)),
				Height:         core.Pt(uiPt(32)),
				CornerRadius:   uiPt(7),
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				Hover:          &core.Style{Background: p.Hover},
			}
		},
		Children: []core.Node{
			core.Icon{
				SVG: svg(),
				StyleFunc: func() core.Style {
					return core.Style{FontSize: uiPt(16), Color: a.roles().TextSecondary}
				},
			},
		},
	}
}

// sidebarGroups holds the room sidebar sections of the selected rail entry.
type sidebarGroups struct {
	serverNotices   []state.Room
	favourites      []state.Room
	tags            []sidebarTagGroup
	rooms           []state.Room
	subSpaces       []sidebarSubSpace
	unjoined        []state.SpaceChildRoom
	hierarchyLoaded bool
	lowPriority     []state.Room
}

type sidebarTagGroup struct {
	tag   event.RoomTag
	rooms []state.Room
}

type sidebarSubSpace struct {
	space state.Room
	rooms []state.Room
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

// sidebarRoomList copies rooms in the store's order.
func sidebarRoomList(rooms []*state.Room) []state.Room {
	out := make([]state.Room, len(rooms))
	for i, r := range rooms {
		out[i] = *r
	}
	return out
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
			a.leaveRoomTarget.Set(space().ID)
		}),
		a.spaceChildMenuItems(func() id.RoomID { return space().ID }, func() string { return space().Name }),
	)
}

func (a *App) sidebarRowColors(selected, menuOpen bool) (bg, hoverBG, activeBG core.Color) {
	p := a.roles()
	bg = core.Transparent
	hoverBG = p.Hover
	if selected || menuOpen {
		bg = p.Active
	}
	if menuOpen {
		hoverBG = p.Active
	}
	return bg, hoverBG, p.Active
}

func (a *App) unjoinedRoomRow(cx *core.Scope, item func() state.SpaceChildRoom) core.Node {
	openPreview := func() {
		a.openUnjoinedRoom(cx, item())
	}
	// Rows are keyed by room ID, so the room stays a space or not.
	isSpace := core.Untracked(cx, func() bool { return item().IsSpace })
	menuOpen := core.NewSignal(cx, false)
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
			bg, hoverBG, activeBG := a.sidebarRowColors(a.listSelectedRoom() == item().ID, menuOpen.Get())
			return core.Style{
				Background:   bg,
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				Gap:          uiPt(9),
				Padding:      edgesXY(uiPt(10), uiPt(5)),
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
				StyleFunc: func() core.Style {
					return core.Style{
						FlexGrow:   1,
						FlexShrink: core.Shrink(1),
						MinWidth:   core.Pt(0),
						FontSize:   uiPt(13),
						FontWeight: core.FontWeightMedium,
						Color:      a.roles().TextSecondary,
					}
				},
			},
		},
	}

	return a.adwContextMenu(
		core.Style{},
		func(open bool, _ base.Reason) { menuOpen.Set(open) },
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
		return core.View{LabelFunc: label, Tooltip: a.tooltipFunc(label), Children: []core.Node{core.Icon{SVG: lucide.Shield(), StyleFunc: func() core.Style { return core.Style{FontSize: uiPt(14), Color: a.roles().TextSecondary} }}}}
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

func (a *App) roomRow(cx *core.Scope, item func() state.Room) core.Node {
	isSelected := func() bool { return a.listSelectedRoom() == item().ID }
	menuOpen := core.NewSignal(cx, false)

	// Mixed-script text can measure differently when bold changes where it
	// truncates. Reserve each line independently of the visible glyphs.
	textStyle := func(size, height core.Points) core.Style {
		return core.Style{
			FlexGrow:   1,
			FlexShrink: core.Shrink(1),
			MinWidth:   core.Pt(0),
			Height:     core.Pt(height * core.Points(cx.Env().FontScale())),
			FontSize:   size,
		}
	}

	row := core.View{
		OnPress: func(core.PressEvent) { a.openRoom(item().ID) },
		StyleFunc: func() core.Style {
			bg, hoverBG, activeBG := a.sidebarRowColors(isSelected(), menuOpen.Get())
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
									s := textStyle(uiPt(14.5), uiPt(22))
									s.Color = a.roles().Text
									s.FontWeight = core.FontWeightSemibold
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
										StyleFunc: func() core.Style {
											return core.Style{
												FlexShrink: core.NoShrink,
												FontSize:   uiPt(11),
												Color:      a.roles().TextSubtle,
											}
										},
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
										if draft := a.roomListDraft(r.ID); draft != "" {
											return prependInline(markdownPreviewDocument(draft, p.Sidebar, bodyColor), textview.Custom{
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
									s := textStyle(uiPt(12.5), uiPt(19))
									if r := item(); r.IsUnread() {
										s.Color = a.roles().TextSecondary
									} else {
										s.Color = a.roles().TextMuted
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
																StyleFunc: func() core.Style {
																	return core.Style{
																		FontSize:   uiPt(15),
																		Color:      a.roles().Accent,
																		FlexShrink: core.NoShrink,
																	}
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
														StyleFunc: func() core.Style {
															return core.Style{
																Width:        core.Pt(uiPt(8)),
																Height:       core.Pt(uiPt(8)),
																CornerRadius: uiPt(999),
																Background:   a.roles().Accent,
																FlexShrink:   core.NoShrink,
															}
														},
													}
												},
												Else: func(*core.Scope) core.Node {
													return core.Show{
														When: func() bool { it := item(); return a.displayNotifyLevel(it.ID, it.NotifyLevel) == state.RoomNotifyMute },
														Then: func(*core.Scope) core.Node {
															return core.Icon{
																SVG: lucide.BellOff(),
																StyleFunc: func() core.Style {
																	return core.Style{
																		FontSize:   uiPt(12.5),
																		Color:      a.roles().TextSubtle,
																		Opacity:    core.Alpha(0.6),
																		FlexShrink: core.NoShrink,
																	}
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
		func(open bool, _ base.Reason) { menuOpen.Set(open) },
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
				a.leaveRoomTarget.Set(rid)
			}
		}),
	)
}

func (a *App) userBar(cx *core.Scope) core.Node {
	userID := func() string {
		_ = a.rev.Get()
		var s string
		if a.store != nil {
			a.store.WithRLock(func(st *state.Store) { s = string(st.Account.UserID) })
		}
		return s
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
			return core.Style{
				Height:         core.Pt(h),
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
				a.adwContextMenuDestructiveItemFunc(lucide.LogOut, func() string { return locales.CommonLogOut(cx) }, func() {
					a.logoutOpen.Set(true)
				}),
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
										StyleFunc: func() core.Style {
											p := a.roles()
											return core.Style{
												Position:      core.Absolute,
												Top:           core.Pt(uiPt(4)),
												Right:         core.Pt(uiPt(4)),
												Width:         core.Pt(uiPt(8)),
												Height:        core.Pt(uiPt(8)),
												CornerRadius:  uiPt(4),
												Background:    p.Accent,
												BorderWidth:   uiPt(1.5),
												BorderColor:   p.Rail,
												PointerEvents: core.PointerEventsNone,
											}
										},
									}, "sidebar-update-badge")
								},
							},
						},
					},
					a.adwIconButtonFunc(cx, lucide.Settings, func() string { return locales.SidebarAccountSettings(cx) }, a.settingsOpen.Get, func() {
						a.openSettings()
					}),
				},
			},
		},
	}
}
