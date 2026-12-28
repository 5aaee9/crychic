// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"cmp"
	"slices"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/base/dragdrop"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/mobile"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"

	"crychic/assets"
	"crychic/internal/locales"
	"crychic/internal/state"
)

func (a *App) spaceRail(cx *core.Scope) core.Node {
	spacesFn := func() []state.Space {
		_ = a.rev.Get()
		var out []state.Space
		a.store.WithRLock(func(st *state.Store) {
			out = append(out, st.Spaces...)
		})
		return out
	}
	spaceInvitesFn := func() []state.Invite {
		_ = a.rev.Get()
		return a.store.SpaceInvites()
	}
	virtualSpacesFn := func() []state.Space {
		sp := spacesFn()
		if len(sp) > 2 {
			return sp[:2]
		}
		return sp
	}
	drag := &spaceRailDrag{
		a:  a,
		cx: cx,
		spaces: func() []state.Space {
			sp := spacesFn()
			if len(sp) > 2 {
				return sp[2:]
			}
			return nil
		},
		order: core.NewSignalFunc(cx, nil, func(x, y []id.RoomID) bool {
			return (x == nil) == (y == nil) && slices.Equal(x, y)
		}),
		dragging: core.NewSignal[id.RoomID](cx, ""),
	}
	matrixSpacesFn := drag.shown
	prevSpace := core.Untracked(cx, a.selectedSpace.Get)
	cx.Effect(func() {
		cur := a.selectedSpace.Get()
		cx.Untrack(func() {
			if cur == prevSpace {
				return
			}
			prevSpace = cur
			if drag.dragging.GetUntracked() != "" || cx.Env().ReduceMotion() {
				return
			}
			cx.AnimateLayout(motionIndicatorLayoutAnim())
		})
	})

	return dragdrop.Area{
		Children: []core.Node{core.View{
			StyleFunc: func() core.Style {
				p := a.roles()
				return core.Style{
					Width:       core.Pt(core.Insets(cx).Left + uiPt(spaceRailWidth)),
					Height:      core.Pct(100),
					PaddingEnv:  core.EnvEdges{Top: core.EnvSafeArea, Left: core.EnvSafeArea},
					Background:  p.Rail,
					Borders:     core.Edges{Right: 1},
					BorderColor: p.Hairline,
				}
			},
			Children: []core.Node{core.Scroll{Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)}, Children: []core.Node{
				core.View{
					Style: core.Style{
						Padding:    edgesXY(0, uiPt(10)),
						Gap:        uiPt(8),
						AlignItems: core.AlignCenter,
					},
					Children: []core.Node{
						core.Each(virtualSpacesFn, func(sp state.Space) id.RoomID { return sp.ID }, func(cx *core.Scope, item func() state.Space, _ func() int) core.Node {
							return a.virtualSpaceRailButton(cx, item)
						}),
						// Subtle divider after Home + DMs when spaces or space invites follow
						core.Show{
							When: func() bool { return len(spaceInvitesFn()) > 0 || len(matrixSpacesFn()) > 0 },
							Then: func(cx *core.Scope) core.Node {
								return core.View{
									StyleFunc: func() core.Style {
										return core.Style{
											Width:      core.Pt(uiPt(24)),
											Height:     core.Pt(1),
											Background: a.roles().Border,
											Margin:     edgesXY(0, uiPt(2)),
										}
									},
								}
							},
						},
						core.Each(spaceInvitesFn, func(inv state.Invite) id.RoomID { return inv.RoomID }, func(cx *core.Scope, item func() state.Invite, _ func() int) core.Node {
							return a.spaceInviteRailButton(cx, item)
						}),
						core.Show{
							When: func() bool { return len(matrixSpacesFn()) > 0 },
							Then: drag.list,
						},
						a.spaceRailActionButtons(cx),
					},
				},
			}}},
		}}}
}

// spaceRailActionButtons places direct Create Space and Join Room or Space
// buttons at the bottom of the space rail.
func (a *App) spaceRailActionButtons(cx *core.Scope) core.Node {
	railBtn := func(testID string, svg func() *core.SVG, label func() string, onPress func()) core.Node {
		return core.View{
			TestID:    testID,
			Role:      core.RoleButton,
			LabelFunc: label,
			Tooltip:   a.tooltipFunc(label),
			OnPress:   func(core.PressEvent) { onPress() },
			StyleFunc: func() core.Style {
				p := a.roles()
				return core.Style{
					Width:          core.Pt(uiPt(40)),
					Height:         core.Pt(uiPt(40)),
					CornerRadius:   uiPt(10),
					Background:     core.Transparent,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					Cursor:         core.CursorPointer,
					Hover:          &core.Style{Background: p.Hover},
					Active:         &core.Style{Background: p.Active},
					Transition:     motionTransitionBg(),
				}
			},
			Children: []core.Node{
				core.Icon{
					SVG: svg(),
					StyleFunc: func() core.Style {
						return core.Style{FontSize: uiPt(18), Color: a.roles().TextMuted}
					},
				},
			},
		}
	}

	return core.Group{
		core.Show{
			When: func() bool { return !a.isGuestAccount() },
			Then: func(cx *core.Scope) core.Node {
				return railBtn(
					"space-rail-create",
					lucide.FolderPlus,
					func() string { return locales.CreateSpaceTitle(cx) },
					func() { a.openCreateRoom(createRoomTarget{Space: true}) },
				)
			},
		},
		railBtn(
			"space-rail-join",
			lucide.Compass,
			func() string { return locales.SpaceRailJoin(cx) },
			a.openRoomDirectory,
		),
	}
}

// virtualSpaceRailButton wraps Home or DMs with its rail menu.
func (a *App) virtualSpaceRailButton(cx *core.Scope, item func() state.Space) core.Node {
	sid := core.Untracked(cx, func() id.RoomID { return item().ID })
	return a.adwContextMenu(
		core.Style{},
		nil,
		a.spaceRailButton(cx, item),
		a.spaceMarkReadMenu(cx, sid, false),
	)
}

func (a *App) spaceRailButton(cx *core.Scope, item func() state.Space) core.Node {
	isSelected := func() bool { return a.selectedSpace.Get() == item().ID }

	// Read the stable space kind once when mounting this rail button so switching
	// spaces or receiving sync updates never tears down the button's icon/avatar.
	kind := core.Untracked(cx, func() state.SpaceKind { return item().Kind })
	var contentNode core.Node
	switch kind {
	case state.SpaceHome:
		contentNode = core.Icon{
			SVGFunc: func() *core.SVG {
				if isSelected() {
					return assets.HouseSolid()
				}
				return lucide.House()
			},
			StyleFunc: func() core.Style {
				p := a.roles()
				c := p.TextMuted
				if isSelected() {
					c = p.Text
				}
				return core.Style{FontSize: uiPt(19), Color: c}
			},
		}
	case state.SpaceDMs:
		contentNode = core.Icon{
			SVGFunc: func() *core.SVG {
				if isSelected() {
					return assets.UsersSolid()
				}
				return lucide.Users()
			},
			StyleFunc: func() core.Style {
				p := a.roles()
				c := p.TextMuted
				if isSelected() {
					c = p.Text
				}
				return core.Style{FontSize: uiPt(18), Color: c}
			},
		}
	default:
		contentNode = a.adwAvatar(
			cx,
			func() id.ContentURIString { return item().AvatarMXC },
			func() string { return item().Abbr },
			func() int { return item().ColorIndex },
			uiPt(40), uiPt(10), uiPt(14),
		)
	}

	btn := core.View{
		Style: core.Style{
			Width:          core.Pt(uiPt(60)),
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			Position:       core.Relative,
		},
		Children: []core.Node{
			// Left edge active pill indicator
			core.Show{
				When: isSelected,
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						TestID:  "space-rail-active-indicator",
						MatchID: "space-rail-active",
						StyleFunc: func() core.Style {
							return core.Style{
								Position:     core.Absolute,
								Left:         core.Pt(0),
								Width:        core.Pt(uiPt(3)),
								Height:       core.Pt(uiPt(22)),
								CornerRadius: uiPt(3),
								Background:   a.roles().Accent,
							}
						},
					}
				},
			},
			core.View{
				LabelFunc: func() string { return a.spaceDisplayName(cx, item()) },
				Tooltip:   a.tooltipFunc(func() string { return a.spaceDisplayName(cx, item()) }),
				OnPress:   func(core.PressEvent) { a.selectSpace(item().ID) },
				StyleFunc: func() core.Style {
					p := a.roles()
					sp := item()
					active := isSelected()
					bg := core.Transparent
					if sp.Kind != state.SpaceMatrix {
						if active {
							bg = p.Selection
						} else {
							bg = p.Hover
						}
					}
					st := core.Style{
						Width:          core.Pt(uiPt(40)),
						Height:         core.Pt(uiPt(40)),
						CornerRadius:   uiPt(10),
						Background:     bg,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
						Position:       core.Relative,
						Cursor:         core.CursorPointer,
						Transition:     motionTransitionBgOpacity(),
					}
					if !active {
						if sp.Kind == state.SpaceMatrix {
							st.Hover = &core.Style{Opacity: core.Alpha(0.9)}
						} else {
							st.Hover = &core.Style{Background: p.Active}
						}
					}
					return st
				},
				Children: []core.Node{
					contentNode,
					// Unread dot
					core.Show{
						When: func() bool { return item().HasUnread && !isSelected() && !a.spaceReadBusy(item().ID) },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								StyleFunc: func() core.Style {
									p := a.roles()
									return core.Style{
										Position:     core.Absolute,
										Right:        core.Pt(uiPt(-2)),
										Bottom:       core.Pt(uiPt(-2)),
										Width:        core.Pt(uiPt(10)),
										Height:       core.Pt(uiPt(10)),
										CornerRadius: uiPt(999),
										Background:   p.Accent,
										BorderWidth:  uiPt(2),
										BorderColor:  p.Rail,
									}
								},
							}
						},
					},
					// Mark as Read progress takes the unread dot's place.
					core.Show{
						When: func() bool { return a.spaceReadBusy(item().ID) },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								TestID: "space-read-progress",
								StyleFunc: func() core.Style {
									p := a.roles()
									return core.Style{
										Position:       core.Absolute,
										Right:          core.Pt(uiPt(-3)),
										Bottom:         core.Pt(uiPt(-3)),
										Width:          core.Pt(uiPt(16)),
										Height:         core.Pt(uiPt(16)),
										CornerRadius:   uiPt(999),
										Background:     p.Rail,
										AlignItems:     core.AlignCenter,
										JustifyContent: core.JustifyCenter,
									}
								},
								Children: []core.Node{
									nsui.Spinner{Size: uiPt(12), LineWidth: uiPt(2), Tint: func() core.Color { return a.roles().Accent }},
								},
							}
						},
					},
				},
			},
		},
	}
	return btn
}

// spaceRailDrag reorders the rail's Matrix spaces by drag or menu. order is
// the order the rail shows while a drag runs or a move is being saved, and
// nil otherwise.
type spaceRailDrag struct {
	a        *App
	cx       *core.Scope
	spaces   func() []state.Space
	order    *core.Signal[[]id.RoomID]
	dragging *core.Signal[id.RoomID]
	// before is order as the drag started, which a cancel puts back.
	before []id.RoomID
	from   int
	saving int
}

// railSpaceData is a dragged space, typed so no other target takes it.
type railSpaceData id.RoomID

func (r *spaceRailDrag) shown() []state.Space {
	sp := r.spaces()
	order := r.order.Get()
	if order == nil {
		return sp
	}
	rank := make(map[id.RoomID]int, len(order))
	for i, sid := range order {
		rank[sid] = i
	}
	// Spaces joined mid-drag go last; ones that left drop out.
	out := slices.Clone(sp)
	slices.SortStableFunc(out, func(x, y state.Space) int {
		rx, okx := rank[x.ID]
		ry, oky := rank[y.ID]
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

func (r *spaceRailDrag) shownIDs() []id.RoomID {
	var ids []id.RoomID
	for _, sp := range core.Untracked(r.cx, r.shown) {
		ids = append(ids, sp.ID)
	}
	return ids
}

func (r *spaceRailDrag) start(sid id.RoomID) {
	r.before = r.order.GetUntracked()
	ids := r.shownIDs()
	r.from = slices.Index(ids, sid)
	r.order.Set(ids)
	r.dragging.Set(sid)
}

// enter puts the dragged space in to's place, so the rail shows where a
// drop lands.
func (r *spaceRailDrag) enter(to id.RoomID) {
	sid := r.dragging.GetUntracked()
	if sid == "" || sid == to {
		return
	}
	order := slices.Clone(r.order.GetUntracked())
	from, at := slices.Index(order, sid), slices.Index(order, to)
	if from < 0 || at < 0 || from == at {
		return
	}
	order = slices.Insert(slices.Delete(order, from, from+1), at, sid)
	r.order.Set(order)
	mobile.PlayHaptic(r.cx, mobile.HapticSelection)
}

func (r *spaceRailDrag) drop() {
	sid := r.dragging.GetUntracked()
	if sid == "" {
		return
	}
	to := slices.Index(r.order.GetUntracked(), sid)
	r.dragging.Set("")
	if to < 0 || to == r.from {
		r.restore()
		return
	}
	r.save(sid, to)
}

// end follows every drag; after a drop there is nothing left to undo.
func (r *spaceRailDrag) end() {
	if r.dragging.GetUntracked() == "" {
		return
	}
	r.dragging.Set("")
	r.restore()
}

func (r *spaceRailDrag) restore() {
	r.order.Set(r.before)
	r.before = nil
	r.settle()
}

// move is the menu's reorder, shown at once like a drop.
func (r *spaceRailDrag) move(sid id.RoomID, by int) {
	order := r.shownIDs()
	from := slices.Index(order, sid)
	to := from + by
	if from < 0 || to < 0 || to >= len(order) {
		return
	}
	order = slices.Insert(slices.Delete(order, from, from+1), to, sid)
	r.order.Set(order)
	r.save(sid, to)
}

// save keeps the shown order until the move settles, so the rail does not
// flash back before the store has the new orders.
func (r *spaceRailDrag) save(sid id.RoomID, to int) {
	r.saving++
	r.a.reorderTopLevelSpaceThen(sid, to, func() {
		r.saving--
		r.settle()
	})
}

func (r *spaceRailDrag) settle() {
	if r.saving == 0 && r.dragging.GetUntracked() == "" {
		r.order.Set(nil)
	}
}

func (r *spaceRailDrag) accept(data any) bool {
	_, ok := data.(railSpaceData)
	return ok
}

// list is the rail's Matrix spaces. Its own target takes drops that land in
// the gaps between them.
func (r *spaceRailDrag) list(cx *core.Scope) core.Node {
	return dragdrop.Target{
		View: core.View{
			Style: core.Style{Gap: uiPt(8), AlignItems: core.AlignCenter},
			Children: []core.Node{
				core.Each(r.shown, func(sp state.Space) id.RoomID { return sp.ID }, func(cx *core.Scope, item func() state.Space, index func() int) core.Node {
					return r.button(cx, item, index)
				}),
			},
		},
		Accept: r.accept,
		OnDrop: func(dragdrop.Event) { r.drop() },
	}
}

func (r *spaceRailDrag) button(cx *core.Scope, item func() state.Space, index func() int) core.Node {
	a := r.a
	sid := core.Untracked(cx, func() id.RoomID { return item().ID })
	menuOpen := core.NewSignal(cx, false)
	menu := a.adwContextMenu(
		core.Style{},
		func(open bool, _ base.Reason) { menuOpen.Set(open) },
		a.spaceRailButton(cx, item),
		a.spaceMarkReadMenu(cx, sid, true),
		a.adwContextMenuItemFunc(lucide.Info, func() string { return locales.SpaceDetails(cx) }, func() {
			a.openDetails(cx, sid)
		}),
		a.adwContextMenuItemFunc(lucide.Copy, func() string { return locales.SpaceCopyID(cx) }, func() {
			cx.SetClipboard(string(sid))
			a.showToast(locales.SpaceCopiedID(cx))
		}),
		a.adwContextMenuItemFunc(lucide.Flag, func() string { return locales.ReportSpace(cx) }, func() {
			a.openReportRoom(sid, true)
		}),
		core.Show{
			When: func() bool { return len(r.shown()) > 1 },
			Then: func(cx *core.Scope) core.Node {
				return core.Group{
					a.adwContextMenuSeparator(),
					core.Show{
						When: func() bool { return index() > 0 },
						Then: func(cx *core.Scope) core.Node {
							return a.adwContextMenuItemFunc(lucide.ArrowUp, func() string { return locales.SpaceMoveUp(cx) }, func() { r.move(sid, -1) })
						},
					},
					core.Show{
						When: func() bool { return index() < len(r.shown())-1 },
						Then: func(cx *core.Scope) core.Node {
							return a.adwContextMenuItemFunc(lucide.ArrowDown, func() string { return locales.SpaceMoveDown(cx) }, func() { r.move(sid, 1) })
						},
					},
				}
			},
		},
	)
	menu.Open = menuOpen.Get
	return dragdrop.Target{
		View: core.View{Children: []core.Node{
			dragdrop.Source{
				Activation: dragActivation(cx),
				View: core.View{
					DelayLongPress: touchDragHoldDelay,
					StyleFunc: func() core.Style {
						if r.dragging.Get() == sid {
							return core.Style{Opacity: core.Alpha(0.35)}
						}
						return core.Style{}
					},
					// While a drag runs, the spaces it passes over show no hover.
					Children: []core.Node{core.View{
						StyleFunc: func() core.Style {
							if r.dragging.Get() != "" {
								return core.Style{PointerEvents: core.PointerEventsNone}
							}
							return core.Style{}
						},
						Children: []core.Node{menu},
					}},
				},
				Data:    func() any { return railSpaceData(sid) },
				Preview: func(any) core.Node { return a.spaceRailDragPreview(item) },
				OnStart: func(any) {
					menuOpen.Set(false)
					r.start(sid)
				},
				OnEnd: func(dragdrop.Result) { r.end() },
			},
		}},
		Accept:  r.accept,
		OnEnter: func(dragdrop.Event) { r.enter(sid) },
		OnDrop:  func(dragdrop.Event) { r.drop() },
	}
}

// spaceRailDragPreview is the space's avatar following the pointer in a drag.
func (a *App) spaceRailDragPreview(item func() state.Space) core.Node {
	return core.View{
		TestID: "space-rail-drag-preview",
		Style: core.Style{
			Width:        core.Pt(uiPt(40)),
			Height:       core.Pt(uiPt(40)),
			CornerRadius: uiPt(10),
		},
		Children: []core.Node{core.Dynamic(func(cx *core.Scope) core.Node {
			return a.adwAvatar(
				cx,
				func() id.ContentURIString { return item().AvatarMXC },
				func() string { return item().Abbr },
				func() int { return item().ColorIndex },
				uiPt(40), uiPt(10), uiPt(14),
			)
		})},
	}
}

func (a *App) spaceInviteRailButton(cx *core.Scope, item func() state.Invite) core.Node {
	isSelected := func() bool { return a.selectedInvite.Get() == item().RoomID }

	return core.View{
		Style: core.Style{
			Width:          core.Pt(uiPt(60)),
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			Position:       core.Relative,
		},
		Children: []core.Node{
			core.Show{
				When: isSelected,
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						StyleFunc: func() core.Style {
							return core.Style{
								Position:     core.Absolute,
								Left:         core.Pt(0),
								Width:        core.Pt(uiPt(3)),
								Height:       core.Pt(uiPt(22)),
								CornerRadius: uiPt(3),
								Background:   a.roles().Accent,
							}
						},
					}
				},
			},
			core.View{
				LabelFunc: func() string { return locales.SpaceInviteLabel(cx, item().Name) },
				Tooltip:   a.tooltipFunc(func() string { return locales.SpaceInviteTooltip(cx, item().Name) }),
				OnPress:   func(core.PressEvent) { a.selectInvite(item().RoomID) },
				StyleFunc: func() core.Style {
					st := core.Style{
						Width:          core.Pt(uiPt(40)),
						Height:         core.Pt(uiPt(40)),
						CornerRadius:   uiPt(10),
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
						Position:       core.Relative,
					}
					if !isSelected() {
						st.Hover = &core.Style{Opacity: core.Alpha(0.9)}
					}
					return st
				},
				Children: []core.Node{
					a.adwAvatar(
						cx,
						func() id.ContentURIString { return a.inviteAvatarMXC(item()) },
						func() string { return item().Abbr },
						func() int { return item().ColorIndex },
						uiPt(40), uiPt(10), uiPt(14),
					),
					core.Show{
						When: func() bool { return !isSelected() },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								StyleFunc: func() core.Style {
									p := a.roles()
									return core.Style{
										Position:     core.Absolute,
										Right:        core.Pt(uiPt(-2)),
										Bottom:       core.Pt(uiPt(-2)),
										Width:        core.Pt(uiPt(10)),
										Height:       core.Pt(uiPt(10)),
										CornerRadius: uiPt(999),
										Background:   p.Accent,
										BorderWidth:  uiPt(2),
										BorderColor:  p.Rail,
									}
								},
							}
						},
					},
				},
			},
		},
	}
}
