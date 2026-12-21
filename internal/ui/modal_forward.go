// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"cmp"
	"context"
	"os"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
	"crychic/internal/theme"
)

type shareFileRequest struct {
	Name     string
	MIME     string
	Subtitle string
	Data     []byte
}

// forwardRequest is what the forward/share dialog sends on: either messages
// of one room or a generated file such as a color scheme.
type forwardRequest struct {
	From   id.RoomID
	Events []id.EventID
	// EvtTypes are the distinct event types among Events, each of which a
	// target room must accept.
	EvtTypes []string
	// Preview summarizes the message when there is only one.
	Preview *state.ReplyRef
	// File, when non-nil, sends a generated file attachment instead of forwarding.
	File *shareFileRequest
}

// canForwardMessage reports whether m is a sent message or sticker that can
// be read, so its content can be forwarded.
func canForwardMessage(m *state.Message) bool {
	return isRealPersistableEvent(m) && m.SendError == "" && !m.IsIgnored && !m.IsRedacted && m.DecryptionError == "" && !m.IsStatus && m.UnsupportedType == ""
}

func forwardEventType(m *state.Message) string {
	if m.IsSticker {
		return event.EventSticker.Type
	}
	return event.EventMessage.Type
}

// newForwardRequest makes a request for msgs, which are in timeline order.
// It returns nil unless every message can be forwarded and all come from
// one room.
func newForwardRequest(msgs []*state.Message) *forwardRequest {
	if len(msgs) == 0 {
		return nil
	}
	req := &forwardRequest{From: msgs[0].RoomID}
	for _, m := range msgs {
		if !canForwardMessage(m) || m.RoomID != req.From {
			return nil
		}
		req.Events = append(req.Events, m.EventID)
		if t := forwardEventType(m); !slices.Contains(req.EvtTypes, t) {
			req.EvtTypes = append(req.EvtTypes, t)
		}
	}
	if len(msgs) == 1 {
		req.Preview = state.ReplyRefFromMessage(msgs[0])
	}
	return req
}

func (a *App) openForward(m *state.Message) {
	if req := newForwardRequest([]*state.Message{m}); req != nil && a.forwardTarget != nil {
		a.forwardTarget.Set(req)
	}
}

// selectedForwardRequest is the forward of the selected messages, or nil
// unless every one of them can be forwarded.
func (a *App) selectedForwardRequest() *forwardRequest {
	if a.selectedMsgs == nil || a.store == nil || len(a.selectedMsgs.Get()) == 0 {
		return nil
	}
	return newForwardRequest(a.selectedMessagesChronological(a.selectedRoom.Get()))
}

func (a *App) canForwardSelectedMessages() bool { return a.selectedForwardRequest() != nil }

// forwardSelectedMessages leaves selection and opens the forward dialog for
// what was selected.
func (a *App) forwardSelectedMessages() {
	req := a.selectedForwardRequest()
	if req == nil || a.forwardTarget == nil {
		return
	}
	a.clearMessageSelection()
	a.forwardTarget.Set(req)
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

func (a *App) sendForward(ctx context.Context, svc *matrix.Service, to id.RoomID, req *forwardRequest) error {
	if req.File != nil {
		if a.sendSharedFileFn != nil {
			return a.sendSharedFileFn(ctx, to, req.File)
		}
		if svc == nil {
			return nil
		}
		tmp, err := os.CreateTemp("", "crychic-share-*"+theme.SchemeFileExt)
		if err != nil {
			return err
		}
		tmpPath := tmp.Name()
		defer os.Remove(tmpPath)
		if _, err := tmp.Write(req.File.Data); err != nil {
			_ = tmp.Close()
			return err
		}
		if err := tmp.Close(); err != nil {
			return err
		}
		uploaded, err := svc.UploadMedia(ctx, to, tmpPath, req.File.Name, req.File.MIME, nil)
		if err != nil {
			return err
		}
		return svc.SendMedia(ctx, to, uploaded, "", false, matrix.Relation{})
	}
	if a.forwardMessagesFn != nil {
		return a.forwardMessagesFn(ctx, to, req.From, req.Events)
	}
	if svc == nil {
		return nil
	}
	return svc.ForwardMessages(ctx, to, req.From, req.Events)
}

func (a *App) forwardDialog(cx *core.Scope) core.Node {
	query := core.NewSignal(cx, "")
	selected := core.NewSignal[id.RoomID](cx, "")
	// sendable is nil until the rooms a forward can go to are known.
	sendable := core.NewSignal[*map[id.RoomID]bool](cx, nil)
	busy := core.NewSignal(cx, false)
	errText := core.NewSignal(cx, "")
	listRef := new(core.Ref)
	var gen uint64

	cx.Effect(func() {
		req := a.forwardTarget.Get()
		cx.Untrack(func() {
			gen++
			query.Set("")
			selected.Set("")
			sendable.Set(nil)
			busy.Set(false)
			errText.Set("")
			if req == nil {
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
			myGen, types := gen, req.EvtTypes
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

	closeDialog := func() { a.forwardTarget.Set(nil) }
	submit := func() {
		req := a.forwardTarget.GetUntracked()
		to := selected.GetUntracked()
		if req == nil || to == "" || busy.GetUntracked() {
			return
		}
		room, ok := roomAt(core.Untracked(cx, selectedIndex))
		if !ok {
			return
		}
		busy.Set(true)
		errText.Set("")
		myGen := gen
		svc := a.matrix
		go func() {
			err := a.sendForward(context.Background(), svc, to, req)
			cx.Post(func() {
				if gen != myGen {
					return
				}
				busy.Set(false)
				if err != nil {
					errText.Set(a.inlineMatrixError(locales.For(cx), err))
					return
				}
				closeDialog()
				if req.File != nil {
					a.showToast(locales.ModalSharedTo(cx, room.Name))
				} else {
					a.showToast(locales.ModalForwardedTo(cx, room.Name))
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
				TestID:          "forward-search",
				Value:           query.Get,
				PlaceholderFunc: func() string { return locales.ModalForwardSearchPlaceholder(cx) },
				OnChange:        func(s string) { query.Set(s) },
				StyleFunc: func() core.Style {
					return core.Style{MinWidth: core.Pt(0), FontSize: uiPt(13), Color: a.roles().Text}
				},
			}),
		},
	}

	preview := core.Show{
		When: func() bool {
			req := a.forwardTarget.Get()
			return req != nil && (req.Preview != nil || req.File != nil)
		},
		Then: func(cx *core.Scope) core.Node {
			previewStyle := func() core.Style {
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
			return core.Show{
				When: func() bool {
					req := a.forwardTarget.Get()
					return req != nil && req.File != nil
				},
				Then: func(cx *core.Scope) core.Node {
					file := func() shareFileRequest {
						if req := a.forwardTarget.Get(); req != nil && req.File != nil {
							return *req.File
						}
						return shareFileRequest{}
					}
					return core.View{
						StyleFunc: previewStyle,
						Children: []core.Node{
							core.Icon{
								SVG: lucide.Palette(),
								StyleFunc: func() core.Style {
									return core.Style{FontSize: uiPt(16), FlexShrink: core.NoShrink, Color: a.roles().TextSecondary}
								},
							},
							core.View{
								Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Gap: 1},
								Children: []core.Node{
									core.Text{
										ContentFunc:   func() string { return file().Subtitle },
										MaxLines:      1,
										EllipsizeMode: core.EllipsizeTail,
										StyleFunc: func() core.Style {
											return core.Style{FontSize: uiPt(13), FontWeight: core.FontWeightMedium, Color: a.roles().Text}
										},
									},
									core.Text{
										ContentFunc:   func() string { return file().Name },
										MaxLines:      1,
										EllipsizeMode: core.EllipsizeTail,
										StyleFunc: func() core.Style {
											return core.Style{FontSize: uiPt(12), Color: a.roles().TextMuted}
										},
									},
								},
							},
						},
					}
				},
				Else: func(cx *core.Scope) core.Node {
					ref := func() *state.ReplyRef {
						if req := a.forwardTarget.Get(); req != nil && req.Preview != nil {
							return req.Preview
						}
						return &state.ReplyRef{}
					}
					return core.View{
						StyleFunc: previewStyle,
						Children: []core.Node{
							a.adwUserPill(cx, adwUserPillOptions{
								UserID: func() id.UserID { return ref().Sender },
								RoomID: func() id.RoomID {
									if req := a.forwardTarget.Get(); req != nil {
										return req.From
									}
									return ""
								},
								FallbackName:  func() string { return ref().SenderName },
								FallbackAbbr:  func() string { return ref().SenderAbbr },
								FallbackMXC:   func() id.ContentURIString { return ref().SenderAvatarMXC },
								FallbackColor: func() int { return ref().ColorIndex },
								TestID:        "forward-sender-pill",
							}),
							core.Text{
								ContentFunc: func() string { return formatReplyRefSnippet(locales.For(cx), ref()) },
								MaxLines:    1,
								StyleFunc: func() core.Style {
									return core.Style{FlexGrow: 1, MinWidth: core.Pt(0), FontSize: uiPt(12.5), Color: a.roles().TextMuted}
								},
							},
						},
					}
				},
			}
		},
	}

	list := core.List{
		Ref:           listRef,
		TestID:        "forward-room-list",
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
								ContentFunc: func() string {
									if req := a.forwardTarget.Get(); req != nil && req.File != nil {
										return locales.ModalShareNoRooms(cx)
									}
									return locales.ModalForwardNoRooms(cx)
								},
								StyleFunc: func() core.Style { return core.Style{FontSize: uiPt(13), Color: a.roles().TextSubtle} },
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
		TestID:      "forward-error",
		StyleFunc: func() core.Style {
			return core.Style{Height: core.Pt(uiPt(18)), FlexShrink: core.NoShrink, FontSize: uiPt(12.5), Color: a.roles().Danger}
		},
	}

	keys := core.Show{
		When: func() bool { return a.forwardTarget.Get() != nil },
		Then: func(cx *core.Scope) core.Node {
			cx.OnKeyWith("down", core.KeyOptions{When: core.KeyAlways, Repeat: true}, func() { step(1) })
			cx.OnKeyWith("up", core.KeyOptions{When: core.KeyAlways, Repeat: true}, func() { step(-1) })
			cx.OnKeyWith("enter", core.KeyOptions{When: core.KeyAlways}, submit)
			return core.View{}
		},
	}

	forwardButton := a.adwCompactButtonBusy(cx, func() string {
		if req := a.forwardTarget.Get(); req != nil && req.File != nil {
			return locales.ModalShareButton(cx)
		}
		return locales.ModalForwardButton(cx)
	}, adwButtonSuggested,
		func() bool { return selected.Get() == "" }, busy.Get, submit)

	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return a.forwardTarget.Get() != nil },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closeDialog()
			}
		},
		TitleFunc: func() string {
			if req := a.forwardTarget.Get(); req != nil {
				if req.File != nil {
					return locales.ModalShareSchemeTitle(cx)
				}
				if len(req.Events) > 1 {
					return locales.ModalForwardTitleCount(cx, len(req.Events))
				}
			}
			return locales.ModalForwardTitle(cx)
		},
		Width:            uiPt(420),
		Height:           uiPt(520),
		MobileFullScreen: true,
		Body: []core.Node{
			core.View{
				Style:    core.Style{Direction: core.Column, Gap: uiPt(10), Padding: core.Edges{Left: uiPt(16), Top: uiPt(12), Right: uiPt(16), Bottom: uiPt(4)}, FlexShrink: core.NoShrink},
				Children: []core.Node{preview, searchBox, keys},
			},
			listArea,
			core.View{
				Style:    core.Style{Padding: core.Edges{Left: uiPt(16), Right: uiPt(16), Bottom: uiPt(6)}, FlexShrink: core.NoShrink},
				Children: []core.Node{errorLine},
			},
		},
		Footer: []core.Node{
			a.adwCompactButton(cx, func() string { return locales.CommonCancel(cx) }, adwButtonRegular, closeDialog),
			forwardButton,
		},
	})
}
