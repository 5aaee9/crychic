// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/rtc"
	"crychic/internal/state"
)

func callSignalingText(cx *core.Scope, mode rtc.CallSignalingMode) string {
	switch mode {
	case rtc.CallSignalingSticky:
		return locales.CallStatsSignalingSticky(cx)
	case rtc.CallSignalingRoomState:
		return locales.CallStatsSignalingRoomState(cx)
	default:
		return "-"
	}
}

func callPeerTransportStateText(cx *core.Scope, st rtc.PeerTransportState) string {
	switch st {
	case rtc.PeerTransportConnected:
		return locales.CallStatsStateConnected(cx)
	case rtc.PeerTransportConnecting:
		return locales.CallStatsStateConnecting(cx)
	case rtc.PeerTransportReconnecting:
		return locales.CallStatsStateReconnecting(cx)
	case rtc.PeerTransportDisconnected:
		return locales.CallStatsStateDisconnected(cx)
	case rtc.PeerTransportFailed:
		return locales.CallStatsStateFailed(cx)
	default:
		return "-"
	}
}

func callAudioChannelsText(cx *core.Scope, ch int) string {
	switch ch {
	case 1:
		return locales.CallStatsAudioMono(cx)
	case 2:
		return locales.CallStatsAudioStereo(cx)
	default:
		if ch > 2 {
			return fmt.Sprintf("%dch", ch)
		}
		return ""
	}
}

func callAudioFormatDetail(cx *core.Scope, audio rtc.CallAudioStats) string {
	var parts []string
	if audio.SampleRate > 0 {
		if audio.SampleRate%1000 == 0 {
			parts = append(parts, fmt.Sprintf("%d kHz", audio.SampleRate/1000))
		} else {
			parts = append(parts, fmt.Sprintf("%.1f kHz", float64(audio.SampleRate)/1000))
		}
	}
	if ch := callAudioChannelsText(cx, audio.Channels); ch != "" {
		parts = append(parts, ch)
	}
	if audio.FrameMs > 0 {
		parts = append(parts, fmt.Sprintf("%d ms", audio.FrameMs))
	}
	if audio.Codec != "" {
		codec := audio.Codec
		if audio.TargetBitrateBps > 0 {
			codec += " (" + formatBitrate(float64(audio.TargetBitrateBps)) + ")"
		}
		parts = append(parts, codec)
	}
	if len(parts) == 0 {
		return "-"
	}
	return strings.Join(parts, " · ")
}

func callAudioProcessingDetail(cx *core.Scope, audio rtc.CallAudioStats) string {
	stateText := func(on bool) string {
		if on {
			return locales.CallStatsOn(cx)
		}
		return locales.CallStatsOff(cx)
	}
	return strings.Join([]string{
		locales.CallStatsAEC(cx) + ": " + stateText(audio.EchoCancellation),
		locales.CallStatsNS(cx) + ": " + stateText(audio.NoiseSuppression),
		locales.CallStatsAGC(cx) + ": " + stateText(audio.AutoGainControl),
	}, " · ")
}

func callAudioDevicesDetail(cx *core.Scope, audio rtc.CallAudioStats) string {
	in := audio.InputDevice
	if in == "" {
		in = locales.CallSystemDefault(cx)
	}
	out := audio.OutputDevice
	if out == "" {
		out = locales.CallSystemDefault(cx)
	}
	return in + " -> " + out
}

func (a *App) callStatsDialog(cx *core.Scope) core.Node {
	return a.adwPopup(cx, adwPopupSpec{
		Open: a.callStatsOpen.Get,
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				a.callStatsOpen.Set(false)
			}
		},
		TitleFunc: func() string { return locales.CallStatsDialogTitle(cx) },
		Width:     560,
		Height:    600,
		Body: []core.Node{
			core.Show{
				When: a.callStatsOpen.Get,
				Then: func(cx *core.Scope) core.Node {
					return a.callStatsDialogBody(cx)
				},
			},
		},
	})
}

func (a *App) callStatsDialogBody(cx *core.Scope) core.Node {
	stats := a.useLiveCallStats(cx)
	p := a.roles

	summaryHeader := core.View{
		TestID: "call-stats-dialog",
		StyleFunc: func() core.Style {
			return core.Style{
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				Gap:          10,
				Padding:      edgesXY(14, 12),
				CornerRadius: 12,
				Background:   p().Card,
				BorderWidth:  1,
				BorderColor:  p().Border,
			}
		},
		Children: []core.Node{
			a.callStatsStateIcon(cx, func() bool { return true }),
			core.View{
				Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 2},
				Children: []core.Node{
					core.Text{
						ContentFunc: func() string { return callPhaseTitle(cx, a.activeCall.Get()) },
						MaxLines:    1,
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 14, FontWeight: core.FontWeightSemibold, Color: p().Text}
						},
					},
					core.Text{
						ContentFunc: func() string {
							st := a.activeCall.Get()
							var parts []string
							if st.RoomName != "" {
								parts = append(parts, st.RoomName)
							}
							if status := a.callStatusText(locales.For(cx)); status != "" {
								parts = append(parts, status)
							}
							if sub := callHeaderSubtitle(cx, stats()); sub != "" {
								parts = append(parts, sub)
							}
							return strings.Join(parts, " · ")
						},
						MaxLines: 2,
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 12, Color: p().TextMuted, FontVariant: core.FontTabularNums}
						},
					},
				},
			},
		},
	}

	networkGroup := a.adwPreferencesGroupFunc(cx,
		func() string { return locales.CallStatsGroupNetwork(cx) },
		nil,
		a.callStatsMetric(cx,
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
				var parts []string
				if n.AvgRTTMs > 0 || n.MaxRTTMs > 0 {
					parts = append(parts, locales.CallStatsAvgPeak(cx, formatLatency(n.AvgRTTMs), formatLatency(n.MaxRTTMs)))
				}
				if n.HasJitter {
					parts = append(parts, locales.CallStatsJitterShort(cx, formatLatency(n.JitterMs)))
				}
				return strings.Join(parts, " · ")
			},
			func() []float64 { return stats().Network.RTTHistoryMs },
			func() core.Color { return p().Accent },
			56,
		),
		core.View{
			Children: []core.Node{
				a.callStatsMetric(cx,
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
					56,
				),
				core.Text{
					ContentFunc: func() string {
						n := stats().Network
						return locales.ConnTotals(cx, formatByteSize(int64(n.RxBytes)), formatByteSize(int64(n.TxBytes)))
					},
					StyleFunc: func() core.Style {
						return core.Style{FontSize: 11.5, Color: p().TextSubtle, FontVariant: core.FontTabularNums, Margin: core.Edges{Left: 16, Right: 16, Bottom: 10}}
					},
				},
			},
		},
		a.callStatsMetric(cx,
			func() string { return locales.CallStatsPacketLoss(cx) },
			func() string {
				n := stats().Network
				return "↓ " + formatLossPct(n.HasRxLoss, n.RxLossPct) + "  ↑ " + formatLossPct(n.HasTxLoss, n.TxLossPct)
			},
			nil,
			func() []float64 {
				n := stats().Network
				count := max(len(n.RxLossHistoryPct), len(n.TxLossHistoryPct))
				out := make([]float64, count)
				for i := range count {
					var v float64
					if i < len(n.RxLossHistoryPct) {
						v = math.Max(v, n.RxLossHistoryPct[i])
					}
					if i < len(n.TxLossHistoryPct) {
						v = math.Max(v, n.TxLossHistoryPct[i])
					}
					out[i] = v
				}
				return out
			},
			func() core.Color {
				n := stats().Network
				worst := math.Max(n.RxLossPct, n.TxLossPct)
				switch {
				case worst > 5:
					return p().Danger
				case worst > 2:
					return p().Warning
				default:
					return p().TextSecondary
				}
			},
			44,
		),
	)

	connGroup := a.adwPreferencesGroupFunc(cx,
		func() string { return locales.CallStatsGroupConnection(cx) },
		nil,
		a.callStatsInfoRow(cx, func() string { return locales.CallStatsTopology(cx) }, func() string {
			c := stats().Connection
			if t := callTopologyText(cx, c.Topology, c.RelayOnly); t != "" {
				return t
			}
			return "-"
		}),
		a.callStatsInfoRow(cx, func() string { return locales.CallStatsSignaling(cx) }, func() string {
			return callSignalingText(cx, stats().Connection.Signaling)
		}),
		a.callStatsInfoRow(cx, func() string { return locales.CallStatsEncryption(cx) }, func() string {
			c := stats().Connection
			enc := callEncryptionText(cx, c.Encryption)
			if enc == "" {
				return "-"
			}
			if c.Encryption == rtc.CallEncryptionE2EE && c.LocalKeyIndex >= 0 {
				return enc + " · " + locales.CallStatsKeyIndex(cx, strconv.Itoa(c.LocalKeyIndex))
			}
			return enc
		}),
		a.callStatsInfoRow(cx, func() string { return locales.CallStatsTransport(cx) }, func() string {
			if t := callTransportSummary(cx, stats().Connection); t != "" {
				return t
			}
			return "-"
		}),
		a.callStatsInfoRow(cx, func() string { return locales.CallStatsProxy(cx) }, func() string {
			if stats().Connection.ProxyActive {
				return locales.CallStatsProxyActive(cx)
			}
			return locales.CallStatsProxyDirect(cx)
		}),
		core.Show{
			When: func() bool {
				c := stats().Connection
				return c.DTLSCipher != "" || c.SRTPCipher != ""
			},
			Then: func(cx *core.Scope) core.Node {
				return a.adwMonoActionRowFunc(cx,
					func() string { return locales.CallStatsCipher(cx) },
					func() string {
						c := stats().Connection
						var parts []string
						if c.DTLSCipher != "" {
							parts = append(parts, c.DTLSCipher)
						}
						if c.SRTPCipher != "" {
							parts = append(parts, c.SRTPCipher)
						}
						return strings.Join(parts, " · ")
					},
					nil,
					nil,
				)
			},
		},
	)

	serversGroup := core.Show{
		When: func() bool { return len(stats().Connection.SFUs) > 0 },
		Then: func(cx *core.Scope) core.Node {
			return a.adwPreferencesGroupFunc(cx,
				func() string { return locales.CallStatsGroupServers(cx) },
				nil,
				core.View{
					Children: []core.Node{
						core.Each(
							func() []rtc.SFUConnStats { return stats().Connection.SFUs },
							func(s rtc.SFUConnStats) string { return fmt.Sprintf("%s:%v", s.Host, s.Publishing) },
							func(cx *core.Scope, item func() rtc.SFUConnStats, idx func() int) core.Node {
								return core.View{
									Children: []core.Node{
										core.Show{
											When: func() bool { return idx() > 0 },
											Then: func(*core.Scope) core.Node { return hairline(a) },
										},
										a.adwActionRowWithPrefixFunc(cx,
											core.Icon{
												SVG: lucide.Server(),
												StyleFunc: func() core.Style {
													return core.Style{FontSize: 15, Color: p().TextSecondary, FlexShrink: core.NoShrink}
												},
											},
											func() string {
												s := item()
												host := s.Host
												if host == "" {
													host = locales.CallStatsTopologySFU(cx)
												}
												if s.Region != "" {
													return host + " (" + s.Region + ")"
												}
												return host
											},
											func() string {
												s := item()
												var parts []string
												if s.Publishing {
													parts = append(parts, locales.CallStatsPublishing(cx))
												} else {
													parts = append(parts, locales.CallStatsSubscribing(cx))
												}
												parts = append(parts, callPeerTransportStateText(cx, s.State))
												if s.HasRTT {
													parts = append(parts, formatLatency(s.RTTMs))
												}
												if proto := callProtocolText(s.Protocol); proto != "" {
													parts = append(parts, proto)
												}
												if pair := callCandidatePairText(cx, s.LocalCandidate, s.RemoteCandidate); pair != "" {
													parts = append(parts, pair)
												}
												if s.RemoteStreams > 0 {
													parts = append(parts, locales.CallStatsStreamsCount(cx, s.RemoteStreams))
												}
												return strings.Join(parts, " · ")
											},
											nil,
											nil,
										),
									},
								}
							},
						),
					},
				},
			)
		},
	}

	audioGroup := a.adwPreferencesGroupFunc(cx,
		func() string { return locales.CallStatsGroupAudio(cx) },
		nil,
		a.callStatsInfoRow(cx, func() string { return locales.CallStatsAudioFormat(cx) }, func() string {
			return callAudioFormatDetail(cx, stats().Audio)
		}),
		a.callStatsInfoRow(cx, func() string { return locales.CallStatsAudioDevices(cx) }, func() string {
			return callAudioDevicesDetail(cx, stats().Audio)
		}),
		a.callStatsInfoRow(cx, func() string { return locales.CallStatsAudioProcessing(cx) }, func() string {
			return callAudioProcessingDetail(cx, stats().Audio)
		}),
		core.Show{
			When: func() bool { return stats().Audio.LatencyMs > 0 },
			Then: func(cx *core.Scope) core.Node {
				return a.callStatsInfoRow(cx, func() string { return locales.CallStatsAudioLatency(cx) }, func() string {
					return formatLatency(stats().Audio.LatencyMs)
				})
			},
		},
		a.adwActionRowFunc(cx,
			func() string { return locales.CallStatsAudioHealth(cx) },
			func() string {
				au := stats().Audio
				return locales.CallStatsAudioCounters(cx, strconv.FormatInt(au.CaptureDrops, 10), strconv.FormatInt(au.RenderUnderruns, 10)) + "\n" +
					locales.CallStatsRecoveryCounters(cx, strconv.FormatUint(au.FECRecoveredFrames, 10), strconv.FormatUint(au.PLCConcealedFrames, 10), strconv.FormatUint(au.JitterResets, 10))
			},
			nil,
			nil,
		),
	)

	peersGroup := a.adwPreferencesGroupFunc(cx,
		func() string { return locales.CallStatsGroupPeers(cx) },
		nil,
		core.Show{
			When: func() bool { return len(stats().Peers) == 0 },
			Then: func(cx *core.Scope) core.Node {
				return core.View{
					Style: core.Style{Padding: edgesXY(14, 14)},
					Children: []core.Node{
						core.Text{
							ContentFunc: func() string { return locales.CallStatsNoPeers(cx) },
							StyleFunc:   func() core.Style { return core.Style{FontSize: 13, Color: p().TextMuted} },
						},
					},
				}
			},
			Else: func(cx *core.Scope) core.Node {
				return core.View{
					Children: []core.Node{
						core.Each(
							func() []rtc.CallPeerStreamStats { return stats().Peers },
							func(ps rtc.CallPeerStreamStats) string { return ps.Identity },
							func(cx *core.Scope, item func() rtc.CallPeerStreamStats, idx func() int) core.Node {
								return a.callStatsPeerRow(cx, item, idx)
							},
						),
					},
				}
			},
		},
	)

	return core.Scroll{
		Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
		Children: []core.Node{
			core.View{
				Style: core.Style{Padding: core.All(16), Gap: 16},
				Children: []core.Node{
					summaryHeader,
					networkGroup,
					connGroup,
					serversGroup,
					audioGroup,
					peersGroup,
				},
			},
		},
	}
}

func (a *App) callStatsInfoRow(cx *core.Scope, title, value func() string) core.Node {
	p := a.roles
	return core.View{
		Style: core.Style{
			Direction:      core.Row,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifySpaceBetween,
			MinHeight:      core.Pt(44),
			Padding:        edgesXY(14, 9),
			Gap:            12,
		},
		Children: []core.Node{
			core.Text{
				ContentFunc: title,
				StyleFunc: func() core.Style {
					return core.Style{FontSize: 13.5, FontWeight: core.FontWeightMedium, Color: p().Text, FlexShrink: core.NoShrink}
				},
			},
			core.Text{
				ContentFunc: value,
				MaxLines:    2,
				StyleFunc: func() core.Style {
					return core.Style{
						FontSize:    12.5,
						Color:       p().TextSecondary,
						TextAlign:   core.TextAlignRight,
						FontVariant: core.FontTabularNums,
						FlexShrink:  core.Shrink(1),
						MinWidth:    core.Pt(0),
					}
				},
			},
		},
	}
}

func (a *App) resolveCallPeerInfo(ps rtc.CallPeerStreamStats) (name string, avatar id.ContentURIString, colorIdx int) {
	rid := a.activeCall.Get().RoomID
	rc := a.roomCall(rid)
	for _, m := range rc.Participants {
		if (ps.MemberID != "" && m.MemberID == ps.MemberID) || (ps.UserID != "" && m.UserID == ps.UserID) {
			return m.Name, m.AvatarMXC, m.ColorIdx
		}
	}
	if ps.UserID != "" {
		return a.memberName(rid, ps.UserID), "", state.ColorIndexFor(string(ps.UserID))
	}
	return ps.Identity, "", state.ColorIndexFor(ps.Identity)
}

func (a *App) callStatsPeerRow(cx *core.Scope, item func() rtc.CallPeerStreamStats, idx func() int) core.Node {
	p := a.roles
	peerName := func() string {
		name, _, _ := a.resolveCallPeerInfo(item())
		return name
	}
	peerAvatar := func() id.ContentURIString {
		_, av, _ := a.resolveCallPeerInfo(item())
		return av
	}
	peerColor := func() int {
		_, _, c := a.resolveCallPeerInfo(item())
		return c
	}

	sourceText := func() string {
		ps := item()
		if ps.ViaMesh {
			base := locales.CallStatsTopologyMesh(cx)
			if pair := callCandidatePairText(cx, ps.LocalCandidate, ps.RemoteCandidate); pair != "" {
				return base + " (" + pair + ")"
			}
			return base
		}
		if ps.SFUHost != "" {
			return ps.SFUHost
		}
		return locales.CallStatsTopologySFU(cx)
	}

	metricsText := func() string {
		ps := item()
		parts := []string{
			"↓ " + formatBitrate(ps.RxBitrateBps),
			locales.CallStatsPacketLoss(cx) + " " + formatLossPct(ps.HasLoss, ps.RxLossPct),
		}
		if ps.HasJitter {
			parts = append(parts, locales.CallStatsJitterShort(cx, formatLatency(ps.JitterMs)))
		}
		if ps.JitterBufferMs > 0 {
			parts = append(parts, locales.CallStatsBuffer(cx, formatLatency(ps.JitterBufferMs)))
		}
		if ps.FECRecovered > 0 || ps.PLCConcealed > 0 || ps.JitterResets > 0 {
			parts = append(parts, locales.CallStatsRecoveryCounters(cx, strconv.FormatUint(ps.FECRecovered, 10), strconv.FormatUint(ps.PLCConcealed, 10), strconv.FormatUint(ps.JitterResets, 10)))
		}
		return strings.Join(parts, " · ")
	}

	securityStatus := func() (text string, warn bool) {
		ps := item()
		switch {
		case ps.DecryptErrors > 0:
			return locales.CallStatsDecryptErrors(cx, int(ps.DecryptErrors)), true
		case ps.ViaMesh:
			return locales.CallStatsEncryptionDTLS(cx), false
		case ps.Encrypted && !ps.HasKey:
			return locales.CallStatsWaitingKey(cx), true
		case ps.Encrypted && ps.KeyIndex >= 0:
			return locales.CallStatsEncryptionE2EE(cx) + " · " + locales.CallStatsKeyIndex(cx, strconv.Itoa(ps.KeyIndex)), false
		case ps.Encrypted:
			return locales.CallStatsEncryptionE2EE(cx), false
		default:
			return locales.CallStatsEncryptionNone(cx), false
		}
	}

	return core.View{
		Children: []core.Node{
			core.Show{
				When: func() bool { return idx() > 0 },
				Then: func(*core.Scope) core.Node { return hairline(a) },
			},
			core.View{
				Style: core.Style{
					Direction:  core.Row,
					AlignItems: core.AlignCenter,
					Gap:        10,
					Padding:    edgesXY(14, 10),
				},
				Children: []core.Node{
					a.adwAvatar(cx,
						peerAvatar,
						func() string { return state.AbbrFor(peerName()) },
						peerColor,
						28, 999, 11),
					core.View{
						Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 2},
						Children: []core.Node{
							core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignBaseline, JustifyContent: core.JustifySpaceBetween, Gap: 8},
								Children: []core.Node{
									core.Text{
										ContentFunc: peerName,
										MaxLines:    1,
										StyleFunc: func() core.Style {
											return core.Style{FontSize: 13.5, FontWeight: core.FontWeightMedium, Color: p().Text, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}
										},
									},
									core.Text{
										ContentFunc: sourceText,
										MaxLines:    1,
										StyleFunc:   func() core.Style { return core.Style{FontSize: 11.5, Color: p().TextMuted, FlexShrink: core.NoShrink} },
									},
								},
							},
							core.Text{
								ContentFunc: metricsText,
								MaxLines:    2,
								StyleFunc: func() core.Style {
									return core.Style{FontSize: 12, Color: p().TextSecondary, FontVariant: core.FontTabularNums}
								},
							},
							core.Text{
								ContentFunc: func() string {
									t, _ := securityStatus()
									return t
								},
								MaxLines: 1,
								StyleFunc: func() core.Style {
									_, warn := securityStatus()
									c := p().TextSubtle
									if warn {
										c = p().Warning
									}
									return core.Style{FontSize: 11.5, Color: c}
								},
							},
						},
					},
				},
			},
		},
	}
}
