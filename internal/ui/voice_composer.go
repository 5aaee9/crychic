// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/microphone"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
)

const (
	// Shared waveform bar geometry for the composer recorder and playback cards.
	voiceBarWidth   float32 = 2.5
	voiceBarGap     float32 = 2.5
	voiceBarMinH    float32 = 3
	voiceBarRadius  float32 = voiceBarWidth / 2
	voiceWaveHeight         = 24
	voiceWavePad    float32 = 1
)

// voiceBarLayout computes how many bars fit in w and their horizontal step
// so the first bar starts at 0 and the last ends cleanly at w.
func voiceBarLayout(w float32) (count int, step float32) {
	if w <= voiceBarWidth {
		return 1, 0
	}
	count = max(int((w+voiceBarGap)/(voiceBarWidth+voiceBarGap)), 1)
	if count == 1 {
		return 1, 0
	}
	return count, (w - voiceBarWidth) / float32(count-1)
}

// composerOffersVoice reports whether cs's send button records a voice
// message: the composer holds nothing to send or edit, no call holds the
// microphone, and the device can record.
func (a *App) composerOffersVoice(cs *composerState) bool {
	if cs.editing.Get() != nil || strings.TrimSpace(cs.text.Get()) != "" {
		return false
	}
	if a.activeCall != nil && a.activeCall.Get().Active() {
		return false
	}
	if total, _, _ := a.roomUploadReadiness(a.composerTargetOf(cs)); total > 0 {
		return false
	}
	return microphone.Supported()
}

// composerRoundButton is the composer bar's 32 pt circular button style.
func composerRoundButton() core.Style {
	return core.Style{
		Width:          core.Pt(uiPt(32)),
		Height:         core.Pt(uiPt(32)),
		FlexShrink:     core.NoShrink,
		CornerRadius:   uiPt(999),
		AlignItems:     core.AlignCenter,
		JustifyContent: core.JustifyCenter,
	}
}

// voiceMicButton starts a voice recording; it takes the send button's place
// while the composer is empty.
func (a *App) voiceMicButton(cx *core.Scope, cs *composerState) core.Node {
	return core.View{
		TestID:    "composer-voice-record",
		LabelFunc: func() string { return locales.ChatVoiceRecord(cx) },
		Tooltip:   a.tooltipFunc(func() string { return locales.ChatVoiceRecord(cx) }),
		OnPress:   func(core.PressEvent) { a.startVoice(cx, cs) },
		StyleFunc: func() core.Style {
			st := composerRoundButton()
			st.Cursor = core.CursorPointer
			st.Hover = &core.Style{Background: a.roles().Hover}
			return st
		},
		Children: []core.Node{
			core.Icon{
				SVG: lucide.Mic(),
				StyleFunc: func() core.Style {
					return core.Style{FontSize: uiPt(16), Color: a.roles().TextSecondary}
				},
			},
		},
	}
}

// voiceRecordingBar replaces the composer's bar while it records: discard,
// a recording dot with the elapsed time, the live waveform, and send. It is
// as tall as the empty bar, so nothing around it moves.
func (a *App) voiceRecordingBar(cx *core.Scope, cs *composerState, onSent func(id.RoomID)) core.Node {
	phase := func() voicePhase { return cs.voiceNow().phase }
	canSend := func() bool { p := phase(); return p == voiceRecording || p == voiceStopped }
	busy := func() bool { p := phase(); return p == voiceStarting || p == voiceSending }
	return core.View{
		TestID: "composer-voice",
		StyleFunc: func() core.Style {
			_, _, minH, _ := composerMetrics(a.chatTextScaleFactor())
			return core.Style{
				Direction:  core.Row,
				AlignItems: core.AlignCenter,
				Padding:    edgesXY(uiPt(8), uiPt(6)),
				Gap:        uiPt(6),
				Height:     core.Pt(max(minH, uiPt(32)) + uiPt(12)),
			}
		},
		Children: []core.Node{
			core.View{
				TestID:    "composer-voice-discard",
				LabelFunc: func() string { return locales.ChatVoiceDiscard(cx) },
				Tooltip:   a.tooltipFunc(func() string { return locales.ChatVoiceDiscard(cx) }),
				OnPress:   func(core.PressEvent) { cs.discardVoice() },
				StyleFunc: func() core.Style {
					st := composerRoundButton()
					st.Cursor = core.CursorPointer
					st.Hover = &core.Style{Background: a.roles().Hover}
					return st
				},
				Children: []core.Node{
					core.Icon{
						SVG: lucide.Trash(),
						StyleFunc: func() core.Style {
							return core.Style{FontSize: uiPt(15), Color: a.roles().TextSecondary}
						},
					},
				},
			},
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(8), Padding: core.Edges{Left: uiPt(4), Right: uiPt(4)}, FlexShrink: core.NoShrink},
				Children: []core.Node{
					core.View{
						TestID: "composer-voice-dot",
						StyleFunc: func() core.Style {
							p := a.roles()
							st := core.Style{Width: core.Pt(uiPt(8)), Height: core.Pt(uiPt(8)), CornerRadius: uiPt(999), Background: p.TextFaint}
							if phase() == voiceRecording {
								st.Background = p.Danger
								st.Animation = core.KeyframeAnimation{Keyframes: core.KeyframesPulse, Duration: 1200 * time.Millisecond, FrameRate: motionPulseFPS}
							}
							return st
						},
					},
					core.Text{
						TestID:      "composer-voice-time",
						ContentFunc: func() string { return formatMediaDuration(cs.voiceNow().elapsed) },
						StyleFunc: func() core.Style {
							p := a.roles()
							c := p.TextMuted
							if phase() == voiceRecording {
								c = p.Text
							}
							return core.Style{
								FontSize:    a.chatTextPt(uiPt(13)),
								FontWeight:  core.FontWeightMedium,
								FontVariant: core.FontTabularNums,
								Color:       c,
							}
						},
					},
				},
			},
			core.Canvas{
				StyleFunc: func() core.Style {
					return core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Height: core.Pt(uiPt(voiceWaveHeight))}
				},
				Draw: func(d *core.Drawing, size core.Size) {
					v := cs.voiceNow()
					pr := a.roles()
					w, h := float32(size.Width), float32(size.Height)
					if w <= 0 || h <= 0 {
						return
					}
					n, step := voiceBarLayout(w)
					maxH := max(h-2*voiceWavePad, voiceBarMinH)
					samples := v.levels[max(len(v.levels)-n, 0):]
					start := n - len(samples)

					// Subtle baseline dots occupy slots not yet reached by the recording.
					if start > 0 {
						d.SetFillColor(pr.FillStrong).BeginPath()
						for i := 0; i < start; i++ {
							x := float32(i) * step
							if n == 1 {
								x = (w - voiceBarWidth) / 2
							}
							d.RoundRect(x, (h-voiceBarMinH)/2, voiceBarWidth, voiceBarMinH, voiceBarRadius)
						}
						d.Fill()
					}

					// Live samples anchor to the right edge and scroll leftward.
					if len(samples) > 0 {
						barColor := pr.FillStronger
						if v.phase == voiceRecording {
							barColor = pr.Accent
						}
						d.SetFillColor(barColor).BeginPath()
						for j, lvl := range samples {
							i := start + j
							bh := voiceBarMinH + min(max(lvl, 0), 1)*(maxH-voiceBarMinH)
							x := float32(i) * step
							if n == 1 {
								x = (w - voiceBarWidth) / 2
							}
							d.RoundRect(x, (h-bh)/2, voiceBarWidth, bh, voiceBarRadius)
						}
						d.Fill()
					}
				},
			},
			core.View{
				TestID:    "composer-voice-send",
				LabelFunc: func() string { return locales.ChatVoiceSend(cx) },
				Tooltip:   a.tooltipFunc(func() string { return locales.ChatVoiceSend(cx) }),
				OnPress:   func(core.PressEvent) { a.sendVoice(cx, cs, onSent) },
				StyleFunc: func() core.Style {
					p := a.roles()
					st := composerRoundButton()
					if canSend() {
						st.Background = p.Accent
						st.Cursor = core.CursorPointer
						st.Hover = &core.Style{Opacity: core.Alpha(0.90)}
					} else if busy() {
						st.Background = p.Hover
					}
					return st
				},
				Children: []core.Node{
					core.Show{
						When: busy,
						Then: func(*core.Scope) core.Node {
							return nsui.Spinner{Size: uiPt(15), LineWidth: uiPt(2), Tint: func() core.Color { return a.roles().TextSecondary }}
						},
						Else: func(*core.Scope) core.Node {
							return core.Icon{
								SVG: lucide.SendHorizontal(),
								StyleFunc: func() core.Style {
									return core.Style{FontSize: uiPt(15), Color: a.roles().OnAccent}
								},
							}
						},
					},
				},
			},
		},
	}
}
