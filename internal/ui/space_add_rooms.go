// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/matrix/mxerr"
	"crychic/internal/state"
)

// addSpaceChild lists the joined room childID in spaceID. With admitMembers,
// members of the space may then join the room without an invite.
func (a *App) addSpaceChild(ctx context.Context, svc *matrix.Service, spaceID, childID id.RoomID, admitMembers bool) error {
	if a.addSpaceChildHook != nil {
		return a.addSpaceChildHook(ctx, spaceID, childID, admitMembers)
	}
	if svc == nil {
		return mxerr.ErrClientUnavailable
	}
	return svc.AddSpaceChild(ctx, spaceID, childID, admitMembers)
}

// addToSpaceMenuItem opens the dialog that adds a room to spaces. It is built
// when the menu opens and shows only when the user may add the room to a space.
func (a *App) addToSpaceMenuItem(room func() state.Room) core.Node {
	return core.Func(func(cx *core.Scope) core.Node {
		can := core.NewMemo(cx, func() bool {
			_ = a.rev.Get()
			r := room()
			if r.ID == "" || r.DMUserID != "" || r.IsServerNotice() {
				return false
			}
			var spaces []id.RoomID
			a.store.WithRLock(func(st *state.Store) {
				for sid, sr := range st.Rooms {
					if sr != nil && sr.IsSpace && sid != r.ID {
						spaces = append(spaces, sid)
					}
				}
			})
			return slices.ContainsFunc(spaces, a.canEditSpaceChildren)
		})
		return core.Show{
			When: can.Get,
			Then: func(cx *core.Scope) core.Node {
				return a.adwContextMenuItemFunc(lucide.FolderPlus, func() string { return locales.RoomAddToSpace(cx) }, func() {
					a.spaceLinkTarget.Set(spaceLinkTarget{Room: core.Untracked(cx, room).ID})
				})
			},
		}
	})
}

// spaceLinkTarget opens the dialog that adds rooms to spaces. With Space set
// it lists the rooms to add to that space; with Room set it lists the spaces
// to add that room to.
type spaceLinkTarget struct {
	Space id.RoomID
	Room  id.RoomID
}

func (t spaceLinkTarget) open() bool { return t != spaceLinkTarget{} }

// link returns the space and the room that adding candidate pairs.
func (t spaceLinkTarget) link(candidate id.RoomID) (spaceID, childID id.RoomID) {
	if t.Space != "" {
		return t.Space, candidate
	}
	return candidate, t.Room
}

// linkedLocked reports whether the store lists the link candidate makes.
func (t spaceLinkTarget) linkedLocked(st *state.Store, candidate id.RoomID) bool {
	spaceID, childID := t.link(candidate)
	return slices.Contains(st.SpaceEdges[spaceID], childID)
}

// spaceLinkDialog lists the candidates of a spaceLinkTarget that are not
// linked yet, each with a button that adds the link.
func (a *App) spaceLinkDialog(cx *core.Scope) core.Node {
	query := core.NewSignal(cx, "")
	// listed holds the candidates already linked when the dialog opened.
	// Those added while it is open stay in the list, marked as added.
	// Each update stores a new map, so every update notifies.
	newSet := func() *core.Signal[map[id.RoomID]bool] {
		return core.NewSignalFunc(cx, map[id.RoomID]bool{}, func(x, y map[id.RoomID]bool) bool { return false })
	}
	listed, added, pending := newSet(), newSet(), newSet()
	admitMembers := core.NewSignal(cx, false)
	var gen uint64
	nameOf := func(rid id.RoomID) string {
		name := string(rid)
		a.store.WithRLock(func(st *state.Store) {
			if r := st.Rooms[rid]; r != nil && r.Name != "" {
				name = r.Name
			}
		})
		return name
	}

	cx.Effect(func() {
		target := a.spaceLinkTarget.Get()
		cx.Untrack(func() {
			gen++
			query.Set("")
			admitMembers.Set(false)
			added.Set(map[id.RoomID]bool{})
			pending.Set(map[id.RoomID]bool{})
			current := map[id.RoomID]bool{}
			a.store.WithRLock(func(st *state.Store) {
				for rid := range st.Rooms {
					if target.linkedLocked(st, rid) {
						current[rid] = true
					}
				}
			})
			listed.Set(current)
		})
	})

	roomsMemo := core.NewMemoFunc(cx, func() []state.Room {
		_ = a.rev.Get()
		target := a.spaceLinkTarget.Get()
		skip := listed.Get()
		var rooms []state.Room
		a.store.WithRLock(func(st *state.Store) {
			for _, r := range st.Rooms {
				if r != nil && r.DMUserID == "" && !r.IsServerNotice() {
					rooms = append(rooms, *r)
				}
			}
		})
		if target.Space != "" {
			return roomsMatching(rooms, query.Get(), func(rid id.RoomID) bool { return rid != target.Space && !skip[rid] })
		}
		// The permission check reads the store, so it runs outside the lock.
		rooms = slices.DeleteFunc(rooms, func(r state.Room) bool {
			return !r.IsSpace || r.ID == target.Room || skip[r.ID] || !a.canEditSpaceChildren(r.ID)
		})
		return matchRooms(rooms, query.Get())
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
		target := a.spaceLinkTarget.Get()
		var linked bool
		a.store.WithRLock(func(st *state.Store) { linked = target.linkedLocked(st, rid) })
		return linked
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
		target := a.spaceLinkTarget.GetUntracked()
		if !target.open() || pending.GetUntracked()[room.ID] || core.Untracked(cx, func() bool { return isAdded(room.ID) }) {
			return
		}
		setIn(pending, room.ID, true)
		myGen := gen
		spaceID, childID := target.link(room.ID)
		admit := admitMembers.GetUntracked()
		svc := a.matrix
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			err := a.addSpaceChild(ctx, svc, spaceID, childID, admit)
			cx.Post(func() {
				if gen != myGen {
					return
				}
				setIn(pending, room.ID, false)
				if errors.Is(err, matrix.ErrSpaceMembersNotAdmitted) {
					setIn(added, room.ID, true)
					a.showToast(locales.SpaceMembersNotAdmitted(cx, nameOf(childID), nameOf(spaceID)))
					return
				}
				if err != nil {
					msg := formatMatrixError(locales.For(cx), err)
					if target.Space != "" {
						a.showErrorToast(err, locales.SpaceAddRoomFailed(cx, room.Name, msg))
					} else {
						a.showErrorToast(err, locales.SpaceAddToSpaceFailed(cx, room.Name, msg))
					}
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
			p := a.roles()
			return core.Style{
				Height:       core.Pt(uiPt(32)),
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				Gap:          uiPt(7),
				Padding:      edgesXY(uiPt(10), 0),
				CornerRadius: uiPt(8),
				Background:   p.Field,
				BorderWidth:  1,
				BorderColor:  p.Hairline,
			}
		},
		Children: []core.Node{
			core.Icon{
				SVG: lucide.Search(),
				StyleFunc: func() core.Style {
					return core.Style{FontSize: uiPt(13.5), Color: a.roles().TextFaint}
				},
			},
			a.adwTextInputMenu(cx, textInputMenuOptions{
				Ref:   searchRef,
				Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
			}, core.Input{
				Ref:             searchRef,
				AutoFocus:       true,
				TestID:          "space-add-rooms-search",
				Value:           query.Get,
				PlaceholderFunc: func() string { return locales.ModalForwardSearchPlaceholder(cx) },
				OnChange:        func(s string) { query.Set(s) },
				StyleFunc: func() core.Style {
					return core.Style{MinWidth: core.Pt(0), FontSize: uiPt(13), Color: a.roles().Text}
				},
			}),
		},
	}

	// The action area is as large as the Add button.
	const actionWidth, actionHeight = 76, 34
	list := core.List{
		TestID:        "space-add-rooms-list",
		Behavior:      listDismissScrollBehavior(),
		Style:         core.Style{FlexGrow: 1, MinHeight: core.Pt(0), Padding: edgesXY(uiPt(10), uiPt(4))},
		EstimatedSize: uiPt(44),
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
			// Rows are keyed by room ID, so the room stays a space or not.
			avatarRadius := uiPt(core.Points(999))
			if core.Untracked(cx, func() bool { return item().IsSpace }) {
				avatarRadius = uiPt(8)
			}
			return core.View{
				LabelFunc: func() string { return item().Name },
				Style: core.Style{
					Direction:    core.Row,
					AlignItems:   core.AlignCenter,
					Gap:          uiPt(10),
					Padding:      edgesXY(uiPt(8), uiPt(6)),
					CornerRadius: uiPt(8),
				},
				Children: []core.Node{
					a.adwAvatar(cx,
						func() id.ContentURIString { return item().AvatarMXC },
						func() string { return item().Abbr },
						func() int { return item().ColorIndex },
						uiPt(32), avatarRadius, uiPt(13)),
					core.Text{
						ContentFunc:   func() string { return item().Name },
						MaxLines:      1,
						EllipsizeMode: core.EllipsizeTail,
						StyleFunc: func() core.Style {
							return core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), FontSize: uiPt(13.5), FontWeight: core.FontWeightMedium, Color: a.roles().Text}
						},
					},
					// The action keeps one width so the row does not move as it changes.
					core.View{
						Style: core.Style{Width: core.Pt(uiPt(actionWidth)), Height: core.Pt(uiPt(actionHeight)), FlexShrink: core.NoShrink, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
						Children: []core.Node{
							core.Show{
								When: done,
								Then: func(cx *core.Scope) core.Node {
									return core.View{
										Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(4)},
										Children: []core.Node{
											core.Icon{SVG: lucide.Check(), StyleFunc: func() core.Style { return core.Style{FontSize: uiPt(14), Color: a.roles().TextSecondary} }},
											core.Text{
												ContentFunc: func() string { return locales.SpaceAddRoomsAdded(cx) },
												StyleFunc:   func() core.Style { return core.Style{FontSize: uiPt(13), Color: a.roles().TextSecondary} },
											},
										},
									}
								},
								Else: func(cx *core.Scope) core.Node {
									return core.Show{
										When: busy,
										Then: func(cx *core.Scope) core.Node {
											return nsui.Spinner{Size: uiPt(14), LineWidth: uiPt(1.8), Tint: func() core.Color { return a.roles().TextSecondary }}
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
						ContentFunc: func() string {
							if a.spaceLinkTarget.Get().Space != "" {
								return locales.SpaceAddRoomsEmpty(cx)
							}
							return locales.SpaceAddToSpaceEmpty(cx)
						},
						StyleFunc: func() core.Style { return core.Style{FontSize: uiPt(13), Color: a.roles().TextSubtle} },
					},
				},
			}
		},
		Else: func(cx *core.Scope) core.Node { return list },
	}

	closeDialog := func() { a.spaceLinkTarget.Set(spaceLinkTarget{}) }
	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return a.spaceLinkTarget.Get().open() },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closeDialog()
			}
		},
		TitleFunc: func() string {
			if a.spaceLinkTarget.Get().Space != "" {
				return locales.SpaceAddRoomsTitle(cx)
			}
			return locales.SpaceAddToSpaceTitle(cx)
		},
		Width:            uiPt(420),
		Height:           uiPt(520),
		MobileFullScreen: true,
		Body: []core.Node{
			core.View{
				Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
				Children: []core.Node{
					core.View{
						Style: core.Style{Padding: core.Edges{Left: uiPt(16), Top: uiPt(12), Right: uiPt(16), Bottom: uiPt(6)}, Gap: uiPt(10)},
						Children: []core.Node{
							a.adwBoxedList(cx, a.adwSwitchRowFunc(cx, func() string { return locales.SpaceLinkAdmitMembers(cx) }, nil, admitMembers.Get, nil, admitMembers.Set)),
							searchBox,
						},
					},
					listArea,
				},
			},
		},
		Footer: []core.Node{
			a.adwCompactButton(cx, func() string { return locales.CommonClose(cx) }, adwButtonRegular, closeDialog),
		},
	})
}
