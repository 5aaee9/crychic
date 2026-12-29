// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

// roomPickerSpec configures a modal dialog that lets the user search and pick
// one sendable room (used by forwarding, scheme sharing, and incoming shares).
type roomPickerSpec struct {
	// Open reports whether the dialog is open.
	Open func() bool
	// ResetKey, when non-nil, is tracked alongside Open so switching to a new
	// target while already open resets search, selection, and sendable rooms.
	ResetKey func() any
	// EvtTypes returns the Matrix event types every listed room must accept.
	EvtTypes func() []string
	// TitleFunc returns the dialog title.
	TitleFunc func() string
	// ButtonFunc returns the primary confirm button label.
	ButtonFunc func() string
	// EmptyTextFunc returns the empty-state label when no rooms match.
	EmptyTextFunc func() string
	// Preview is an optional node shown above the search box.
	Preview core.Node
	// OnClose runs when the user cancels or dismisses the dialog.
	OnClose func()
	// OnConfirm runs on the UI thread when the user confirms a room.
	// If it returns nil, the action is complete and no background work runs.
	// If it returns a non-nil function, that function runs off the UI thread
	// while the dialog shows busy state; a non-nil error is shown inline, and
	// a nil error calls OnConfirmed on the UI thread.
	OnConfirm   func(room state.Room) func(context.Context) error
	OnConfirmed func(room state.Room)

	SearchTestID string
	ListTestID   string
	ErrorTestID  string
}

// roomsMatching lists the rooms that are not spaces and that keep accepts,
// matching query by name, address, direct chat partner or room ID. Without a query they come in the sidebar's
// activity order; with one, rooms whose name or address starts with it come
// first.
func roomsMatching(rooms []state.Room, query string, keep func(id.RoomID) bool) []state.Room {
	var out []state.Room
	for _, r := range rooms {
		if !r.IsSpace && keep(r.ID) {
			out = append(out, r)
		}
	}
	return matchRooms(out, query)
}

// matchRooms orders and narrows rooms for query the way roomsMatching does,
// whether they are spaces or not. It reorders rooms in place.
func matchRooms(out []state.Room, query string) []state.Room {
	slices.SortFunc(out, func(x, y state.Room) int {
		if c := y.SortingTimestamp.Compare(x.SortingTimestamp); c != 0 {
			return c
		}
		if c := cmp.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name)); c != 0 {
			return c
		}
		return cmp.Compare(x.ID, y.ID)
	})
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return out
	}
	var prefix, other []state.Room
	for _, r := range out {
		name := strings.ToLower(r.Name)
		alias := strings.ToLower(string(r.CanonicalAlias))
		dm := strings.ToLower(string(r.DMUserID))
		switch {
		case strings.HasPrefix(name, q),
			alias != "" && (strings.HasPrefix(alias, q) || strings.HasPrefix(strings.TrimPrefix(alias, "#"), q)),
			dm != "" && (strings.HasPrefix(dm, q) || strings.HasPrefix(strings.TrimPrefix(dm, "@"), q)):
			prefix = append(prefix, r)
		case strings.Contains(name, q), strings.Contains(alias, q), strings.Contains(dm, q),
			strings.Contains(strings.ToLower(string(r.ID)), q):
			other = append(other, r)
		}
	}
	return append(prefix, other...)
}

// forwardRoomSubtitle is the line under a room's name: the partner of a
// direct chat, else the room's address.
func forwardRoomSubtitle(r state.Room) string {
	if r.DMUserID != "" {
		return string(r.DMUserID)
	}
	return string(r.CanonicalAlias)
}

// forwardSendable reports which of rooms accept every type in evtTypes and
// were not replaced by an upgrade.
func (a *App) forwardSendable(ctx context.Context, svc *matrix.Service, rooms []id.RoomID, evtTypes []string) map[id.RoomID]bool {
	ok := make(map[id.RoomID]bool, len(rooms))
	if a.forwardSendableFn == nil && svc == nil {
		return ok
	}
	for _, rid := range rooms {
		if a.forwardSendableFn != nil {
			ok[rid] = a.forwardSendableFn(ctx, rid, evtTypes)
			continue
		}
		if svc.IsRoomReplaced(ctx, rid) {
			continue
		}
		ok[rid] = !slices.ContainsFunc(evtTypes, func(t string) bool { return !svc.CanSendEvent(ctx, rid, t) })
	}
	return ok
}

func (a *App) roomPickerDialog(cx *core.Scope, spec roomPickerSpec) core.Node {
	searchTestID := cmp.Or(spec.SearchTestID, "room-picker-search")
	listTestID := cmp.Or(spec.ListTestID, "room-picker-list")
	errorTestID := cmp.Or(spec.ErrorTestID, "room-picker-error")

	query := core.NewSignal(cx, "")
	selected := core.NewSignal[id.RoomID](cx, "")
	// sendable is nil until the rooms that accept EvtTypes are known.
	sendable := core.NewSignal[*map[id.RoomID]bool](cx, nil)
	busy := core.NewSignal(cx, false)
	errText := core.NewSignal(cx, "")
	listRef := new(core.Ref)
	var gen uint64

	cx.Effect(func() {
		open := spec.Open()
		if spec.ResetKey != nil {
			_ = spec.ResetKey()
		}
		cx.Untrack(func() {
			gen++
			query.Set("")
			selected.Set("")
			sendable.Set(nil)
			busy.Set(false)
			errText.Set("")
			if !open {
				return
			}
			var ids []id.RoomID
			a.store.WithRLock(func(st *state.Store) {
				for rid, r := range st.Rooms {
					if r != nil && !r.IsSpace {
						ids = append(ids, rid)
					}
				}
			})
			var types []string
			if spec.EvtTypes != nil {
				types = spec.EvtTypes()
			}
			myGen := gen
			svc := a.matrix
			go func() {
				ok := a.forwardSendable(context.Background(), svc, ids, types)
				cx.Post(func() {
					if gen == myGen {
						sendable.Set(&ok)
					}
				})
			}()
		})
	})

	roomsMemo := core.NewMemoFunc(cx, func() []state.Room {
		_ = a.rev.Get()
		set := sendable.Get()
		if set == nil {
			return nil
		}
		ok := *set
		var rooms []state.Room
		a.store.WithRLock(func(st *state.Store) {
			for _, r := range st.Rooms {
				if r != nil {
					rooms = append(rooms, *r)
				}
			}
		})
		return roomsMatching(rooms, query.Get(), func(rid id.RoomID) bool { return ok[rid] })
	}, nil)
	roomAt := func(i int) (state.Room, bool) {
		rooms := roomsMemo.Get()
		if i < 0 || i >= len(rooms) {
			return state.Room{}, false
		}
		return rooms[i], true
	}
	selectedIndex := func() int {
		sel := selected.Get()
		return slices.IndexFunc(roomsMemo.Get(), func(r state.Room) bool { return r.ID == sel })
	}

	closeDialog := func() {
		if spec.OnClose != nil {
			spec.OnClose()
		}
	}
	submit := func() {
		if !core.Untracked(cx, spec.Open) || selected.GetUntracked() == "" || busy.GetUntracked() {
			return
		}
		room, ok := roomAt(core.Untracked(cx, selectedIndex))
		if !ok || spec.OnConfirm == nil {
			return
		}
		run := spec.OnConfirm(room)
		if run == nil {
			return
		}
		busy.Set(true)
		errText.Set("")
		myGen := gen
		go func() {
			err := run(context.Background())
			cx.Post(func() {
				if gen != myGen {
					return
				}
				busy.Set(false)
				if err != nil {
					errText.Set(a.inlineMatrixError(locales.For(cx), err))
					return
				}
				if spec.OnConfirmed != nil {
					spec.OnConfirmed(room)
				}
			})
		}()
	}
	step := func(delta int) {
		rooms := roomsMemo.GetUntracked()
		if len(rooms) == 0 || busy.GetUntracked() {
			return
		}
		i := core.Untracked(cx, selectedIndex)
		switch {
		case i < 0 && delta > 0:
			i = 0
		case i < 0:
			i = len(rooms) - 1
		default:
			i = min(max(i+delta, 0), len(rooms)-1)
		}
		selected.Set(rooms[i].ID)
		listRef.ScrollToIndex(i, false)
	}

	// The selection stays only while its room is listed.
	cx.Effect(func() {
		if selected.Get() != "" && selectedIndex() < 0 {
			cx.Untrack(func() { selected.Set("") })
		}
	})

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
				TestID:          searchTestID,
				Value:           query.Get,
				PlaceholderFunc: func() string { return locales.ModalForwardSearchPlaceholder(cx) },
				OnChange:        func(s string) { query.Set(s) },
				StyleFunc: func() core.Style {
					return core.Style{MinWidth: core.Pt(0), FontSize: uiPt(13), Color: a.roles().Text}
				},
			}),
		},
	}

	list := core.List{
		Ref:           listRef,
		TestID:        listTestID,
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
			isSelected := func() bool {
				rid := item().ID
				return rid != "" && rid == selected.Get()
			}
			return core.View{
				LabelFunc: func() string { return item().Name },
				Selected:  isSelected,
				Disabled:  busy.Get,
				OnPress:   func(core.PressEvent) { selected.Set(item().ID) },
				StyleFunc: func() core.Style {
					p := a.roles()
					return core.Style{
						Direction:    core.Row,
						AlignItems:   core.AlignCenter,
						Gap:          uiPt(10),
						Padding:      edgesXY(uiPt(8), uiPt(6)),
						CornerRadius: uiPt(8),
						Cursor:       core.CursorPointer,
						Hover:        &core.Style{Background: p.Hover},
						Selected:     &core.Style{Background: p.Active, Hover: &core.Style{Background: p.Active}},
						Disabled:     &core.Style{Cursor: core.CursorDefault},
					}
				},
				Children: []core.Node{
					a.adwAvatar(cx,
						func() id.ContentURIString { return item().AvatarMXC },
						func() string { return item().Abbr },
						func() int { return item().ColorIndex },
						uiPt(32), uiPt(999), uiPt(13)),
					core.View{
						Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Gap: 1},
						Children: []core.Node{
							core.Text{
								ContentFunc:   func() string { return item().Name },
								MaxLines:      1,
								EllipsizeMode: core.EllipsizeTail,
								StyleFunc: func() core.Style {
									return core.Style{FontSize: uiPt(13.5), FontWeight: core.FontWeightMedium, Color: a.roles().Text}
								},
							},
							core.Show{
								When: func() bool { return forwardRoomSubtitle(item()) != "" },
								Then: func(cx *core.Scope) core.Node {
									return core.Text{
										ContentFunc:   func() string { return forwardRoomSubtitle(item()) },
										MaxLines:      1,
										EllipsizeMode: core.EllipsizeTail,
										StyleFunc: func() core.Style {
											return core.Style{FontSize: uiPt(12), Color: a.roles().TextSubtle}
										},
									}
								},
							},
						},
					},
					core.Icon{
						SVG: lucide.Check(),
						StyleFunc: func() core.Style {
							st := core.Style{FontSize: uiPt(15), FlexShrink: core.NoShrink, Color: a.roles().Text}
							if !isSelected() {
								st.Opacity = core.Alpha(0)
							}
							return st
						},
					},
				},
			}
		},
	}

	listArea := core.Show{
		When: func() bool { return sendable.Get() == nil },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
				Children: []core.Node{
					nsui.ProgressRing{
						Indeterminate: func() bool { return true },
						Size:          uiPt(22),
						LineWidth:     uiPt(2.2),
						Tint:          func() core.Color { return a.roles().TextSubtle },
					},
				},
			}
		},
		Else: func(cx *core.Scope) core.Node {
			return core.Show{
				When: func() bool { return len(roomsMemo.Get()) == 0 },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
						Children: []core.Node{
							core.Text{
								ContentFunc: spec.EmptyTextFunc,
								StyleFunc:   func() core.Style { return core.Style{FontSize: uiPt(13), Color: a.roles().TextSubtle} },
							},
						},
					}
				},
				Else: func(cx *core.Scope) core.Node { return list },
			}
		},
	}

	// The error line keeps its height when empty, so nothing moves when an
	// error shows.
	errorLine := core.Text{
		ContentFunc: errText.Get,
		MaxLines:    1,
		TestID:      errorTestID,
		StyleFunc: func() core.Style {
			return core.Style{Height: core.Pt(uiPt(18)), FlexShrink: core.NoShrink, FontSize: uiPt(12.5), Color: a.roles().Danger}
		},
	}

	keys := core.Show{
		When: spec.Open,
		Then: func(cx *core.Scope) core.Node {
			cx.OnKeyWith("down", core.KeyOptions{When: core.KeyAlways, Repeat: true}, func() { step(1) })
			cx.OnKeyWith("up", core.KeyOptions{When: core.KeyAlways, Repeat: true}, func() { step(-1) })
			cx.OnKeyWith("enter", core.KeyOptions{When: core.KeyAlways}, submit)
			return core.View{}
		},
	}

	var topChildren []core.Node
	if spec.Preview != nil {
		topChildren = append(topChildren, spec.Preview)
	}
	topChildren = append(topChildren, searchBox, keys)

	confirmButton := a.adwCompactButtonBusy(cx, spec.ButtonFunc, adwButtonSuggested,
		func() bool { return selected.Get() == "" }, busy.Get, submit)

	return a.adwPopup(cx, adwPopupSpec{
		Open: spec.Open,
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closeDialog()
			}
		},
		TitleFunc:        spec.TitleFunc,
		Width:            uiPt(420),
		Height:           uiPt(520),
		MobileFullScreen: true,
		Body: []core.Node{
			core.View{
				Style:    core.Style{Direction: core.Column, Gap: uiPt(10), Padding: core.Edges{Left: uiPt(16), Top: uiPt(12), Right: uiPt(16), Bottom: uiPt(4)}, FlexShrink: core.NoShrink},
				Children: topChildren,
			},
			listArea,
			core.View{
				Style:    core.Style{Padding: core.Edges{Left: uiPt(16), Right: uiPt(16), Bottom: uiPt(6)}, FlexShrink: core.NoShrink},
				Children: []core.Node{errorLine},
			},
		},
		Footer: []core.Node{
			a.adwCompactButton(cx, func() string { return locales.CommonCancel(cx) }, adwButtonRegular, closeDialog),
			confirmButton,
		},
	})
}

func (a *App) roomPickerPreviewCardStyle() core.Style {
	p := a.roles()
	return core.Style{
		Direction:    core.Row,
		AlignItems:   core.AlignCenter,
		Gap:          uiPt(8),
		Padding:      edgesXY(uiPt(10), uiPt(7)),
		CornerRadius: uiPt(10),
		Background:   p.Card,
		BorderWidth:  1,
		BorderColor:  p.Border,
	}
}
