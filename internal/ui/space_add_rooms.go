// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

// addSpaceChild lists the joined room childID in spaceID.
func (a *App) addSpaceChild(ctx context.Context, spaceID, childID id.RoomID) error {
	if a.addSpaceChildHook != nil {
		return a.addSpaceChildHook(ctx, spaceID, childID)
	}
	if a.matrix == nil {
		return matrix.ErrClientUnavailable
	}
	return a.matrix.AddSpaceChild(ctx, spaceID, childID)
}

// addSpaceRoomsDialog lists the user's joined rooms that the space does not
// list yet, each with a button that adds it.
func (a *App) addSpaceRoomsDialog(cx *core.Scope) core.Node {
	query := core.NewSignal(cx, "")
	// listed holds the space's rooms when the dialog opened. Rooms added
	// while it is open stay in the list, marked as added.
	// Each update stores a new map, so every update notifies.
	newSet := func() *core.Signal[map[id.RoomID]bool] {
		return core.NewSignalFunc(cx, map[id.RoomID]bool{}, func(x, y map[id.RoomID]bool) bool { return false })
	}
	listed, added, pending := newSet(), newSet(), newSet()
	var gen uint64

	cx.Effect(func() {
		spaceID := a.addSpaceRoomsTarget.Get()
		cx.Untrack(func() {
			gen++
			query.Set("")
			added.Set(map[id.RoomID]bool{})
			pending.Set(map[id.RoomID]bool{})
			current := map[id.RoomID]bool{}
			a.store.WithRLock(func(st *state.Store) {
				for _, cid := range st.SpaceEdges[spaceID] {
					current[cid] = true
				}
			})
			listed.Set(current)
		})
	})

	roomsMemo := core.NewMemoFunc(cx, func() []state.Room {
		_ = a.rev.Get()
		spaceID := a.addSpaceRoomsTarget.Get()
		skip := listed.Get()
		var rooms []state.Room
		a.store.WithRLock(func(st *state.Store) {
			for _, r := range st.Rooms {
				if r != nil && r.DMUserID == "" && !r.IsServerNotice {
					rooms = append(rooms, *r)
				}
			}
		})
		return roomsMatching(rooms, query.Get(), func(rid id.RoomID) bool { return rid != spaceID && !skip[rid] })
	}, nil)
	roomAt := func(i int) (state.Room, bool) {
		rooms := roomsMemo.Get()
		if i < 0 || i >= len(rooms) {
			return state.Room{}, false
		}
		return rooms[i], true
	}
	isAdded := func(rid id.RoomID) bool {
		if added.Get()[rid] {
			return true
		}
		_ = a.rev.Get()
		spaceID := a.addSpaceRoomsTarget.Get()
		var inSpace bool
		a.store.WithRLock(func(st *state.Store) {
			for _, cid := range st.SpaceEdges[spaceID] {
				if cid == rid {
					inSpace = true
					break
				}
			}
		})
		return inSpace
	}
	setIn := func(sig *core.Signal[map[id.RoomID]bool], rid id.RoomID, on bool) {
		next := make(map[id.RoomID]bool, len(sig.GetUntracked())+1)
		for k, v := range sig.GetUntracked() {
			next[k] = v
		}
		if on {
			next[rid] = true
		} else {
			delete(next, rid)
		}
		sig.Set(next)
	}
	add := func(room state.Room) {
		spaceID := a.addSpaceRoomsTarget.GetUntracked()
		if spaceID == "" || pending.GetUntracked()[room.ID] || core.Untracked(cx, func() bool { return isAdded(room.ID) }) {
			return
		}
		setIn(pending, room.ID, true)
		myGen := gen
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			err := a.addSpaceChild(ctx, spaceID, room.ID)
			cx.Post(func() {
				if gen != myGen {
					return
				}
				setIn(pending, room.ID, false)
				if err != nil {
					a.showToast(locales.SpaceAddRoomFailed(cx, room.Name, formatMatrixError(locales.For(cx), err)))
					return
				}
				setIn(added, room.ID, true)
			})
		}()
	}

	searchRef := new(core.Ref)
	searchBox := core.View{
		NoFocus: true,
		OnPress: func(core.PressEvent) { searchRef.Focus() },
		StyleFunc: func() core.Style {
			p := a.palette()
			return core.Style{
				Height:       core.Pt(32),
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				Gap:          7,
				Padding:      edgesXY(10, 0),
				CornerRadius: 8,
				Background:   p.EntryBG,
				BorderWidth:  1,
				BorderColor:  p.Hairline,
			}
		},
		Children: []core.Node{
			core.Icon{
				SVG: lucide.Search(),
				StyleFunc: func() core.Style {
					return core.Style{FontSize: 13.5, Color: a.palette().Overlay0}
				},
			},
			core.Input{
				Ref:             searchRef,
				AutoFocus:       true,
				TestID:          "space-add-rooms-search",
				Value:           query.Get,
				PlaceholderFunc: func() string { return locales.ModalForwardSearchPlaceholder(cx) },
				OnChange:        func(s string) { query.Set(s) },
				StyleFunc: func() core.Style {
					return core.Style{FlexGrow: 1, FontSize: 13, Color: a.palette().Text}
				},
			},
		},
	}

	// The action area is as large as the Add button.
	const actionWidth, actionHeight = 76, 34
	list := core.List{
		TestID:        "space-add-rooms-list",
		Style:         core.Style{FlexGrow: 1, MinHeight: core.Pt(0), Padding: edgesXY(10, 4)},
		EstimatedSize: 44,
		Count:         func() int { return len(roomsMemo.Get()) },
		Key: func(i int) any {
			if r, ok := roomAt(i); ok {
				return string(r.ID)
			}
			return i
		},
		Row: func(cx *core.Scope, row core.ListRow) core.Node {
			item := func() state.Room {
				r, _ := roomAt(row.Index())
				return r
			}
			done := func() bool { return isAdded(item().ID) }
			busy := func() bool { return pending.Get()[item().ID] }
			return core.View{
				LabelFunc: func() string { return item().Name },
				Style: core.Style{
					Direction:    core.Row,
					AlignItems:   core.AlignCenter,
					Gap:          10,
					Padding:      edgesXY(8, 6),
					CornerRadius: 8,
				},
				Children: []core.Node{
					a.adwAvatar(cx,
						func() id.ContentURIString { return item().AvatarMXC },
						func() string { return item().Abbr },
						func() int { return item().ColorIndex },
						32, 999, 13),
					core.Text{
						ContentFunc:   func() string { return item().Name },
						MaxLines:      1,
						EllipsizeMode: core.EllipsizeTail,
						StyleFunc: func() core.Style {
							return core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), FontSize: 13.5, FontWeight: core.FontWeightMedium, Color: a.palette().Text}
						},
					},
					// The action keeps one width so the row does not move as it changes.
					core.View{
						Style: core.Style{Width: core.Pt(actionWidth), Height: core.Pt(actionHeight), FlexShrink: core.NoShrink, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
						Children: []core.Node{
							core.Show{
								When: done,
								Then: func(cx *core.Scope) core.Node {
									return core.View{
										Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4},
										Children: []core.Node{
											core.Icon{SVG: lucide.Check(), StyleFunc: func() core.Style { return core.Style{FontSize: 14, Color: a.palette().Subtext1} }},
											core.Text{
												ContentFunc: func() string { return locales.SpaceAddRoomsAdded(cx) },
												StyleFunc:   func() core.Style { return core.Style{FontSize: 13, Color: a.palette().Subtext1} },
											},
										},
									}
								},
								Else: func(cx *core.Scope) core.Node {
									return core.Show{
										When: busy,
										Then: func(cx *core.Scope) core.Node {
											return nsui.Spinner{Size: 14, LineWidth: 1.8, Tint: func() core.Color { return a.palette().Subtext1 }}
										},
										Else: func(cx *core.Scope) core.Node {
											return core.View{
												TestID: "space-add-room",
												Children: []core.Node{
													a.adwCompactButton(cx, func() string { return locales.SpaceAddRoomsAdd(cx) }, adwButtonRegular, func() { add(item()) }),
												},
											}
										},
									}
								},
							},
						},
					},
				},
			}
		},
	}

	listArea := core.Show{
		When: func() bool { return len(roomsMemo.Get()) == 0 },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
				Children: []core.Node{
					core.Text{
						ContentFunc: func() string { return locales.SpaceAddRoomsEmpty(cx) },
						StyleFunc:   func() core.Style { return core.Style{FontSize: 13, Color: a.palette().Overlay1} },
					},
				},
			}
		},
		Else: func(cx *core.Scope) core.Node { return list },
	}

	closeDialog := func() { a.addSpaceRoomsTarget.Set("") }
	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return a.addSpaceRoomsTarget.Get() != "" },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closeDialog()
			}
		},
		TitleFunc: func() string { return locales.SpaceAddRoomsTitle(cx) },
		Width:     420,
		Height:    520,
		Body: []core.Node{
			core.View{
				Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
				Children: []core.Node{
					core.View{Style: core.Style{Padding: core.Edges{Left: 16, Top: 12, Right: 16, Bottom: 6}}, Children: []core.Node{searchBox}},
					listArea,
				},
			},
		},
		Footer: []core.Node{
			a.adwCompactButton(cx, func() string { return locales.CommonClose(cx) }, adwButtonRegular, closeDialog),
		},
	})
}
