// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/base/plot"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"

	"crychic/internal/connstate"
	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/matrix/conn"
)

// connService is what the connection indicator needs from the active
// account, so the pane depends on these few calls and not the whole client.
type connService interface {
	ConnState() (connstate.State, connstate.Problem)
	NetStatus() conn.NetStatus
	WatchNet() (stop func())
	RetryNow()
	SetNetworkOnline(online bool)
	Resumed()
	SessionEnded() bool
}

type activeConnection struct {
	*matrix.Service
	*conn.Connection
}

func (a *App) conn() connService {
	if a.connOverride != nil {
		return a.connOverride
	}
	if a.matrix == nil {
		// A nil *matrix.Service in the interface would compare non-nil.
		return nil
	}
	return activeConnection{a.matrix, a.matrix.Conn()}
}

// connIcon is the symbol for a connection state.
func connIcon(s connstate.State) *core.SVG {
	switch s {
	case connstate.Online:
		return lucide.CircleCheck()
	case connstate.CatchingUp:
		return lucide.CloudDownload()
	case connstate.Offline:
		return lucide.CloudOff()
	case connstate.ServerError:
		return lucide.ServerCrash()
	case connstate.LocalError:
		return lucide.TriangleAlert()
	case connstate.AccountError:
		return lucide.UserX()
	default:
		return lucide.Cloud()
	}
}

func connTitle(cx *core.Scope, s connstate.State) string {
	switch s {
	case connstate.Initializing:
		return locales.ConnInitializing(cx)
	case connstate.Connecting:
		return locales.ConnConnecting(cx)
	case connstate.CatchingUp:
		return locales.ConnCatchingUp(cx)
	case connstate.Offline:
		return locales.ConnOffline(cx)
	case connstate.ServerError:
		return locales.ConnServerError(cx)
	case connstate.LocalError:
		return locales.ConnLocalError(cx)
	case connstate.AccountError:
		return locales.ConnAccountError(cx)
	default:
		return locales.ConnOnline(cx)
	}
}

// connProblemText is the cause under a state's title, only where the title
// does not already say it.
func connProblemText(cx *core.Scope, p connstate.Problem) string {
	switch p {
	case connstate.ProblemNoNetwork:
		return locales.ConnProblemNoNetwork(cx)
	case connstate.ProblemTimeout:
		return locales.ConnProblemTimeout(cx)
	case connstate.ProblemProxy:
		return locales.ConnProblemProxy(cx)
	case connstate.ProblemLocal:
		return locales.ConnProblemLocal(cx)
	case connstate.ProblemCertificate:
		return locales.ConnProblemCertificate(cx)
	case connstate.ProblemRateLimited:
		return locales.ConnProblemRateLimited(cx)
	case connstate.ProblemAccountLocked:
		return locales.ConnProblemAccountLocked(cx)
	case connstate.ProblemAccountSuspended:
		return locales.ConnProblemAccountSuspended(cx)
	case connstate.ProblemSessionEnded:
		return locales.ConnProblemSessionEnded(cx)
	}
	return ""
}

// formatRate writes a throughput in bytes per second.
func formatRate(bps float64) string {
	switch {
	case bps >= 1024*1024:
		return fmt.Sprintf("%.1f MB/s", bps/(1024*1024))
	case bps >= 1024:
		return fmt.Sprintf("%.0f KB/s", bps/1024)
	default:
		return fmt.Sprintf("%.0f B/s", bps)
	}
}

func formatLatency(ms float64) string {
	if ms >= 1000 {
		return fmt.Sprintf("%.1f s", ms/1000)
	}
	return fmt.Sprintf("%.0f ms", ms)
}

// connStatusButton is the footer's connection indicator: one symbolic icon
// beside Downloads that opens the connection popover. Work in progress
// spins or pulses the icon; trouble tints it.
func (a *App) connStatusButton(cx *core.Scope) core.Node {
	open := core.NewSignal(cx, false)
	raw := core.NewMemo(cx, func() connstate.State {
		_ = a.rev.Get()
		c := a.conn()
		if c == nil {
			return connstate.Initializing
		}
		s, _ := c.ConnState()
		return s
	})
	conn := a.connShown(cx, raw.Get)
	title := func() string { return connTitle(cx, conn()) }

	// The system's word on the network and the app coming back both reach
	// the connection before its own timers would.
	notifyNetwork := func(online bool) {
		if a.accounts != nil {
			go a.accounts.SetNetworkOnline(online)
			return
		}
		if c := a.conn(); c != nil {
			go c.SetNetworkOnline(online)
		}
	}
	notifyNetwork(core.Untracked(cx, cx.Env().Network).Online)
	cx.OnNetworkChange(func(n core.Network) { notifyNetwork(n.Online) })
	cx.Effect(func() {
		if cx.Env().Lifecycle() == core.LifecycleActive {
			if a.accounts != nil {
				go a.accounts.Resumed()
				return
			}
			if c := a.conn(); c != nil {
				go c.Resumed()
			}
		}
	})

	isActive := func() bool {
		return open.Get() || (a.usesUserDeck() && a.userDeckMode() == userDeckConn)
	}

	return base.Popover{
		Open: open.Get,
		OnOpenChange: func(v bool, _ base.Reason) {
			if a.usesUserDeck() {
				open.Set(false)
				if v {
					a.toggleUserDeck(userDeckConn)
				}
				return
			}
			open.Set(v)
		},
		Placement: core.PlaceTop,
		Align:     core.AlignStart,
		Offset:    uiPt(8),
		Margin:    uiPt(8),
		LabelFunc: title,
		TestID:    "conn-status",
		Tooltip: core.Show{
			When: func() bool { return !isActive() },
			Then: func(tcx *core.Scope) core.Node { return a.tooltipFunc(title) },
		},
		StartingStyle: core.Style{Opacity: core.Alpha(0), Transform: core.Transform{Scale: 0.96, TranslateY: uiPt(6)}},
		EndingStyle:   core.Style{Opacity: core.Alpha(0), Transform: core.Transform{Scale: 0.97}},
		PopupStyleFunc: func() core.Style {
			p := a.roles()
			return core.Style{
				Width:        core.Pt(uiPt(312)),
				MaxWidth:     core.Pct(92),
				CornerRadius: uiPt(12),
				Background:   p.Popover,
				BorderWidth:  1,
				BorderColor:  p.Border,
				Overflow:     core.Hidden,
				Shadows:      []core.BoxShadow{{Offset: core.Point{Y: uiPt(6)}, Blur: uiPt(18), Color: p.Shadow}},
				Transition: core.Transition{
					Duration:   140 * time.Millisecond,
					Easing:     snappyCurve,
					Properties: core.TransitionOpacity | core.TransitionTransform,
				},
			}
		},
		StyleFunc: func() core.Style {
			p := a.roles()
			bg := core.Transparent
			if isActive() {
				bg = p.Active
			}
			return core.Style{
				Width:          core.Pt(uiPt(32)),
				Height:         core.Pt(uiPt(32)),
				CornerRadius:   uiPt(7),
				Background:     bg,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				Cursor:         core.CursorPointer,
				Hover:          &core.Style{Background: p.Hover},
			}
		},
		Trigger: a.connStateIcon(cx, conn, isActive),
		Children: []core.Node{
			core.Show{When: open.Get, Then: func(cx *core.Scope) core.Node { return a.connPanel(cx, open, conn) }},
		},
	}
}

// connPanel is the popover's content, live while it is shown.
func (a *App) connPanel(cx *core.Scope, open *core.Signal[bool], shownState func() connstate.State) core.Node {
	if c := a.conn(); c != nil {
		cx.Cleanup(c.WatchNet())
	}
	// A clock for the retry countdown.
	now := core.NewSignal(cx, time.Now())
	var tick func()
	var stop func() bool
	tick = func() {
		now.Set(time.Now())
		stop = cx.AfterFunc(time.Second, tick)
	}
	stop = cx.AfterFunc(time.Second, tick)
	cx.Cleanup(func() {
		if stop != nil {
			stop()
		}
	})

	// One snapshot per update, shared by everything below.
	status := core.NewMemoFunc(cx, func() conn.NetStatus {
		_ = a.rev.Get()
		c := a.conn()
		if c == nil {
			return conn.NetStatus{}
		}
		return c.NetStatus()
	}, func(conn.NetStatus, conn.NetStatus) bool { return false })
	st := status.Get
	p := a.roles

	// Header: the state, and what the title does not already say.
	subtitle := func() string {
		s := st()
		switch {
		case s.State.Trouble():
			return connProblemText(cx, s.Problem)
		case s.State == connstate.CatchingUp && s.CatchUpRooms > 0:
			return locales.ConnCatchingUpRooms(cx, s.CatchUpRooms)
		}
		return ""
	}
	header := core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(12), Padding: core.Edges{Left: uiPt(16), Top: uiPt(14), Right: uiPt(12), Bottom: uiPt(12)}},
		Children: []core.Node{
			core.View{
				Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: uiPt(2)},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(8)},
						Children: []core.Node{
							a.connStateIcon(cx, shownState, func() bool { return true }),
							core.Text{
								ContentFunc: func() string { return connTitle(cx, shownState()) },
								MaxLines:    1,
								StyleFunc: func() core.Style {
									return core.Style{FontSize: uiPt(14.5), FontWeight: core.FontWeightBold, Color: p().Text}
								},
							},
						},
					},
					core.Show{
						When: func() bool { return subtitle() != "" },
						Then: func(cx *core.Scope) core.Node {
							return core.Text{ContentFunc: subtitle, StyleFunc: func() core.Style {
								return core.Style{FontSize: uiPt(12), Color: p().TextMuted, FontVariant: core.FontTabularNums}
							}}
						},
					},
				},
			},
			core.Show{
				When: func() bool {
					s := shownState()
					return s == connstate.Offline || s == connstate.ServerError || s == connstate.LocalError
				},
				Then: func(cx *core.Scope) core.Node { return a.connRetry(cx, st, now.Get) },
			},
			core.Show{
				When: func() bool { return shownState() == connstate.AccountError && !a.sessionEnded() },
				Then: func(cx *core.Scope) core.Node {
					return a.adwCompactButton(cx, func() string { return locales.ConnOpenAccount(cx) }, adwButtonRegular, func() {
						open.Set(false)
						a.openSettingsTab("profile")
					})
				},
			},
			core.Show{
				When: a.sessionEnded,
				Then: func(cx *core.Scope) core.Node {
					return withTestID(a.adwCompactButton(cx, func() string { return locales.ConnSignInAgain(cx) }, adwButtonSuggested, func() {
						open.Set(false)
						a.reloginOpen.Set(true)
					}), "conn-sign-in-again")
				},
			},
		},
	}

	// Latency: the figure and a minute of history.
	latency := a.connMetric(cx,
		func() string { return locales.ConnLatency(cx) },
		func() string {
			if l := st().Latency; l > 0 {
				return formatLatency(l)
			}
			return locales.ConnMeasuring(cx)
		},
		func() []float64 { return st().LatencyHistory },
		func() core.Color { return p().Accent },
	)

	// Traffic: down and up now, the totals since starting.
	traffic := a.connMetric(cx,
		func() string { return locales.ConnTraffic(cx) },
		func() string {
			s := st()
			return "↓ " + formatRate(s.RxRate) + "  ↑ " + formatRate(s.TxRate)
		},
		func() []float64 {
			s := st()
			out := make([]float64, len(s.RxHistory))
			for i := range s.RxHistory {
				out[i] = s.RxHistory[i] + s.TxHistory[i]
			}
			return out
		},
		func() core.Color { return p().Info },
	)
	totals := core.Text{
		ContentFunc: func() string {
			s := st()
			return locales.ConnTotals(cx, formatByteSize(max(s.RxTotal, 1)), formatByteSize(max(s.TxTotal, 1)))
		},
		StyleFunc: func() core.Style {
			return core.Style{FontSize: uiPt(11.5), Color: p().TextSubtle, FontVariant: core.FontTabularNums, Margin: core.Edges{Left: uiPt(16), Right: uiPt(16), Bottom: uiPt(12)}}
		},
	}

	// The server, its connection security as a badge; opens its details.
	server := a.adwActionRowWithPrefixFunc(cx,
		core.Icon{
			SVGFunc: func() *core.SVG {
				switch st().TLS {
				case conn.HomeserverTLSVerified:
					return lucide.ShieldCheck()
				case conn.HomeserverPlainHTTP:
					return lucide.LockOpen()
				case conn.HomeserverTLSCertificateError:
					return lucide.ShieldAlert()
				}
				return lucide.Shield()
			},
			StyleFunc: func() core.Style {
				c := p().TextSecondary
				switch st().TLS {
				case conn.HomeserverPlainHTTP, conn.HomeserverTLSCertificateError:
					c = p().Danger
				}
				return core.Style{FontSize: uiPt(16), Color: c}
			},
		},
		func() string { return a.ownServerName() },
		// The shield already says the connection is secure; only a problem
		// earns a second line.
		func() string {
			switch st().TLS {
			case conn.HomeserverPlainHTTP:
				return locales.SettingsServerConnectionPlain(cx)
			case conn.HomeserverTLSCertificateError:
				return locales.SettingsServerCertificateError(cx)
			}
			return ""
		},
		adwRowTrailingIcon(core.Icon{
			SVG:       lucide.ChevronRight(),
			StyleFunc: func() core.Style { return core.Style{FontSize: uiPt(15), Color: p().TextSecondary} },
		}),
		func() {
			open.Set(false)
			a.openServerDetails(a.ownServerName())
		},
	)

	proxyRow := withTestID(
		a.adwActionRowWithPrefixFunc(cx,
			core.Icon{
				SVG: lucide.Globe(),
				StyleFunc: func() core.Style {
					c := p().TextSecondary
					if st().Problem == connstate.ProblemProxy {
						c = p().Danger
					}
					return core.Style{FontSize: uiPt(16), Color: c}
				},
			},
			func() string {
				route := a.effectiveProxyRoute()
				if route.Direct && !route.PAC && !route.Bypassed {
					return locales.NetworkProxyDirect(cx)
				}
				return locales.NetworkProxyGroup(cx)
			},
			func() string {
				route := a.effectiveProxyRoute()
				if route.Direct && !route.PAC && !route.Bypassed {
					return ""
				}
				return formatProxyRouteSummary(cx, route)
			},
			adwRowTrailingIcon(core.Icon{
				SVG:       lucide.ChevronRight(),
				StyleFunc: func() core.Style { return core.Style{FontSize: uiPt(15), Color: p().TextSecondary} },
			}),
			func() {
				open.Set(false)
				a.openSettingsTab("network")
			},
		),
		"conn-proxy-row",
	)

	return core.View{
		Children: []core.Node{
			header,
			hairline(a),
			// Without a working connection the figures would only be stale,
			// so trouble shows the cause and the server alone.
			core.Show{
				When: func() bool { return !shownState().Trouble() },
				Then: func(cx *core.Scope) core.Node {
					return core.View{Children: []core.Node{
						core.View{Style: core.Style{Padding: core.Edges{Top: uiPt(4)}}, Children: []core.Node{latency, traffic}},
						totals,
						hairline(a),
					}}
				},
			},
			server,
			hairline(a),
			proxyRow,
		},
	}
}

func hairline(a *App) core.Node {
	return core.View{StyleFunc: func() core.Style { return core.Style{Height: core.Pt(1), Background: a.roles().Hairline} }}
}

// connMetric is a label and live figure over a minute-long sparkline.
func (a *App) connMetric(cx *core.Scope, label, value func() string, history func() []float64, tone func() core.Color) core.Node {
	p := a.roles
	// The plot needs at least two points; before that it reserves its space.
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
					core.Text{ContentFunc: label, StyleFunc: func() core.Style {
						return core.Style{FontSize: uiPt(12.5), FontWeight: core.FontWeightMedium, Color: p().TextSecondary}
					}},
					core.Text{ContentFunc: value, MaxLines: 1, StyleFunc: func() core.Style {
						return core.Style{FontSize: uiPt(13), FontWeight: core.FontWeightSemibold, Color: p().Text, FontVariant: core.FontTabularNums}
					}},
				},
			},
			plot.Plot{
				Y:       ys,
				NoHover: true,
				YScale:  func() plot.Scale { return plot.LinearScale(0, math.Max(slices.Max(ys())*1.15, 1)) },
				LabelFunc: func() string {
					return label() + ": " + value()
				},
				Style: core.Style{Height: core.Pt(uiPt(32))},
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

// connStateIcon is the symbol of the connection state: a spinner while it
// connects, a pulsing download while it catches up, a check when all is
// well and a tinted symbol for trouble. bright lifts the idle color, for an
// open popover or its header.
func (a *App) connStateIcon(cx *core.Scope, conn func() connstate.State, bright func() bool) core.Node {
	return core.Show{
		When: func() bool {
			s := conn()
			// The room list loading spins here as it does in the chat pane.
			return s == connstate.Initializing || s == connstate.Connecting ||
				(s == connstate.CatchingUp && a.roomListLoading())
		},
		Then: func(cx *core.Scope) core.Node {
			return nsui.Spinner{Size: uiPt(15), LineWidth: uiPt(1.8), Tint: func() core.Color { return a.roles().TextSecondary }}
		},
		Else: func(cx *core.Scope) core.Node {
			return core.Icon{
				SVGFunc: func() *core.SVG { return connIcon(conn()) },
				StyleFunc: func() core.Style {
					p := a.roles()
					s := conn()
					c := p.TextSecondary
					switch {
					case s == connstate.AccountError || s == connstate.ServerError || s == connstate.LocalError:
						c = p.Danger
					case s == connstate.Offline:
						c = p.Warning
					case bright():
						c = p.Text
					}
					st := core.Style{FontSize: uiPt(16), Color: c}
					if s == connstate.CatchingUp {
						st.Animation = core.KeyframeAnimation{Keyframes: core.KeyframesPulse, Duration: 1400 * time.Millisecond}
					}
					return st
				},
			}
		},
	}
}

// connRetry is the time left before the next attempt and a button to try
// now; its icon turns while an attempt is under way.
func (a *App) connRetry(cx *core.Scope, st func() conn.NetStatus, now func() time.Time) core.Node {
	// Waits shorter than this pass under the spinning icon, as a countdown
	// of one or two seconds would only flicker.
	const countdownMin = 4 * time.Second
	left := func() int {
		if st().RetryWait < countdownMin {
			return 0
		}
		next := st().NextRetry
		if next.IsZero() {
			return 0
		}
		return int(math.Ceil(next.Sub(now()).Seconds()))
	}
	label := func() string { return locales.ConnRetryNow(cx) }
	return core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(4), FlexShrink: core.NoShrink},
		Children: []core.Node{
			core.Show{
				When: func() bool { return left() > 0 },
				Then: func(cx *core.Scope) core.Node {
					return core.Text{
						ContentFunc: func() string { return locales.ConnRetryIn(cx, left()) },
						StyleFunc: func() core.Style {
							return core.Style{FontSize: uiPt(12.5), Color: a.roles().TextMuted, FontVariant: core.FontTabularNums}
						},
					}
				},
			},
			core.View{
				LabelFunc: label,
				Tooltip:   a.tooltipFunc(label),
				Role:      core.RoleButton,
				OnPress: func(core.PressEvent) {
					if c := a.conn(); c != nil {
						go c.RetryNow()
					}
				},
				StyleFunc: func() core.Style {
					return core.Style{
						Width:          core.Pt(uiPt(32)),
						Height:         core.Pt(uiPt(32)),
						CornerRadius:   uiPt(7),
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
						Cursor:         core.CursorPointer,
						Hover:          &core.Style{Background: a.roles().Hover},
					}
				},
				Children: []core.Node{core.Icon{
					SVG: lucide.RotateCw(),
					StyleFunc: func() core.Style {
						s := core.Style{FontSize: uiPt(16), Color: a.roles().Text}
						if left() <= 0 {
							s.Animation = core.KeyframeAnimation{Keyframes: core.KeyframesSpin}
						}
						return s
					},
				}},
			},
		},
	}
}

// appStarted is when the app started, for connShown's grace period.
var appStarted = time.Now()

const (
	// connStartupGrace hides trouble right after launch, while the first
	// attempts may still succeed.
	connStartupGrace = 3 * time.Second
	// connLeaveOnlineAfter holds Synced through a blip shorter than this.
	connLeaveOnlineAfter = time.Second
)

// connShown is the state to show for raw: trouble just after launch shows as
// connecting, and Synced stays through a blip, so the indicator does not
// flicker.
func (a *App) connShown(cx *core.Scope, raw func() connstate.State) func() connstate.State {
	shown := core.NewSignal(cx, connstate.Connecting)
	var stop func() bool
	cancel := func() {
		if stop != nil {
			stop()
			stop = nil
		}
	}
	cx.Cleanup(cancel)
	var settle func()
	settle = func() {
		cancel()
		next, cur := core.Untracked(cx, raw), core.Untracked(cx, shown.Get)
		hold := time.Duration(0)
		switch {
		case next.Trouble() && time.Since(appStarted) < connStartupGrace:
			next, hold = connstate.Connecting, connStartupGrace-time.Since(appStarted)
		case cur == connstate.Online && next != connstate.Online:
			next, hold = cur, connLeaveOnlineAfter
		}
		shown.Set(next)
		if hold > 0 {
			stop = cx.AfterFunc(hold, func() {
				stop = nil
				shown.Set(core.Untracked(cx, raw))
			})
		}
	}
	cx.Effect(func() {
		raw()
		cx.Untrack(settle)
	})
	return shown.Get
}
