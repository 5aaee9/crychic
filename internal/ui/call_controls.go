// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/camera"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/microphone"
	"github.com/rs/zerolog/log"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/state"
)

func (a *App) applyCallDevices(cx *core.Scope, fn func(p *config.CallPrefs)) {
	a.setCallPrefs(fn)
	root := a.callScope(cx)
	prefs := a.audioPrefs()
	go func() {
		if err := a.calls.SetDevices(root, prefs); err != nil {
			log.Warn().Err(err).Msg("Failed to switch call audio devices")
		}
	}()
}

// callHasNotices reports whether there is any active audio or security notice
// worth surfacing for the running call.
func (a *App) callHasNotices() bool {
	st := a.activeCall.Get()
	if !st.Active() {
		return false
	}
	return st.UnknownStreams > 0 || st.SendHealth != state.CallSendOK || st.DirectCall != state.DirectCallNone || (st.Phase == state.CallConnected && !st.EchoCancellation) || st.PushToTalk
}

func (a *App) callNoticeSummary(cx *core.Scope) string {
	st := a.activeCall.Get()
	var parts []string
	if st.UnknownStreams > 0 {
		parts = append(parts, locales.CallUnknownStreams(cx))
	}
	if text := callSendHealthText(cx, st.SendHealth); text != "" {
		parts = append(parts, text)
	}
	switch st.DirectCall {
	case state.DirectCallDirect:
		parts = append(parts, locales.CallDirectNotice(cx))
	case state.DirectCallRelayed:
		parts = append(parts, locales.CallRelayedNotice(cx))
	}
	if st.Phase == state.CallConnected && !st.EchoCancellation {
		parts = append(parts, locales.CallNoEchoCancel(cx))
	}
	if st.PushToTalk {
		parts = append(parts, locales.CallPushToTalkHint(cx, keyLabel(a.pushToTalkKey())))
	}
	if len(parts) == 0 {
		return locales.CallNotices(cx)
	}
	return strings.Join(parts, "\n")
}

// callNoticesButton renders a quiet .flat icon button that opens a popover with
// active notices (unknown streams, missing echo cancellation, PTT hint), keeping
// both the sidebar dock and stage header free of vertical layout shift.
func (a *App) callNoticesButton(cx *core.Scope, testID string) core.Node {
	open := core.NewSignal(cx, false)
	noticeRow := func(icon func() *core.SVG, text func() string, warn bool) core.Node {
		return core.View{
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(8)},
			Children: []core.Node{
				core.Icon{
					SVG: icon(),
					StyleFunc: func() core.Style {
						p := a.roles()
						c := p.TextSecondary
						if warn {
							c = p.Warning
						}
						return core.Style{FontSize: uiPt(14), Color: c, FlexShrink: core.NoShrink}
					},
				},
				core.Text{
					ContentFunc: text,
					StyleFunc: func() core.Style {
						return core.Style{FontSize: uiPt(12.5), Color: a.roles().Text, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}
					},
				},
			},
		}
	}

	label := func() string { return locales.CallNotices(cx) }
	trigger := core.View{
		TestID:    testID,
		LabelFunc: label,
		Tooltip:   a.tooltipFunc(func() string { return a.callNoticeSummary(cx) }),
		StyleFunc: func() core.Style {
			p := a.roles()
			bg := core.Transparent
			if open.Get() {
				bg = p.Active
			}
			return core.Style{
				Width:          core.Pt(uiPt(28)),
				Height:         core.Pt(uiPt(28)),
				CornerRadius:   uiPt(7),
				Background:     bg,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				Cursor:         core.CursorPointer,
				FlexShrink:     core.NoShrink,
				Hover:          &core.Style{Background: p.Hover},
			}
		},
		Children: []core.Node{
			core.Icon{
				SVGFunc: func() *core.SVG {
					st := a.activeCall.Get()
					switch {
					case st.UnknownStreams > 0:
						return lucide.ShieldAlert()
					case st.SendHealth != state.CallSendOK:
						return lucide.MicOff()
					case st.DirectCall == state.DirectCallDirect:
						return lucide.Globe()
					case st.DirectCall == state.DirectCallRelayed:
						return lucide.Shield()
					case st.Phase == state.CallConnected && !st.EchoCancellation:
						return lucide.Headphones()
					default:
						return lucide.Mic()
					}
				},
				StyleFunc: func() core.Style {
					p := a.roles()
					c := p.TextSecondary
					st := a.activeCall.Get()
					if st.UnknownStreams > 0 || st.SendHealth != state.CallSendOK || st.DirectCall == state.DirectCallDirect {
						c = p.Warning
					}
					return core.Style{FontSize: uiPt(14), Color: c}
				},
			},
		},
	}

	return core.Show{
		When: a.callHasNotices,
		Then: func(cx *core.Scope) core.Node {
			return base.Popover{
				Open:          open.Get,
				OnOpenChange:  func(v bool, _ base.Reason) { open.Set(v) },
				Placement:     core.PlaceTop,
				Align:         core.AlignEnd,
				Offset:        uiPt(6),
				Margin:        uiPt(8),
				LabelFunc:     label,
				StartingStyle: core.Style{Opacity: core.Alpha(0), Transform: core.Transform{Scale: 0.96, TranslateY: uiPt(4)}},
				EndingStyle:   core.Style{Opacity: core.Alpha(0), Transform: core.Transform{Scale: 0.98}},
				PopupStyleFunc: func() core.Style {
					p := a.roles()
					return core.Style{
						Width:        core.Pt(uiPt(272)),
						MaxWidth:     core.Pct(90),
						Padding:      core.All(uiPt(12)),
						Gap:          uiPt(10),
						CornerRadius: uiPt(12),
						Background:   p.Popover,
						BorderWidth:  1,
						BorderColor:  p.Border,
						Color:        p.Text,
						FontFamily:   a.effectiveUIFontFamilyOverride(),
						Shadows:      []core.BoxShadow{{Offset: core.Point{Y: uiPt(6)}, Blur: uiPt(18), Color: p.Shadow}},
						Transition: core.Transition{
							Duration:   140 * time.Millisecond,
							Easing:     snappyCurve,
							Properties: core.TransitionOpacity | core.TransitionTransform,
						},
					}
				},
				Trigger: trigger,
				Children: []core.Node{
					core.Show{
						When: func() bool { return a.activeCall.Get().UnknownStreams > 0 },
						Then: func(cx *core.Scope) core.Node {
							return noticeRow(lucide.ShieldAlert, func() string { return locales.CallUnknownStreams(cx) }, true)
						},
					},
					core.Show{
						When: func() bool { return a.activeCall.Get().SendHealth != state.CallSendOK },
						Then: func(cx *core.Scope) core.Node {
							return noticeRow(lucide.MicOff, func() string { return callSendHealthText(cx, a.activeCall.Get().SendHealth) }, true)
						},
					},
					core.Show{
						When: func() bool { return a.activeCall.Get().DirectCall == state.DirectCallDirect },
						Then: func(cx *core.Scope) core.Node {
							return noticeRow(lucide.Globe, func() string { return locales.CallDirectNotice(cx) }, true)
						},
					},
					core.Show{
						When: func() bool { return a.activeCall.Get().DirectCall == state.DirectCallRelayed },
						Then: func(cx *core.Scope) core.Node {
							return noticeRow(lucide.Shield, func() string { return locales.CallRelayedNotice(cx) }, false)
						},
					},
					core.Show{
						When: func() bool {
							st := a.activeCall.Get()
							return st.Phase == state.CallConnected && !st.EchoCancellation
						},
						Then: func(cx *core.Scope) core.Node {
							return noticeRow(lucide.Headphones, func() string { return locales.CallNoEchoCancel(cx) }, false)
						},
					},
					core.Show{
						When: func() bool { return a.activeCall.Get().PushToTalk },
						Then: func(cx *core.Scope) core.Node {
							return noticeRow(lucide.Mic, func() string { return locales.CallPushToTalkHint(cx, keyLabel(a.pushToTalkKey())) }, false)
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Padding: core.Edges{Top: uiPt(2)}},
						Children: []core.Node{
							a.adwCompactButton(cx, func() string { return locales.CallSettings(cx) }, adwButtonRegular, func() {
								open.Set(false)
								a.openSettingsTab("voice")
							}),
						},
					},
				},
			}
		},
	}
}

// callMicButton renders the standard .flat monochrome microphone toggle.
// Right-clicking opens a quick microphone selector refreshed on open.
func (a *App) callMicButton(cx *core.Scope) core.Node {
	muted := func() bool { return a.activeCall.Get().Muted }
	ptt := func() bool { return a.activeCall.Get().PushToTalk }
	inputs := core.NewSignalFunc(cx, microphone.Devices(), slices.Equal[[]microphone.Device])

	mic := a.adwIconButtonFunc(cx,
		func() *core.SVG {
			if muted() {
				return lucide.MicOff()
			}
			return lucide.Mic()
		},
		func() string {
			if ptt() {
				return locales.CallPushToTalkHint(cx, keyLabel(a.pushToTalkKey()))
			}
			if muted() {
				return locales.CallUnmute(cx)
			}
			return locales.CallMute(cx)
		},
		muted,
		func() {
			if !ptt() {
				m := !muted()
				go a.calls.SetMuted(m)
			}
		},
	)
	mic.Disabled = ptt

	return a.adwContextMenu(
		core.Style{},
		func(open bool, _ base.Reason) {
			if open {
				inputs.Set(microphone.Devices())
			}
		},
		mic,
		a.adwContextMenuHeading(func() string { return locales.CallMicrophone(cx) }),
		a.adwContextMenuRadioItemFunc(nil, func() string { return locales.CallSystemDefault(cx) },
			func() bool { return a.callPrefs.Get().InputDevice == "" },
			func() { a.applyCallDevices(cx, func(p *config.CallPrefs) { p.InputDevice = "" }) }),
		core.Each(inputs.Get, func(d microphone.Device) string { return d.ID },
			func(cx *core.Scope, item func() microphone.Device, _ func() int) core.Node {
				return a.adwContextMenuRadioItemFunc(nil, func() string { return item().Name },
					func() bool { return a.callPrefs.Get().InputDevice == item().ID },
					func() {
						devID := item().ID
						a.applyCallDevices(cx, func(p *config.CallPrefs) { p.InputDevice = devID })
					})
			}),
		a.adwContextMenuSeparator(),
		a.adwContextMenuItemFunc(lucide.Settings, func() string { return locales.CallSettings(cx) }, func() { a.openSettingsTab("voice") }),
	)
}

// callLeaveIconButton matches adwCloseButton: neutral matte Fill at rest with a
// monochrome PhoneOff icon, transitioning smoothly to Danger on hover and press.
func (a *App) callLeaveIconButton(cx *core.Scope, testID string) core.Node {
	hovered := core.NewSignal(cx, false)
	pressed := core.NewSignal(cx, false)
	label := func() string { return locales.CallLeave(cx) }
	return core.View{
		TestID:    testID,
		LabelFunc: label,
		Tooltip:   a.tooltipFunc(label),
		OnMouseEnter: func(core.MouseEvent) {
			hovered.Set(true)
		},
		OnMouseLeave: func(core.MouseEvent) {
			hovered.Set(false)
			pressed.Set(false)
		},
		OnMouseDown: func(e core.MouseButtonEvent) {
			if a.backMouseButton(cx, e) {
				return
			}
			pressed.Set(true)
		},
		OnMouseUp: func(core.MouseButtonEvent) {
			pressed.Set(false)
		},
		OnPress: func(core.PressEvent) {
			hovered.Set(false)
			pressed.Set(false)
			a.leaveCall()
		},
		StyleFunc: func() core.Style {
			p := a.roles()
			bg := p.Fill
			if pressed.Get() {
				bg = p.Active.Over(p.Danger)
			} else if hovered.Get() {
				bg = p.Danger
			}
			return core.Style{
				Width:          core.Pt(uiPt(32)),
				Height:         core.Pt(uiPt(32)),
				CornerRadius:   uiPt(8),
				Background:     bg,
				FlexShrink:     core.NoShrink,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				Cursor:         core.CursorPointer,
				Transition: core.Transition{
					Duration:   120 * time.Millisecond,
					Easing:     snappyCurve,
					Properties: core.TransitionBackground,
				},
			}
		},
		Children: []core.Node{
			core.Icon{
				SVG: lucide.PhoneOff(),
				StyleFunc: func() core.Style {
					p := a.roles()
					fg := p.Text
					if hovered.Get() || pressed.Get() {
						fg = p.OnAccent
					}
					return core.Style{FontSize: uiPt(15), Color: fg}
				},
			},
		},
	}
}

// callCapabilityControls renders camera and screen-share .flat toggles only
// when advertised by ActiveCall.Capabilities.
func (a *App) callCapabilityControls(cx *core.Scope) core.Node {
	return core.Group{
		core.Show{
			When: func() bool { return a.activeCall.Get().Capabilities.Video },
			Then: func(cx *core.Scope) core.Node {
				camOn := func() bool { return a.activeCall.Get().CameraOn }
				btn := a.adwIconButtonFunc(cx,
					func() *core.SVG {
						if a.activeCall.Get().CameraPending {
							return lucide.X()
						}
						if camOn() {
							return lucide.Video()
						}
						return lucide.VideoOff()
					},
					func() string {
						if a.activeCall.Get().CameraPending {
							return locales.CommonCancel(cx)
						}
						if camOn() {
							return locales.CallCameraOff(cx)
						}
						return locales.CallCameraOn(cx)
					},
					camOn, func() {
						msg := locales.CallCameraFailed(cx)
						a.calls.ToggleVideo(state.CallStreamCamera, a.cameraVideoOptions(), func() { a.showToast(msg) })
					},
				)
				btn.TestID = "call-camera-toggle"
				return btn
			},
		},
		core.Show{
			When: func() bool { return a.activeCall.Get().Capabilities.ScreenShare },
			Then: func(cx *core.Scope) core.Node {
				sharing := func() bool { return a.activeCall.Get().ScreenSharing }
				btn := a.adwIconButtonFunc(cx,
					func() *core.SVG {
						if a.activeCall.Get().ScreenPending {
							return lucide.X()
						}
						if sharing() {
							return lucide.ScreenShareOff()
						}
						return lucide.ScreenShare()
					},
					func() string {
						if a.activeCall.Get().ScreenPending {
							return locales.CommonCancel(cx)
						}
						if sharing() {
							return locales.CallScreenShareStop(cx)
						}
						return locales.CallScreenShareStart(cx)
					},
					sharing, func() {
						msg := locales.CallScreenFailed(cx)
						opts := a.screenVideoOptions()
						// FIXME: re-enable once system audio capture is fixed.
						// opts.Audio = opts.Audio && a.activeCall.Get().Capabilities.ScreenAudio
						a.calls.ToggleVideo(state.CallStreamScreen, opts, func() { a.showToast(msg) })
					},
				)
				btn.TestID = "call-screenshare-toggle"
				return btn
			},
		},
		// FIXME: re-enable once system audio capture is fixed.
		// core.Show{
		// 	When: func() bool {
		// 		st := a.activeCall.Get()
		// 		return st.Capabilities.ScreenShare && st.Capabilities.ScreenAudio
		// 	},
		// 	Then: func(cx *core.Scope) core.Node {
		// 		audioOn := func() bool { return a.callPrefs.Get().ScreenAudio }
		// 		locked := func() bool {
		// 			st := a.activeCall.Get()
		// 			return st.ScreenSharing || st.ScreenPending
		// 		}
		// 		btn := a.adwIconButtonFunc(cx,
		// 			func() *core.SVG {
		// 				if audioOn() {
		// 					return lucide.Volume2()
		// 				}
		// 				return lucide.VolumeX()
		// 			},
		// 			func() string {
		// 				if audioOn() {
		// 					return locales.CallScreenAudioOff(cx)
		// 				}
		// 				return locales.CallScreenAudioOn(cx)
		// 			},
		// 			audioOn,
		// 			func() {
		// 				if locked() {
		// 					return
		// 				}
		// 				a.setCallPrefs(func(p *config.CallPrefs) { p.ScreenAudio = !p.ScreenAudio })
		// 			},
		// 		)
		// 		btn.Disabled = locked
		// 		btn.TestID = "call-screenaudio-toggle"
		// 		return btn
		// 	},
		// },
	}
}

// callStageControlBar is the calm, integrated bottom control row inside the room stage.
func (a *App) callStageControlBar(cx *core.Scope) core.Node {
	devLabel := func() string { return locales.CallDevices(cx) }
	devTrigger := a.adwIconButtonFunc(cx, lucide.Settings2, devLabel, nil, nil)
	return core.View{
		TestID: "call-stage-controls",
		Style: core.Style{
			Direction:      core.Row,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			Gap:            uiPt(4),
		},
		Children: []core.Node{
			a.callMicButton(cx),
			a.callCapabilityControls(cx),
			a.callDevicesDropdown(cx, core.AlignCenter, "call-stage-devices", devLabel, devTrigger, true, true),
			core.View{Style: core.Style{Width: core.Pt(uiPt(8))}},
			a.callLeaveIconButton(cx, "call-stage-leave"),
		},
	}
}

// callDockControls renders the compact .flat control row inside the sidebar Call Dock.
func (a *App) callDockControls(cx *core.Scope) core.Node {
	devLabel := func() string { return locales.CallDevices(cx) }
	devTrigger := a.adwIconButtonFunc(cx, lucide.Settings2, devLabel, nil, nil)
	return core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(4)},
		Children: []core.Node{
			a.callMicButton(cx),
			a.callCapabilityControls(cx),
			a.callDevicesDropdown(cx, core.AlignStart, "call-devices", devLabel, devTrigger, true, true),
			core.View{Style: core.Style{FlexGrow: 1}},
			a.callLeaveIconButton(cx, "call-dock-leave"),
		},
	}
}

func (a *App) callDevicesDropdown(cx *core.Scope, align core.Align, testID string, label func() string, trigger core.Node, includeInput, includeOutput bool) base.Menu {
	open := core.NewSignal(cx, false)
	inputs := core.NewSignalFunc(cx, microphone.Devices(), slices.Equal[[]microphone.Device])
	cameras := core.NewSignalFunc(cx, []camera.Device(nil), slices.Equal[[]camera.Device])
	refreshCameras := func() {
		camera.Devices(cx, func(devices []camera.Device, err error) {
			if err == nil {
				cameras.Set(devices)
			}
		})
	}

	var children []core.Node
	if includeInput {
		children = append(children,
			a.adwContextMenuHeading(func() string { return locales.CallMicrophone(cx) }),
			a.adwContextMenuRadioItemFunc(nil, func() string { return locales.CallSystemDefault(cx) },
				func() bool { return a.callPrefs.Get().InputDevice == "" },
				func() { a.applyCallDevices(cx, func(p *config.CallPrefs) { p.InputDevice = "" }) }),
			core.Each(inputs.Get, func(d microphone.Device) string { return d.ID },
				func(cx *core.Scope, item func() microphone.Device, _ func() int) core.Node {
					return a.adwContextMenuRadioItemFunc(nil, func() string { return item().Name },
						func() bool { return a.callPrefs.Get().InputDevice == item().ID },
						func() {
							devID := item().ID
							a.applyCallDevices(cx, func(p *config.CallPrefs) { p.InputDevice = devID })
						})
				}),
		)
	}
	if includeOutput {
		if len(children) > 0 {
			children = append(children, a.adwContextMenuSeparator())
		}
		children = append(children,
			a.adwContextMenuHeading(func() string { return locales.CallSpeaker(cx) }),
			a.adwContextMenuRadioItemFunc(nil, func() string { return locales.CallSystemDefault(cx) },
				func() bool { return a.callPrefs.Get().OutputDevice == "" },
				func() { a.applyCallDevices(cx, func(p *config.CallPrefs) { p.OutputDevice = "" }) }),
			core.Each(func() []audio.OutputDevice { return audio.OutputDevices(cx) },
				func(d audio.OutputDevice) string { return d.ID },
				func(cx *core.Scope, item func() audio.OutputDevice, _ func() int) core.Node {
					return a.adwContextMenuRadioItemFunc(nil, func() string { return item().Name },
						func() bool { return a.callPrefs.Get().OutputDevice == item().ID },
						func() {
							devID := item().ID
							a.applyCallDevices(cx, func(p *config.CallPrefs) { p.OutputDevice = devID })
						})
				}),
		)
	}
	children = append(children, core.Show{
		When: func() bool { return a.activeCall.Get().Capabilities.Video },
		Then: func(cx *core.Scope) core.Node {
			return core.Group{
				a.adwContextMenuSeparator(),
				a.adwContextMenuHeading(func() string { return locales.SettingsCamera(cx) }),
				a.adwContextMenuRadioItemFunc(nil, func() string { return locales.CallSystemDefault(cx) },
					func() bool { return a.callPrefs.Get().CameraDevice == "" },
					func() { a.setCallPrefs(func(p *config.CallPrefs) { p.CameraDevice = "" }) }),
				core.Each(cameras.Get, func(d camera.Device) string { return string(d.ID) },
					func(cx *core.Scope, item func() camera.Device, _ func() int) core.Node {
						return a.adwContextMenuRadioItemFunc(nil, func() string { return item().Name },
							func() bool { return a.callPrefs.Get().CameraDevice == string(item().ID) },
							func() {
								devID := string(item().ID)
								a.setCallPrefs(func(p *config.CallPrefs) { p.CameraDevice = devID })
							})
					}),
			}
		},
	})
	children = append(children,
		a.adwContextMenuSeparator(),
		a.adwContextMenuItemFunc(lucide.Settings, func() string { return locales.CallSettings(cx) }, func() { a.openSettingsTab("voice") }),
	)

	menu := a.adwDropdownMenu(core.Style{}, align, label, testID, trigger, children...)
	menu.Open = open.Get
	menu.OnOpenChange = func(v bool, _ base.Reason) {
		if v && includeInput {
			inputs.Set(microphone.Devices())
		}
		if v {
			refreshCameras()
		}
		open.Set(v)
	}
	return menu
}

// callSendHealthText says why this device's audio does not reach the call, or
// "" when it does.
func callSendHealthText(cx *core.Scope, h state.CallSendHealth) string {
	switch h {
	case state.CallSendNotPublished:
		return locales.CallSendNotPublished(cx)
	case state.CallSendUnconfirmed:
		return locales.CallSendUnconfirmed(cx)
	}
	return ""
}
