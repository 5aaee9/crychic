// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"
	"strings"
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

// createRoomTarget says what the create dialog makes, and the space it goes in.
type createRoomTarget struct {
	Space  bool
	Parent id.RoomID
}

// openCreateRoom opens the create dialog for target. While an earlier
// creation is running or waiting to be opened, the dialog shows that one
// instead, so its outcome is not lost.
func (a *App) openCreateRoom(target createRoomTarget) {
	if a.isGuestAccount() {
		return
	}
	if !a.createRoomPending.GetUntracked() && a.createRoomTarget.GetUntracked() != target {
		a.createRoomTarget.Set(target)
	}
	a.createRoomOpen.Set(true)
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
		_ = a.rev.Get()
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
							a.spaceLinkTarget.Set(spaceLinkTarget{Space: core.Untracked(cx, a.selectedSpace.Get)})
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

func (a *App) createRoomDialog(cx *core.Scope) core.Node {
	name := core.NewSignal(cx, "")
	topic := core.NewSignal(cx, "")
	public := core.NewSignal(cx, false)
	encrypted := core.NewSignal(cx, true)
	busy := core.NewSignal(cx, false)
	errText := core.NewSignal(cx, "")
	createdRoom := core.NewSignal[id.RoomID](cx, "")
	// notInSpace is set when the room was created but not added to its space.
	notInSpace := core.NewSignal(cx, false)
	isSpace := func() bool { return a.createRoomTarget.Get().Space }
	parent := func() id.RoomID { return a.createRoomTarget.Get().Parent }
	parentName := func() string {
		_ = a.rev.Get()
		pid := parent()
		name := string(pid)
		a.store.WithRLock(func(store *state.Store) {
			if r := store.Rooms[pid]; r != nil && r.Name != "" {
				name = r.Name
			}
		})
		return name
	}
	resetDraft := func() {
		createdRoom.Set("")
		notInSpace.Set(false)
		name.Set("")
		topic.Set("")
		public.Set(false)
		encrypted.Set(true)
		errText.Set("")
	}
	cx.Effect(func() {
		_ = a.createRoomTarget.Get()
		cx.Untrack(resetDraft)
	})
	cx.Effect(func() {
		pending := busy.Get() || createdRoom.Get() != ""
		cx.Untrack(func() { a.createRoomPending.Set(pending) })
	})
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
		_ = a.rev.Get()
		roomID := createdRoom.Get()
		var joined bool
		a.store.WithRLock(func(store *state.Store) {
			joined = store.Rooms[roomID] != nil
		})
		return roomID != "" && joined
	}
	closeDialog := func() { a.createRoomOpen.Set(false) }
	submit := func() {
		if busy.Get() {
			return
		}
		if roomID := createdRoom.Get(); roomID != "" {
			if ready() {
				closeDialog()
				selected := a.selectedSpace.Get()
				inMatrixSpace := selected != "" && selected != state.SpaceIDHome && selected != state.SpaceIDDMs
				switch {
				case isSpace() && parent() != "":
					// A subspace is not on the rail, so its details show it.
					a.openDetails(cx, roomID)
				case isSpace():
					a.navigateSpace(roomID)
				default:
					if parent() == "" || notInSpace.Get() || !inMatrixSpace {
						a.navigateSpace(state.SpaceIDHome)
					}
					a.navigateRoom(roomID)
				}
				resetDraft()
			}
			return
		}
		if strings.TrimSpace(name.Get()) == "" {
			errText.Set(text(locales.CreateRoomNameRequired, locales.CreateSpaceNameRequired)())
			return
		}
		create := a.createRoomHook
		if create == nil && a.matrix != nil {
			create = a.matrix.CreateRoom
		}
		if create == nil {
			errText.Set(locales.ErrClientUnavailable(cx))
			return
		}
		options := matrix.CreateRoomOptions{Name: name.Get(), Topic: topic.Get(), Public: public.Get(), Encrypted: encrypted.Get(), Parent: parent()}
		if isSpace() {
			options.Encrypted = false
			options.Space = true
		}
		busy.Set(true)
		errText.Set("")
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			roomID, err := create(ctx, options)
			cx.Post(func() {
				busy.Set(false)
				if roomID != "" && errors.Is(err, matrix.ErrAddToSpaceFailed) {
					notInSpace.Set(true)
					errText.Set(locales.CreateRoomNotAddedToSpace(cx, parentName(), a.inlineMatrixError(locales.For(cx), addToSpaceCause(err))))
					createdRoom.Set(roomID)
					return
				}
				if err != nil {
					errText.Set(a.inlineMatrixError(locales.For(cx), err))
					return
				}
				createdRoom.Set(roomID)
			})
		}()
	}
	const (
		submitHeight = 34
		spinnerSize  = 14
		spinnerInset = 16
		spinnerGap   = 8
	)
	return a.adwPopup(cx, adwPopupSpec{
		Open:             a.createRoomOpen.Get,
		OnOpenChange:     func(open bool, _ base.Reason) { a.createRoomOpen.Set(open) },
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
								When: func() bool { return createdRoom.Get() == "" },
								Then: func(cx *core.Scope) core.Node {
									return a.adwBoxedList(cx,
										core.Show{
											When: func() bool { return parent() != "" },
											Then: func(cx *core.Scope) core.Node {
												return a.adwActionRowFunc(cx, func() string { return locales.CreateRoomParent(cx) }, nil, core.Text{
													ContentFunc: parentName,
													MaxLines:    1,
													StyleFunc: func() core.Style {
														return core.Style{FontSize: uiPt(13.5), Color: a.roles().TextSecondary, FlexShrink: core.Shrink(1)}
													},
												}, nil)
											},
										},
										a.adwEntryRowFunc(cx, func() string { return locales.RoomSettingsNameLabel(cx) }, nil, name, false, submit),
										func() core.Node {
											topicRef := new(core.Ref)
											return core.View{
												NoFocus: true,
												OnPress: func(core.PressEvent) { topicRef.Focus() },
												StyleFunc: func() core.Style {
													return core.Style{
														Padding: core.Edges{Left: uiPt(14), Right: uiPt(14), Top: uiPt(8), Bottom: uiPt(8)},
														Gap:     uiPt(4),
														Hover:   &core.Style{Background: a.roles().Hover},
													}
												},
												Children: []core.Node{
													core.Text{
														ContentFunc: func() string { return locales.RoomSettingsTopicLabel(cx) },
														MaxLines:    1,
														StyleFunc: func() core.Style {
															return core.Style{
																FontSize:   uiPt(11.5),
																FontWeight: core.FontWeightMedium,
																Color:      a.roles().TextMuted,
															}
														},
													},
													func() core.Node {
														topicSel := newInputSelectionTracker(cx)
														return a.adwTextInputMenu(cx, textInputMenuOptions{
															Ref:      topicRef,
															Value:    topic.GetUntracked,
															Sel:      topicSel,
															Markdown: true,
															Style:    core.Style{MinWidth: core.Pt(0)},
														}, core.Input{
															Ref:               topicRef,
															Value:             topic.Get,
															Multiline:         true,
															SubmitBehavior:    core.SubmitBehaviorNewline,
															OnChange:          topic.Set,
															OnSelectionChange: topicSel.OnChange,
															StyleFunc: func() core.Style {
																return core.Style{
																	MinWidth:   core.Pt(0),
																	MinHeight:  core.Pt(uiPt(42)),
																	MaxHeight:  core.Pt(uiPt(96)),
																	FontSize:   uiPt(13.5),
																	LineHeight: uiPt(19),
																	Color:      a.roles().Text,
																}
															},
														})
													}(),
												},
											}
										}(),
										a.adwSwitchRowFunc(cx, func() string { return locales.CreateRoomPublic(cx) }, func() string {
											if parent() == "" {
												return ""
											}
											return locales.CreateRoomSpaceMembers(cx, parentName())
										}, public.Get, busy.Get, public.Set),
										core.Show{
											When: func() bool { return !isSpace() },
											Then: func(cx *core.Scope) core.Node {
												return a.adwSwitchRowFunc(cx, func() string { return locales.CreateRoomEncrypted(cx) }, nil, encrypted.Get, busy.Get, encrypted.Set)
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
										StyleFunc: func() core.Style { return core.Style{FontSize: uiPt(14), Color: a.roles().Text} },
									}
								},
							},
							core.View{
								Style: core.Style{MinHeight: core.Pt(uiPt(36))},
								Children: []core.Node{
									core.Text{
										ContentFunc: errText.Get,
										StyleFunc:   func() core.Style { return core.Style{FontSize: uiPt(12.5), Color: a.roles().Danger} },
									},
								},
							},
						},
					},
				},
			},
		},
		Footer: []core.Node{
			a.adwCompactButton(cx, func() string { return locales.CommonClose(cx) }, adwButtonRegular, closeDialog),
			core.View{
				TestID: "create-room-submit",
				LabelFunc: func() string {
					if createdRoom.Get() != "" {
						return openText()
					}
					return submitText()
				},
				Disabled: func() bool { return busy.Get() || (createdRoom.Get() != "" && !ready()) },
				OnPress:  func(core.PressEvent) { submit() },
				StyleFunc: func() core.Style {
					return core.Style{
						Height: core.Pt(uiPt(submitHeight)), Padding: edgesXY(uiPt(spinnerInset+spinnerSize+spinnerGap), 0), CornerRadius: uiPt(8),
						Position: core.Relative, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter,
						Background: a.roles().Accent,
						Hover:      &core.Style{Opacity: core.Alpha(0.9)},
						Disabled:   &core.Style{Opacity: core.Alpha(0.5)},
					}
				},
				Children: []core.Node{
					core.Show{
						When: busy.Get,
						Then: func(*core.Scope) core.Node {
							return core.View{
								Style:    core.Style{Position: core.Absolute, Left: core.Pt(uiPt(spinnerInset)), Top: core.Pt(uiPt((submitHeight - spinnerSize) / 2))},
								Children: []core.Node{nsui.Spinner{Size: uiPt(spinnerSize), LineWidth: uiPt(1.8), Tint: func() core.Color { return a.roles().OnAccent }}},
							}
						},
					},
					core.Text{
						ContentFunc: func() string {
							if createdRoom.Get() != "" {
								return openText()
							}
							return submitText()
						},
						StyleFunc: func() core.Style {
							return core.Style{FontSize: uiPt(13), FontWeight: core.FontWeightSemibold, Color: a.roles().OnAccent}
						},
					},
				},
			},
		},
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
