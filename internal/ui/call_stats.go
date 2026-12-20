// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/base/plot"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"

	"crychic/internal/locales"
	"crychic/internal/rtc"
	"crychic/internal/state"
)

func (a *App) callStatsSnapshot() rtc.CallStats {
	if a.callStatsOverride != nil {
		return a.callStatsOverride()
	}
	if a.calls == nil {
		return rtc.CallStats{}
	}
	return a.calls.Stats()
}

func formatBitrate(bps float64) string {
	switch {
	case bps >= 1_000_000:
		return fmt.Sprintf("%.1f Mbps", bps/1_000_000)
	case bps >= 1_000:
		return fmt.Sprintf("%.0f kbps", bps/1_000)
	default:
		return fmt.Sprintf("%.0f bps", math.Max(bps, 0))
	}
}

func formatLossPct(has bool, pct float64) string {
	if !has {
		return "-"
	}
	return fmt.Sprintf("%.1f%%", math.Max(pct, 0))
}

func callPhaseTitle(cx *core.Scope, st state.ActiveCall) string {
	msgs := locales.For(cx)
	switch st.Phase {
	case state.CallConnecting:
		return msgs.CallConnecting()
	case state.CallReconnecting:
		return msgs.CallReconnecting()
	case state.CallFailed:
		return msgs.CallFailed()
	default:
		switch st.Quality {
		case state.CallQualityFair:
			return msgs.CallQualityFair()
		case state.CallQualityPoor:
			return msgs.CallQualityPoor()
		default:
			return msgs.CallQualityGood()
		}
	}
}

func callTopologyText(cx *core.Scope, topo rtc.CallTopology, relayOnly bool) string {
	switch topo {
	case rtc.CallTopologySFU:
		return locales.CallStatsTopologySFU(cx)
	case rtc.CallTopologyFullMesh:
		if relayOnly {
			return locales.CallStatsTopologyMesh(cx) + " (" + locales.CallStatsRelayed(cx) + ")"
		}
		return locales.CallStatsTopologyMesh(cx)
	case rtc.CallTopologyHybrid:
		return locales.CallStatsTopologyHybrid(cx)
	default:
		return ""
	}
}

func callEncryptionText(cx *core.Scope, enc rtc.CallEncryptionMode) string {
	switch enc {
	case rtc.CallEncryptionE2EE:
		return locales.CallStatsEncryptionE2EE(cx)
	case rtc.CallEncryptionDTLS:
		return locales.CallStatsEncryptionDTLS(cx)
	case rtc.CallEncryptionNone:
		return locales.CallStatsEncryptionNone(cx)
	default:
		return ""
	}
}

func callProtocolText(proto rtc.TransportProtocol) string {
	switch proto {
	case rtc.TransportProtocolUDP:
		return "UDP"
	case rtc.TransportProtocolTCP:
		return "TCP"
	default:
		return ""
	}
}

func callCandidateText(cx *core.Scope, kind rtc.ICECandidateKind) string {
	switch kind {
	case rtc.ICECandidateHost:
		return locales.CallStatsCandHost(cx)
	case rtc.ICECandidateServerReflexive:
		return locales.CallStatsCandSrflx(cx)
	case rtc.ICECandidatePeerReflexive:
		return locales.CallStatsCandPrflx(cx)
	case rtc.ICECandidateRelay:
		return locales.CallStatsCandRelay(cx)
	default:
		return ""
	}
}

func callCandidatePairText(cx *core.Scope, local, remote rtc.ICECandidateKind) string {
	l := callCandidateText(cx, local)
	r := callCandidateText(cx, remote)
	switch {
	case l != "" && r != "":
		if l == r {
			return l
		}
		return l + " -> " + r
	case l != "":
		return l
	default:
		return r
	}
}

func callHeaderSubtitle(cx *core.Scope, s rtc.CallStats) string {
	var parts []string
	if topo := callTopologyText(cx, s.Connection.Topology, s.Connection.RelayOnly); topo != "" {
		parts = append(parts, topo)
	}
	if proto := callProtocolText(s.Connection.Protocol); proto != "" {
		parts = append(parts, proto)
	}
	if s.Active {
		if enc := callEncryptionText(cx, s.Connection.Encryption); enc != "" {
			parts = append(parts, enc)
		}
	}
	return strings.Join(parts, " · ")
}

func callPrimarySFULabel(c rtc.CallConnectionStats) string {
	for _, sfu := range c.SFUs {
		if sfu.Publishing && sfu.Host != "" {
			if sfu.Region != "" {
				return sfu.Host + " (" + sfu.Region + ")"
			}
			return sfu.Host
		}
	}
	for _, sfu := range c.SFUs {
		if sfu.Host != "" {
			if sfu.Region != "" {
				return sfu.Host + " (" + sfu.Region + ")"
			}
			return sfu.Host
		}
	}
	return ""
}

func callTransportSummary(cx *core.Scope, c rtc.CallConnectionStats) string {
	var parts []string
	if pair := callCandidatePairText(cx, c.LocalCandidate, c.RemoteCandidate); pair != "" {
		parts = append(parts, pair)
	}
	if proto := callProtocolText(c.Protocol); proto != "" {
		parts = append(parts, proto)
	}
	if c.ProxyActive {
		parts = append(parts, locales.CallStatsViaProxy(cx))
	}
	return strings.Join(parts, " · ")
}

func callAudioFormatTitle(cx *core.Scope, audio rtc.CallAudioStats) string {
	var parts []string
	if audio.SampleRate > 0 {
		if audio.SampleRate%1000 == 0 {
			parts = append(parts, fmt.Sprintf("%d kHz", audio.SampleRate/1000))
		} else {
			parts = append(parts, fmt.Sprintf("%.1f kHz", float64(audio.SampleRate)/1000))
		}
	}
	if audio.Codec != "" {
		parts = append(parts, audio.Codec)
	}
	if len(parts) == 0 {
		return locales.CallStatsAudio(cx)
	}
	return strings.Join(parts, " · ")
}

func callAudioSummarySubtitle(cx *core.Scope, audio rtc.CallAudioStats) string {
	var parts []string
	var proc []string
	if audio.EchoCancellation {
		proc = append(proc, locales.CallStatsAEC(cx))
	}
	if audio.NoiseSuppression {
		proc = append(proc, locales.CallStatsNS(cx))
	}
	if audio.AutoGainControl {
		proc = append(proc, locales.CallStatsAGC(cx))
	}
	if len(proc) > 0 {
		parts = append(parts, strings.Join(proc, " / "))
	} else if audio.SampleRate > 0 {
		parts = append(parts, locales.CallStatsOff(cx))
	}
	if audio.CaptureDrops > 0 {
		parts = append(parts, locales.CallStatsDropsCount(cx, int(audio.CaptureDrops)))
	}
	if audio.RenderUnderruns > 0 {
		parts = append(parts, locales.CallStatsUnderrunsCount(cx, int(audio.RenderUnderruns)))
	}
	return strings.Join(parts, " · ")
}

// callStatsStateIcon renders the call signal symbol or a spinner while connecting.
func (a *App) callStatsStateIcon(cx *core.Scope, bright func() bool) core.Node {
	return core.Show{
		When: func() bool {
			ph := a.activeCall.Get().Phase
			return ph == state.CallConnecting || ph == state.CallReconnecting
		},
		Then: func(cx *core.Scope) core.Node {
			return nsui.Spinner{
				Size:      uiPt(14),
				LineWidth: uiPt(1.8),
				Tint:      func() core.Color { return a.roles().TextSecondary },
			}
		},
		Else: func(cx *core.Scope) core.Node {
			return core.Icon{
				SVGFunc: func() *core.SVG {
					if a.activeCall.Get().Phase == state.CallFailed {
						return lucide.TriangleAlert()
					}
					return a.callQualityIcon()
				},
				StyleFunc: func() core.Style {
					p := a.roles()
					st := a.activeCall.Get()
					c := p.TextSecondary
					switch {
					case st.Phase == state.CallFailed:
						c = p.Danger
					case st.Quality == state.CallQualityPoor:
						c = p.Warning
					case st.Quality == state.CallQualityFair:
						c = p.TextMuted
					case bright != nil && bright():
						c = p.Text
					}
					return core.Style{FontSize: uiPt(15), Color: c, FlexShrink: core.NoShrink}
				},
			}
		},
	}
}

// callStatsButton renders the permanent .flat signal trigger that opens the
// live call status popover without introducing horizontal layout shift.
func (a *App) callStatsButton(cx *core.Scope, placement core.Placement, align core.Align, testID string) core.Node {
	open := core.NewSignal(cx, false)
	label := func() string { return callPhaseTitle(cx, a.activeCall.Get()) }
	tooltip := func() string {
		st := a.activeCall.Get()
		base := callPhaseTitle(cx, st)
		if st.Phase == state.CallConnected {
			_ = a.callTick.Get()
			if s := a.callStatsSnapshot(); s.Active && s.Network.HasRTT {
				return base + " · " + formatLatency(s.Network.RTTMs)
			}
		}
		return base
	}
	trigger := core.View{
		TestID:    testID,
		Role:      core.RoleButton,
		LabelFunc: label,
		Tooltip:   a.tooltipFunc(tooltip),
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
			a.callStatsStateIcon(cx, open.Get),
		},
	}

	return base.Popover{
		Open:          open.Get,
		OnOpenChange:  func(v bool, _ base.Reason) { open.Set(v) },
		Placement:     placement,
		Align:         align,
		Offset:        uiPt(6),
		Margin:        uiPt(8),
		LabelFunc:     func() string { return locales.CallStatsTitle(cx) },
		StartingStyle: core.Style{Opacity: core.Alpha(0), Transform: core.Transform{Scale: 0.96, TranslateY: uiPt(4)}},
		EndingStyle:   core.Style{Opacity: core.Alpha(0), Transform: core.Transform{Scale: 0.98}},
		PopupStyleFunc: func() core.Style {
			p := a.roles()
			return core.Style{
				Width:        core.Pt(uiPt(308)),
				MaxWidth:     core.Pct(92),
				CornerRadius: uiPt(12),
				Background:   p.Popover,
				BorderWidth:  1,
				BorderColor:  p.Border,
				Color:        p.Text,
				FontFamily:   a.effectiveUIFontFamilyOverride(),
				Overflow:     core.Hidden,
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
				When: open.Get,
				Then: func(cx *core.Scope) core.Node { return a.callStatsPopoverContent(cx, open) },
			},
		},
	}
}

// useLiveCallStats polls Controller.Stats() at 1 Hz only while cx is alive.
func (a *App) useLiveCallStats(cx *core.Scope) func() rtc.CallStats {
	snap := core.NewSignalFunc(cx, a.callStatsSnapshot(), func(rtc.CallStats, rtc.CallStats) bool { return false })
	var tick func()
	var stop func() bool
	tick = func() {
		snap.Set(a.callStatsSnapshot())
		stop = cx.AfterFunc(time.Second, tick)
	}
	stop = cx.AfterFunc(time.Second, tick)
	cx.Cleanup(func() {
		if stop != nil {
			stop()
		}
	})
	cx.Effect(func() {
		_ = a.activeCall.Get().Phase
		cx.Untrack(func() { snap.Set(a.callStatsSnapshot()) })
	})
	return snap.Get
}

func (a *App) callStatsPopoverContent(cx *core.Scope, open *core.Signal[bool]) core.Node {
	stats := a.useLiveCallStats(cx)
	p := a.roles

	header := core.View{
		TestID: "call-stats-popover",
		Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(10), Padding: core.Edges{Left: uiPt(16), Top: uiPt(14), Right: uiPt(16), Bottom: uiPt(12)}},
		Children: []core.Node{
			core.View{
				Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: uiPt(2)},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(8)},
						Children: []core.Node{
							a.callStatsStateIcon(cx, func() bool { return true }),
							core.Text{
								ContentFunc: func() string { return callPhaseTitle(cx, a.activeCall.Get()) },
								MaxLines:    1,
								StyleFunc: func() core.Style {
									return core.Style{FontSize: uiPt(14.5), FontWeight: core.FontWeightBold, Color: p().Text}
								},
							},
						},
					},
					core.Show{
						When: func() bool {
							st := a.activeCall.Get()
							if st.Phase == state.CallFailed {
								return true
							}
							return callHeaderSubtitle(cx, stats()) != ""
						},
						Then: func(cx *core.Scope) core.Node {
							return core.Text{
								ContentFunc: func() string {
									st := a.activeCall.Get()
									if st.Phase == state.CallFailed {
										return a.callFailureText(locales.For(cx), st)
									}
									return callHeaderSubtitle(cx, stats())
								},
								MaxLines: 2,
								StyleFunc: func() core.Style {
									c := p().TextMuted
									if a.activeCall.Get().Phase == state.CallFailed {
										c = p().Danger
									}
									return core.Style{FontSize: uiPt(12), Color: c}
								},
							}
						},
					},
				},
			},
		},
	}

	latency := a.callStatsMetric(cx,
		func() string { return locales.ConnLatency(cx) },
		func() string {
			n := stats().Network
			if n.HasRTT {
				return formatLatency(n.RTTMs)
			}
			return locales.ConnMeasuring(cx)
		},
		func() string {
			n := stats().Network
			if n.HasJitter {
				return locales.CallStatsJitterShort(cx, formatLatency(n.JitterMs))
			}
			return ""
		},
		func() []float64 { return stats().Network.RTTHistoryMs },
		func() core.Color { return p().Accent },
		uiPt(32),
	)

	bitrate := a.callStatsMetric(cx,
		func() string { return locales.CallStatsBitrate(cx) },
		func() string {
			n := stats().Network
			return "↓ " + formatBitrate(n.RxBitrateBps) + "  ↑ " + formatBitrate(n.TxBitrateBps)
		},
		nil,
		func() []float64 {
			n := stats().Network
			count := max(len(n.RxBitrateHistory), len(n.TxBitrateHistory))
			out := make([]float64, count)
			for i := range count {
				var v float64
				if i < len(n.RxBitrateHistory) {
					v += n.RxBitrateHistory[i]
				}
				if i < len(n.TxBitrateHistory) {
					v += n.TxBitrateHistory[i]
				}
				out[i] = v
			}
			return out
		},
		func() core.Color { return p().Info },
		uiPt(32),
	)

	lossAndTotals := core.View{
		Style: core.Style{Padding: core.Edges{Left: uiPt(16), Top: uiPt(4), Right: uiPt(16), Bottom: uiPt(12)}, Gap: uiPt(4)},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignBaseline, JustifyContent: core.JustifySpaceBetween, Gap: uiPt(8)},
				Children: []core.Node{
					core.Text{
						ContentFunc: func() string { return locales.CallStatsPacketLoss(cx) },
						StyleFunc: func() core.Style {
							return core.Style{FontSize: uiPt(12), FontWeight: core.FontWeightMedium, Color: p().TextSecondary}
						},
					},
					core.Text{
						ContentFunc: func() string {
							n := stats().Network
							return "↓ " + formatLossPct(n.HasRxLoss, n.RxLossPct) + "  ↑ " + formatLossPct(n.HasTxLoss, n.TxLossPct)
						},
						MaxLines: 1,
						StyleFunc: func() core.Style {
							n := stats().Network
							c := p().Text
							if n.HasRxLoss || n.HasTxLoss {
								worst := math.Max(n.RxLossPct, n.TxLossPct)
								switch {
								case worst > 5:
									c = p().Danger
								case worst > 2:
									c = p().Warning
								}
							}
							return core.Style{FontSize: uiPt(12.5), FontWeight: core.FontWeightSemibold, Color: c, FontVariant: core.FontTabularNums}
						},
					},
				},
			},
			core.Text{
				ContentFunc: func() string {
					n := stats().Network
					return locales.ConnTotals(cx, formatByteSize(int64(n.RxBytes)), formatByteSize(int64(n.TxBytes)))
				},
				StyleFunc: func() core.Style {
					return core.Style{FontSize: uiPt(11.5), Color: p().TextSubtle, FontVariant: core.FontTabularNums}
				},
			},
		},
	}

	connRow := a.callStatsSummaryRow(cx,
		core.Icon{
			SVGFunc: func() *core.SVG {
				switch stats().Connection.Topology {
				case rtc.CallTopologySFU, rtc.CallTopologyHybrid:
					return lucide.Server()
				case rtc.CallTopologyFullMesh:
					return lucide.Globe()
				default:
					return lucide.Network()
				}
			},
			StyleFunc: func() core.Style {
				return core.Style{FontSize: uiPt(15), Color: p().TextSecondary, FlexShrink: core.NoShrink}
			},
		},
		func() string {
			c := stats().Connection
			if host := callPrimarySFULabel(c); host != "" {
				return host
			}
			if topo := callTopologyText(cx, c.Topology, c.RelayOnly); topo != "" {
				return topo
			}
			return locales.CallStatsConnection(cx)
		},
		func() string { return callTransportSummary(cx, stats().Connection) },
	)

	audioRow := a.callStatsSummaryRow(cx,
		core.Icon{
			SVG: lucide.AudioLines(),
			StyleFunc: func() core.Style {
				return core.Style{FontSize: uiPt(15), Color: p().TextSecondary, FlexShrink: core.NoShrink}
			},
		},
		func() string { return callAudioFormatTitle(cx, stats().Audio) },
		func() string { return callAudioSummarySubtitle(cx, stats().Audio) },
	)

	detailsRow := withTestID(
		a.adwActionRowFunc(cx,
			func() string { return locales.CallStatsDetails(cx) },
			nil,
			adwRowTrailingIcon(core.Icon{
				SVG:       lucide.ChevronRight(),
				StyleFunc: func() core.Style { return core.Style{FontSize: uiPt(15), Color: p().TextSecondary} },
			}),
			func() {
				open.Set(false)
				if a.callStatsOpen != nil {
					a.callStatsOpen.Set(true)
				}
			},
		),
		"call-stats-open-details",
	)

	return core.View{
		Children: []core.Node{
			header,
			core.Show{
				When: func() bool { return a.activeCall.Get().Phase == state.CallConnected },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Children: []core.Node{
							hairline(a),
							core.View{Style: core.Style{Padding: core.Edges{Top: uiPt(4)}}, Children: []core.Node{latency, bitrate}},
							lossAndTotals,
							hairline(a),
							connRow,
							hairline(a),
							audioRow,
						},
					}
				},
			},
			core.Show{
				When: func() bool { return a.activeCall.Get().Active() },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Children: []core.Node{
							hairline(a),
							detailsRow,
						},
					}
				},
			},
		},
	}
}

func (a *App) callStatsSummaryRow(_ *core.Scope, icon core.Node, title, subtitle func() string) core.Node {
	p := a.roles
	return core.View{
		Style: core.Style{
			Direction:  core.Row,
			AlignItems: core.AlignCenter,
			Gap:        uiPt(10),
			Padding:    edgesXY(uiPt(16), uiPt(9)),
		},
		Children: []core.Node{
			icon,
			core.View{
				Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: uiPt(2)},
				Children: []core.Node{
					core.Text{
						ContentFunc: title,
						MaxLines:    1,
						StyleFunc: func() core.Style {
							return core.Style{FontSize: uiPt(13), FontWeight: core.FontWeightMedium, Color: p().Text}
						},
					},
					core.Show{
						When: func() bool { return subtitle != nil && subtitle() != "" },
						Then: func(*core.Scope) core.Node {
							return core.Text{
								ContentFunc: subtitle,
								MaxLines:    1,
								StyleFunc: func() core.Style {
									return core.Style{FontSize: uiPt(11.5), Color: p().TextMuted, FontVariant: core.FontTabularNums}
								},
							}
						},
					},
				},
			},
		},
	}
}

// callStatsMetric renders a label, live value, optional secondary caption, and sparkline.
func (a *App) callStatsMetric(
	_ *core.Scope,
	label, value, sub func() string,
	history func() []float64,
	tone func() core.Color,
	height core.Points,
) core.Node {
	p := a.roles
	ys := func() []float64 {
		h := history()
		if len(h) < 2 {
			return []float64{0, 0}
		}
		return h
	}
	return core.View{
		Style: core.Style{Padding: core.Edges{Left: uiPt(16), Top: uiPt(8), Right: uiPt(16), Bottom: uiPt(8)}, Gap: uiPt(6)},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignBaseline, JustifyContent: core.JustifySpaceBetween, Gap: uiPt(8)},
				Children: []core.Node{
					core.Text{
						ContentFunc: label,
						StyleFunc: func() core.Style {
							return core.Style{FontSize: uiPt(12.5), FontWeight: core.FontWeightMedium, Color: p().TextSecondary}
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignBaseline, Gap: uiPt(6), FlexShrink: core.NoShrink},
						Children: []core.Node{
							core.Show{
								When: func() bool { return sub != nil && sub() != "" },
								Then: func(*core.Scope) core.Node {
									return core.Text{
										ContentFunc: sub,
										MaxLines:    1,
										StyleFunc: func() core.Style {
											return core.Style{FontSize: uiPt(11.5), Color: p().TextMuted, FontVariant: core.FontTabularNums}
										},
									}
								},
							},
							core.Text{
								ContentFunc: value,
								MaxLines:    1,
								StyleFunc: func() core.Style {
									return core.Style{FontSize: uiPt(13), FontWeight: core.FontWeightSemibold, Color: p().Text, FontVariant: core.FontTabularNums}
								},
							},
						},
					},
				},
			},
			plot.Plot{
				Y:       ys,
				NoHover: true,
				YScale:  func() plot.Scale { return plot.LinearScale(0, math.Max(slices.Max(ys())*1.15, 1)) },
				LabelFunc: func() string {
					return label() + ": " + value()
				},
				Style: core.Style{Height: core.Pt(height)},
				Children: []core.Node{
					plot.Area{BackgroundStyleFunc: func() core.Style {
						c := tone()
						return core.Style{Gradients: []core.Gradient{{Angle: 180, Stops: []core.ColorStop{{Color: nsui.Alpha(c, 0.18)}, {Color: nsui.Alpha(c, 0)}}}}}
					}, HoverDotStyle: core.Style{Display: core.DisplayNone}},
					plot.Line{StyleFunc: func() core.Style { return core.Style{Stroke: core.PaintColor(tone()), StrokeWidth: uiPt(1.5)} }},
				},
			},
		},
	}
}
