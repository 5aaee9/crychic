// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"

	"crychic/internal/theme"
)

// createRoomTarget says what the create dialog makes, and the space it goes in.
type createRoomTarget struct {
	Space  bool
	Parent id.RoomID
}

// createRoomSession holds account-scoped state for an active or in-flight room
// or space creation so closing and reopening the dialog preserves progress,
// sync wait, and uncertain-result drafts. It is allocated lazily on first open
// and disposed automatically when the account scope resets.
type createRoomSession struct {
	cx         *core.Scope
	target     *core.Signal[createRoomTarget]
	name       *core.Signal[string]
	topic      *core.Signal[string]
	public     *core.Signal[bool]
	encrypted  *core.Signal[bool]
	busy       *core.Signal[bool]
	errText    *core.Signal[string]
	created    *core.Signal[id.RoomID]
	notInSpace *core.Signal[bool]
}

func newCreateRoomSession(cx *core.Scope, target createRoomTarget) *createRoomSession {
	return &createRoomSession{
		cx:         cx,
		target:     core.NewSignal(cx, target),
		name:       core.NewSignal(cx, ""),
		topic:      core.NewSignal(cx, ""),
		public:     core.NewSignal(cx, false),
		encrypted:  core.NewSignal(cx, true),
		busy:       core.NewSignal(cx, false),
		errText:    core.NewSignal(cx, ""),
		created:    core.NewSignal[id.RoomID](cx, ""),
		notInSpace: core.NewSignal(cx, false),
	}
}

func (s *createRoomSession) pending() bool {
	return s.busy.GetUntracked() || s.created.GetUntracked() != ""
}

func (s *createRoomSession) resetDraft() {
	s.created.Set("")
	s.notInSpace.Set(false)
	s.name.Set("")
	s.topic.Set("")
	s.public.Set(false)
	s.encrypted.Set(true)
	s.errText.Set("")
}

// openCreateRoom opens the create dialog for target. While an earlier
// creation is running or waiting to be opened, the dialog shows that one
// instead, so its outcome is not lost.
func (a *App) openCreateRoom(target createRoomTarget) {
	if a.isGuestAccount() || a.modalHost == nil || a.modalHost.cx == nil || a.modalHost.cx.Disposed() {
		return
	}
	if a.createRoom == nil || a.createRoom.cx.Disposed() {
		a.createRoom = newCreateRoomSession(a.modalHost.cx, target)
	} else if !a.createRoom.pending() && a.createRoom.target.GetUntracked() != target {
		a.createRoom.target.Set(target)
		a.createRoom.resetDraft()
	}
	a.presentCreateRoom(a.createRoom)
}

// canEditSpaceChildren reports whether rooms can be added to the joined space spaceID.
func (a *App) canEditSpaceChildren(spaceID id.RoomID) bool {
	if a.canEditSpaceChildrenHook != nil {
		return a.canEditSpaceChildrenHook(spaceID)
	}
	return a.matrix != nil && a.matrix.CanEditSpaceChildren(context.Background(), spaceID)
}

// sidebarAddButton creates a room from Home, or opens a space menu in a space
// the user may add rooms to. It is hidden for guests, direct messages, and
// spaces where the user lacks permission to edit children.
func (a *App) sidebarAddButton(cx *core.Scope) core.Node {
	type sidebarAddKind uint8
	const (
		sidebarAddHidden sidebarAddKind = iota
		sidebarAddHome
		sidebarAddSpace
	)
	mode := core.NewMemo(cx, func() sidebarAddKind {
		if a.isGuestAccount() {
			return sidebarAddHidden
		}
		sid := a.selectedSpace.Get()
		switch sid {
		case "", state.SpaceIDHome:
			return sidebarAddHome
		case state.SpaceIDDMs:
			return sidebarAddHidden
		default:
			a.observeRoomList()
			a.observeService()
			if a.canEditSpaceChildren(sid) {
				return sidebarAddSpace
			}
			return sidebarAddHidden
		}
	})
	return core.Show{
		When: func() bool { return mode.Get() != sidebarAddHidden },
		Then: func(cx *core.Scope) core.Node {
			return core.Show{
				When: func() bool { return mode.Get() == sidebarAddSpace },
				Then: func(cx *core.Scope) core.Node {
					label := func() string { return locales.SidebarAddToSpace(cx) }
					in := func(target createRoomTarget) func() {
						return func() {
							target.Parent = core.Untracked(cx, a.selectedSpace.Get)
							a.openCreateRoom(target)
						}
					}
					return a.adwDropdownMenu(core.Style{}, core.AlignEnd, label, "sidebar-add", a.sidebarMenuTrigger(lucide.Plus, label),
						a.adwContextMenuItemFunc(lucide.MessageSquarePlus, func() string { return locales.CreateRoomTitle(cx) }, in(createRoomTarget{})),
						a.adwContextMenuItemFunc(lucide.FolderPlus, func() string { return locales.CreateSubspaceTitle(cx) }, in(createRoomTarget{Space: true})),
						a.adwContextMenuSeparator(),
						a.adwContextMenuItemFunc(lucide.ListPlus, func() string { return locales.SpaceAddRoomsTitle(cx) }, func() {
							a.openSpaceLinkDialog(spaceLinkTarget{Space: core.Untracked(cx, a.selectedSpace.Get)})
						}),
					)
				},
				Else: func(cx *core.Scope) core.Node {
					return a.adwIconButtonFunc(cx, lucide.Plus, func() string { return locales.CreateRoomTitle(cx) }, nil, func() {
						a.openCreateRoom(createRoomTarget{})
					})
				},
			}
		},
	}
}

func (a *App) presentCreateRoom(s *createRoomSession) {
	presentPopup(a, "create-room", s, func(cx *core.Scope, _ func() *createRoomSession, dismiss func()) adwPopupSpec {
		isSpace := func() bool { return s.target.Get().Space }
		parent := func() id.RoomID { return s.target.Get().Parent }
		parentName := func() string {
			a.observeRoomList()
			pid := parent()
			name := string(pid)
			a.store.WithRLock(func(store *state.Store) {
				if r := store.Rooms[pid]; r != nil && r.Name != "" {
					name = r.Name
				}
			})
			return name
		}
		text := func(room, space func(*core.Scope) string) func() string {
			return func() string {
				if isSpace() {
					return space(cx)
				}
				return room(cx)
			}
		}
		titleText := text(locales.CreateRoomTitle, locales.CreateSpaceTitle)
		submitText := text(locales.CreateRoomSubmit, locales.CreateSpaceSubmit)
		openText := text(locales.CreateRoomOpen, locales.CreateSpaceOpen)
		ready := func() bool {
			a.observeRoomList()
			roomID := s.created.Get()
			var joined bool
			a.store.WithRLock(func(store *state.Store) {
				joined = store.Rooms[roomID] != nil
			})
			return roomID != "" && joined
		}
		submit := func() {
			if s.busy.Get() {
				return
			}
			if roomID := s.created.Get(); roomID != "" {
				if ready() {
					dismiss()
					selected := a.selectedSpace.Get()
					inMatrixSpace := selected != "" && selected != state.SpaceIDHome && selected != state.SpaceIDDMs
					switch {
					case isSpace() && parent() != "":
						// A subspace is not on the rail, so its details show it.
						a.openDetails(cx, roomID)
					case isSpace():
						a.navigateSpace(roomID)
					default:
						if parent() == "" || s.notInSpace.Get() || !inMatrixSpace {
							a.navigateSpace(state.SpaceIDHome)
						}
						a.navigateRoom(roomID)
					}
					s.resetDraft()
				}
				return
			}
			if strings.TrimSpace(s.name.Get()) == "" {
				s.errText.Set(text(locales.CreateRoomNameRequired, locales.CreateSpaceNameRequired)())
				return
			}
			create := a.createRoomHook
			if create == nil && a.matrix != nil {
				create = a.matrix.CreateRoom
			}
			if create == nil {
				s.errText.Set(locales.ErrClientUnavailable(cx))
				return
			}
			options := matrix.CreateRoomOptions{Name: s.name.Get(), Topic: s.topic.Get(), Public: s.public.Get(), Encrypted: s.encrypted.Get(), Parent: parent()}
			if isSpace() {
				options.Encrypted = false
				options.Space = true
			}
			s.busy.Set(true)
			s.errText.Set("")
			parentTitle := parentName()
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cancel()
				roomID, err := create(ctx, options)
				// Post to the account-scoped session so completion is not lost if the
				// dialog is closed while the request is in flight.
				s.cx.Post(func() {
					s.busy.Set(false)
					if roomID != "" && errors.Is(err, matrix.ErrAddToSpaceFailed) {
						s.notInSpace.Set(true)
						s.errText.Set(locales.CreateRoomNotAddedToSpace(s.cx, parentTitle, a.inlineMatrixError(locales.For(s.cx), addToSpaceCause(err))))
						s.created.Set(roomID)
						return
					}
					if err != nil {
						s.errText.Set(a.inlineMatrixError(locales.For(s.cx), err))
						return
					}
					s.created.Set(roomID)
				})
			}()
		}
		const (
			submitHeight = 34
			spinnerSize  = 14
			spinnerInset = 16
			spinnerGap   = 8
		)
		return adwPopupSpec{
			TitleFunc:        titleText,
			Width:            uiPt(420),
			MobileFullScreen: true,
			Body: []core.Node{
				core.Scroll{
					Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinHeight: core.Pt(0)},
					Children: []core.Node{
						core.View{
							Style: core.Style{Padding: core.All(uiPt(16)), Gap: uiPt(12)},
							Children: []core.Node{
								core.Show{
									When: func() bool { return s.created.Get() == "" },
									Then: func(cx *core.Scope) core.Node {
										return a.adwBoxedList(cx,
											core.Show{
												When: func() bool { return parent() != "" },
												Then: func(cx *core.Scope) core.Node {
													return a.adwActionRowFunc(cx, func() string { return locales.CreateRoomParent(cx) }, nil, core.Text{
														ContentFunc: parentName,
														MaxLines:    1,
														Style:       core.Style{FontSize: uiPt(13.5), Color: theme.ColorTextSecondary, FlexShrink: core.Shrink(1)},
													}, nil)
												},
											},
											a.adwEntryRowFunc(cx, func() string { return locales.RoomSettingsNameLabel(cx) }, nil, s.name, false, submit),
											func() core.Node {
												topicHandle := newRichEditorHandle()
												return core.View{
													NoFocus: true,
													OnPress: func(core.PressEvent) { topicHandle.Focus() },
													Style: core.Style{
														Padding: core.Edges{Left: uiPt(14), Right: uiPt(14), Top: uiPt(8), Bottom: uiPt(8)},
														Gap:     uiPt(4),
														Hover:   &core.Style{Background: theme.ColorHover},
													},
													Children: []core.Node{
														core.Text{
															ContentFunc: func() string { return locales.RoomSettingsTopicLabel(cx) },
															MaxLines:    1,
															Style: core.Style{
																FontSize:   uiPt(11.5),
																FontWeight: core.FontWeightMedium,
																Color:      theme.ColorTextMuted,
															},
														},
														a.compactRichEditor(cx, compactRichEditorOptions{
															TestID:    "room-create-topic-input",
															Handle:    topicHandle,
															Value:     s.topic.Get,
															OnChange:  s.topic.Set,
															MinHeight: uiPt(42),
															MaxHeight: uiPt(96),
														}),
													},
												}
											}(),
											a.adwSwitchRowFunc(cx, func() string { return locales.CreateRoomPublic(cx) }, func() string {
												if parent() == "" {
													return ""
												}
												return locales.CreateRoomSpaceMembers(cx, parentName())
											}, s.public.Get, s.busy.Get, s.public.Set),
											core.Show{
												When: func() bool { return !isSpace() },
												Then: func(cx *core.Scope) core.Node {
													return a.adwSwitchRowFunc(
														cx,
														func() string { return locales.CreateRoomEncrypted(cx) },
														func() string { return locales.CreateRoomEncryptedDesc(cx) },
														s.encrypted.Get,
														s.busy.Get,
														s.encrypted.Set,
													)
												},
											},
										)
									},
									Else: func(*core.Scope) core.Node {
										return core.Text{
											ContentFunc: func() string {
												if ready() {
													return text(locales.CreateRoomCreated, locales.CreateSpaceCreated)()
												}
												return text(locales.CreateRoomWaiting, locales.CreateSpaceWaiting)()
											},
											Style: core.Style{FontSize: uiPt(14), Color: theme.ColorText},
										}
									},
								},
								core.View{
									Style: core.Style{MinHeight: core.Pt(uiPt(36))},
									Children: []core.Node{
										core.Text{
											ContentFunc: s.errText.Get,
											Style:       core.Style{FontSize: uiPt(12.5), Color: theme.ColorDanger},
										},
									},
								},
							},
						},
					},
				},
			},
			Footer: []core.Node{
				a.adwCompactButton(cx, func() string { return locales.CommonClose(cx) }, adwButtonRegular, dismiss),
				core.View{
					TestID: "create-room-submit",
					LabelFunc: func() string {
						if s.created.Get() != "" {
							return openText()
						}
						return submitText()
					},
					Disabled: func() bool { return s.busy.Get() || (s.created.Get() != "" && !ready()) },
					OnPress:  func(core.PressEvent) { submit() },
					Style: core.Style{
						Height: core.Pt(uiPt(submitHeight)), Padding: edgesXY(uiPt(spinnerInset+spinnerSize+spinnerGap), 0), CornerRadius: uiPt(8),
						Position: core.Relative, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter,
						Background: theme.ColorAccent,
						Hover:      &core.Style{Opacity: core.Alpha(0.9)},
						Disabled:   &core.Style{Opacity: core.Alpha(0.5)},
					},
					Children: []core.Node{
						core.Show{
							When: s.busy.Get,
							Then: func(*core.Scope) core.Node {
								return core.View{
									Style:    core.Style{Position: core.Absolute, Left: core.Pt(uiPt(spinnerInset)), Top: core.Pt(uiPt((submitHeight - spinnerSize) / 2))},
									Children: []core.Node{nsui.Spinner{Size: uiPt(spinnerSize), LineWidth: uiPt(1.8), Tint: func() core.Color { return a.roles().OnAccent }}},
								}
							},
						},
						core.Text{
							ContentFunc: func() string {
								if s.created.Get() != "" {
									return openText()
								}
								return submitText()
							},
							Style: core.Style{FontSize: uiPt(13), FontWeight: core.FontWeightSemibold, Color: theme.ColorOnAccent},
						},
					},
				},
			},
		}
	})
}

// addToSpaceCause returns what stopped a created room from joining its space.
func addToSpaceCause(err error) error {
	joined, ok := err.(interface{ Unwrap() []error })
	if !ok {
		return err
	}
	var rest []error
	for _, e := range joined.Unwrap() {
		if !errors.Is(e, matrix.ErrAddToSpaceFailed) {
			rest = append(rest, e)
		}
	}
	if len(rest) == 0 {
		return err
	}
	return errors.Join(rest...)
}
