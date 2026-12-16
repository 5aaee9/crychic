// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"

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
// collapsed, or when a call fails.
func (a *App) callBar(cx *core.Scope) core.Node {
	failed := func() bool { return a.activeCall.Get().Phase == state.CallFailed }
	return core.Show{
		When: func() bool {
			st := a.activeCall.Get()
			if !st.Active() && st.Phase != state.CallFailed {
				return false
			}
			if a.isCompact() {
				return a.mobilePane.Get() != "chat"
			}
			if st.Active() && a.selectedInvite.Get() == "" && a.callStageVisible(a.selectedRoom.Get()) {
				return false
			}
			return true
		},
		Then: func(cx *core.Scope) core.Node {
			return core.Show{
				When: a.isCompact,
				Then: func(cx *core.Scope) core.Node { return a.compactCallStrip(cx, failed) },
				Else: func(cx *core.Scope) core.Node { return a.sidebarCallDock(cx, failed) },
			}
		},
	}
}

// compactChatCallBar renders the compact call strip inside chatPane when
// browsing another room or when the active room's call stage is collapsed.
func (a *App) compactChatCallBar(cx *core.Scope) core.Node {
	failed := func() bool { return a.activeCall.Get().Phase == state.CallFailed }
	return core.Show{
		When: func() bool {
			if !a.isCompact() || a.mobilePane.Get() != "chat" {
				return false
			}
			st := a.activeCall.Get()
			if !st.Active() && st.Phase != state.CallFailed {
				return false
			}
			return !a.callStageVisible(a.selectedRoom.Get())
		},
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
				Padding:     edgesXY(12, 10),
				Gap:         8,
				Borders:     core.Edges{Top: 1},
				BorderColor: p.Hairline,
				Background:  p.Sidebar,
			}
		},
		Children: []core.Node{
			// Top row: room/status summary + quiet notices trigger (when applicable).
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4},
				Children: []core.Node{
					core.View{
						LabelFunc: func() string { return locales.CallOpenRoom(cx) },
						Tooltip:   a.tooltipFunc(func() string { return locales.CallOpenRoom(cx) }),
						OnPress:   func(core.PressEvent) { a.openCallRoom() },
						StyleFunc: func() core.Style {
							p := a.roles()
							return core.Style{
								FlexGrow: 1, MinWidth: core.Pt(0),
								Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8,
								Padding: edgesXY(6, 4), CornerRadius: 7, Cursor: core.CursorPointer,
								Hover: &core.Style{Background: p.Hover}, Active: &core.Style{Background: p.Active},
							}
						},
						Children: []core.Node{
							core.Icon{
								SVGFunc: func() *core.SVG {
									if failed() {
										return lucide.TriangleAlert()
									}
									return a.callQualityIcon()
								},
								LabelFunc: func() string { return a.callQualityText(locales.For(cx)) },
								StyleFunc: func() core.Style {
									p := a.roles()
									c := p.TextSecondary
									if failed() {
										c = p.Danger
									}
									return core.Style{FontSize: 15, Color: c, FlexShrink: core.NoShrink}
								},
							},
							core.View{
								Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 1},
								Children: []core.Node{
									core.Text{
										ContentFunc: func() string { return a.activeCall.Get().RoomName },
										MaxLines:    1,
										StyleFunc: func() core.Style {
											return core.Style{FontSize: 13.5, FontWeight: core.FontWeightSemibold, Color: a.roles().Text}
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
											return core.Style{FontSize: 12, Color: c}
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
								Height:       core.Pt(112),
								CornerRadius: 8,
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
				Gap:         6,
				Padding:     edgesXY(12, 8),
				Borders:     core.Edges{Bottom: 1},
				BorderColor: p.Hairline,
				Background:  p.Sidebar,
			}
		},
		Children: []core.Node{
			core.View{
				LabelFunc: func() string { return locales.CallOpenRoom(cx) },
				OnPress:   func(core.PressEvent) { a.openCallRoom() },
				StyleFunc: func() core.Style {
					p := a.roles()
					return core.Style{
						FlexGrow: 1, MinWidth: core.Pt(0),
						Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8,
						Padding: edgesXY(4, 2), CornerRadius: 7, Cursor: core.CursorPointer,
						Hover: &core.Style{Background: p.Hover},
					}
				},
				Children: []core.Node{
					core.Icon{
						SVGFunc: func() *core.SVG {
							if failed() {
								return lucide.TriangleAlert()
							}
							return a.callQualityIcon()
						},
						StyleFunc: func() core.Style {
							p := a.roles()
							c := p.TextSecondary
							if failed() {
								c = p.Danger
							}
							return core.Style{FontSize: 15, Color: c, FlexShrink: core.NoShrink}
						},
					},
					core.View{
						Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 1},
						Children: []core.Node{
							core.Text{
								ContentFunc: func() string { return a.activeCall.Get().RoomName },
								MaxLines:    1,
								StyleFunc: func() core.Style {
									return core.Style{FontSize: 13, FontWeight: core.FontWeightSemibold, Color: a.roles().Text}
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
									return core.Style{FontSize: 11.5, Color: c}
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
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, FlexShrink: core.NoShrink},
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
