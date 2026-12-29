// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"github.com/nsgo-dev/nsgo/core"

	"crychic/internal/locales"
	"crychic/internal/state"
)

func primaryDockStream(st state.ActiveCall) (state.CallStream, bool) {
	for _, s := range st.Streams {
		if !s.Muted && s.Kind == state.CallStreamScreen {
			return s, true
		}
	}
	for _, s := range st.Streams {
		if !s.Muted {
			return s, true
		}
	}
	return state.CallStream{}, false
}

// callBar is the Call Dock in leftShell. On desktop/medium windows it stays
// hidden while the room's call stage is open so there is only one control bar
// on screen at a time; it appears when viewing another room, when the stage is
// collapsed, or when a call fails. Showing or hiding it animates the layout
// within layoutScope.
func (a *App) callBar(cx *core.Scope, layoutScope *core.Ref) core.Node {
	failed := func() bool { return a.activeCall.Get().Phase == state.CallFailed }
	visible := func() bool {
		st := a.activeCall.Get()
		if !st.Active() && st.Phase != state.CallFailed {
			return false
		}
		if a.isSinglePane() {
			return a.activePane.Get() != paneChat
		}
		if st.Active() && a.selectedInvite.Get() == "" && a.callStageVisible(a.selectedRoom.Get()) {
			return false
		}
		return true
	}
	animateLayoutOnToggle(cx, layoutScope, visible, a.dockLayoutGuard, motionSurfaceLayoutAnim)
	return core.Show{
		When: visible,
		Then: func(cx *core.Scope) core.Node {
			return core.Show{
				When: a.isSinglePane,
				Then: func(cx *core.Scope) core.Node { return a.compactCallStrip(cx, failed) },
				Else: func(cx *core.Scope) core.Node { return a.sidebarCallDock(cx, failed) },
			}
		},
	}
}

// compactChatCallBar renders the compact call strip inside chatPane when
// browsing another room or when the active room's call stage is collapsed.
// Showing or hiding it animates the layout within layoutScope.
func (a *App) compactChatCallBar(cx *core.Scope, layoutScope *core.Ref) core.Node {
	failed := func() bool { return a.activeCall.Get().Phase == state.CallFailed }
	visible := func() bool {
		if !a.isSinglePane() || a.activePane.Get() != paneChat {
			return false
		}
		st := a.activeCall.Get()
		if !st.Active() && st.Phase != state.CallFailed {
			return false
		}
		return !a.callStageVisible(a.selectedRoom.Get())
	}
	animateLayoutOnToggle(cx, layoutScope, visible, a.dockLayoutGuard, motionSurfaceLayoutAnim)
	return core.Show{
		When: visible,
		Then: func(cx *core.Scope) core.Node { return a.compactCallStrip(cx, failed) },
	}
}

func (a *App) sidebarCallDock(cx *core.Scope, failed func() bool) core.Node {
	return core.View{
		TestID: "call-bar",
		StyleFunc: func() core.Style {
			p := a.roles()
			return core.Style{
				FlexShrink:  core.NoShrink,
				Padding:     edgesXY(uiPt(12), uiPt(10)),
				Gap:         uiPt(8),
				Borders:     core.Edges{Top: 1},
				BorderColor: p.Hairline,
				Background:  p.Sidebar,
			}
		},
		Children: []core.Node{
			// Top row: signal status trigger + room/status summary + quiet notices trigger.
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(4)},
				Children: []core.Node{
					a.callStatsButton(cx, core.PlaceTop, core.AlignStart, "call-dock-stats"),
					core.View{
						LabelFunc: func() string { return locales.CallOpenRoom(cx) },
						Tooltip:   a.tooltipFunc(func() string { return locales.CallOpenRoom(cx) }),
						OnPress:   func(core.PressEvent) { a.openCallRoom() },
						StyleFunc: func() core.Style {
							p := a.roles()
							return core.Style{
								FlexGrow: 1, MinWidth: core.Pt(0),
								Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(8),
								Padding: edgesXY(uiPt(6), uiPt(4)), CornerRadius: uiPt(7), Cursor: core.CursorPointer,
								Hover: &core.Style{Background: p.Hover}, Active: &core.Style{Background: p.Active},
							}
						},
						Children: []core.Node{
							core.View{
								Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 1},
								Children: []core.Node{
									core.Text{
										ContentFunc: func() string { return a.activeCall.Get().RoomName },
										MaxLines:    1,
										StyleFunc: func() core.Style {
											return core.Style{FontSize: uiPt(13.5), FontWeight: core.FontWeightSemibold, Color: a.roles().Text}
										},
									},
									core.Text{
										TestID:      "call-bar-status",
										ContentFunc: func() string { return a.callStatusText(locales.For(cx)) },
										MaxLines:    2,
										StyleFunc: func() core.Style {
											p := a.roles()
											c := p.TextMuted
											if failed() {
												c = p.Danger
											}
											return core.Style{FontSize: uiPt(12), Color: c}
										},
									},
								},
							},
						},
					},
					a.callNoticesButton(cx, "call-dock-notices"),
				},
			},
			// Optional borderless mini stream preview when browsing another room during video/screen share.
			core.Show{
				When: func() bool {
					st := a.activeCall.Get()
					return st.Active() && st.HasVideoStreams()
				},
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						TestID:    "call-dock-preview",
						LabelFunc: func() string { return locales.CallShowStage(cx) },
						OnPress:   func(core.PressEvent) { a.openCallRoom() },
						StyleFunc: func() core.Style {
							return core.Style{
								Height:       core.Pt(uiPt(112)),
								CornerRadius: uiPt(8),
								Overflow:     core.Hidden,
								Background:   a.roles().Rail,
								Cursor:       core.CursorPointer,
							}
						},
						Children: []core.Node{
							core.Dynamic(func(cx *core.Scope) core.Node {
								if s, ok := primaryDockStream(a.activeCall.Get()); ok {
									return a.renderCallStreamSurface(cx, s)
								}
								return core.View{}
							}),
						},
					}
				},
			},
			// Bottom row: failure dismiss or flat monochrome controls.
			core.Show{
				When: failed,
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd},
						Children: []core.Node{
							a.adwCompactButton(cx, func() string { return locales.CallDismiss(cx) }, adwButtonRegular, func() { a.calls.Dismiss() }),
						},
					}
				},
				Else: a.callDockControls,
			},
		},
	}
}

func (a *App) compactCallStrip(cx *core.Scope, failed func() bool) core.Node {
	return core.View{
		TestID: "call-bar",
		StyleFunc: func() core.Style {
			p := a.roles()
			return core.Style{
				FlexShrink:  core.NoShrink,
				Direction:   core.Row,
				AlignItems:  core.AlignCenter,
				Gap:         uiPt(6),
				Padding:     edgesXY(uiPt(12), uiPt(8)),
				Borders:     core.Edges{Bottom: 1},
				BorderColor: p.Hairline,
				Background:  p.Sidebar,
			}
		},
		Children: []core.Node{
			a.callStatsButton(cx, core.PlaceBottom, core.AlignStart, "call-compact-stats"),
			core.View{
				LabelFunc: func() string { return locales.CallOpenRoom(cx) },
				OnPress:   func(core.PressEvent) { a.openCallRoom() },
				StyleFunc: func() core.Style {
					p := a.roles()
					return core.Style{
						FlexGrow: 1, MinWidth: core.Pt(0),
						Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(8),
						Padding: edgesXY(uiPt(4), uiPt(2)), CornerRadius: uiPt(7), Cursor: core.CursorPointer,
						Hover: &core.Style{Background: p.Hover},
					}
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 1},
						Children: []core.Node{
							core.Text{
								ContentFunc: func() string { return a.activeCall.Get().RoomName },
								MaxLines:    1,
								StyleFunc: func() core.Style {
									return core.Style{FontSize: uiPt(13), FontWeight: core.FontWeightSemibold, Color: a.roles().Text}
								},
							},
							core.Text{
								TestID:      "call-bar-status",
								ContentFunc: func() string { return a.callStatusText(locales.For(cx)) },
								MaxLines:    1,
								StyleFunc: func() core.Style {
									p := a.roles()
									c := p.TextMuted
									if failed() {
										c = p.Danger
									}
									return core.Style{FontSize: uiPt(11.5), Color: c}
								},
							},
						},
					},
				},
			},
			core.Show{
				When: failed,
				Then: func(cx *core.Scope) core.Node {
					return a.adwCompactButton(cx, func() string { return locales.CallDismiss(cx) }, adwButtonRegular, func() { a.calls.Dismiss() })
				},
				Else: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(4), FlexShrink: core.NoShrink},
						Children: []core.Node{
							a.callNoticesButton(cx, "call-compact-notices"),
							a.callMicButton(cx),
							a.callLeaveIconButton(cx, "call-compact-leave"),
						},
					}
				},
			},
		},
	}
}
