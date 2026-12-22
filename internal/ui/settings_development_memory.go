// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"math"
	"slices"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/nsgo-dev/nsgo/base/plot"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"

	"crychic/internal/locales"
	"crychic/internal/memstat"
	"crychic/internal/theme"
)

const (
	memorySampleInterval       = time.Second
	memoryPostFlushSampleDelay = 150 * time.Millisecond
	memoryHistoryCap           = 60
	mibBytes                   = 1024 * 1024
)

type memoryHistory struct {
	totalMB []float64
	heapMB  []float64
}

// newMemoryHistory initializes a fixed-length window filled with the initial
// sample so the plot's x-axis point count stays constant across updates.
// Growing the slice per tick would recompute plot.xs synchronously one turn
// before plot's deferred moves settle, flashing a blank gap on the right edge.
func newMemoryHistory(snap memstat.Snapshot) memoryHistory {
	total := float64(snap.Breakdown.Total) / mibBytes
	heap := float64(snap.Runtime.HeapObjects) / mibBytes
	totalMB := make([]float64, memoryHistoryCap)
	heapMB := make([]float64, memoryHistoryCap)
	for i := range memoryHistoryCap {
		totalMB[i] = total
		heapMB[i] = heap
	}
	return memoryHistory{totalMB: totalMB, heapMB: heapMB}
}

func (h memoryHistory) withSample(snap memstat.Snapshot) memoryHistory {
	if len(h.totalMB) != memoryHistoryCap || len(h.heapMB) != memoryHistoryCap {
		return newMemoryHistory(snap)
	}
	total := float64(snap.Breakdown.Total) / mibBytes
	heap := float64(snap.Runtime.HeapObjects) / mibBytes
	return memoryHistory{
		totalMB: shiftRing(h.totalMB, total),
		heapMB:  shiftRing(h.heapMB, heap),
	}
}

func shiftRing(src []float64, v float64) []float64 {
	out := make([]float64, len(src))
	copy(out, src[1:])
	out[len(out)-1] = v
	return out
}

type memorySegment struct {
	label func(*core.Scope) string
	bytes func(memstat.Breakdown) uint64
	color func(theme.Roles) core.Color
}

var memorySegments = []memorySegment{
	{locales.SettingsDevMemorySegMedia, func(b memstat.Breakdown) uint64 { return b.MediaCache }, func(p theme.Roles) core.Color { return p.Identity[0] }},
	{locales.SettingsDevMemorySegHeap, func(b memstat.Breakdown) uint64 { return b.GoHeapOther }, func(p theme.Roles) core.Color { return p.Identity[7] }},
	{locales.SettingsDevMemorySegRuntime, func(b memstat.Breakdown) uint64 { return b.GoRuntime }, func(p theme.Roles) core.Color { return p.Identity[4] }},
	{locales.SettingsDevMemorySegFree, func(b memstat.Breakdown) uint64 { return b.GoFree }, func(p theme.Roles) core.Color { return p.FillStronger }},
	{locales.SettingsDevMemorySegNative, func(b memstat.Breakdown) uint64 { return b.Native }, func(p theme.Roles) core.Color { return p.TextSubtle }},
}

type memoryMonitor struct {
	app           *App
	cx            *core.Scope
	sampler       *memstat.Sampler
	snap          *core.Signal[memstat.Snapshot]
	history       *core.Signal[memoryHistory]
	freeing       *core.Signal[bool]
	detailsOpen   *core.Signal[bool]
	disposed      atomic.Bool
	sampling      atomic.Bool
	stopTimer     func() bool
	stopPostFlush func() bool
}

func newMemoryMonitor(cx *core.Scope, a *App) *memoryMonitor {
	sampler := memstat.NewSampler()
	initial := sampler.Sample(a.collectAppMemory())
	m := &memoryMonitor{
		app:           a,
		cx:            cx,
		sampler:       sampler,
		snap:          core.NewSignal(cx, initial),
		history:       core.NewSignalFunc(cx, newMemoryHistory(initial), nil),
		freeing:       core.NewSignal(cx, false),
		detailsOpen:   core.NewSignal(cx, false),
		stopTimer:     func() bool { return false },
		stopPostFlush: func() bool { return false },
	}
	cx.Cleanup(func() {
		m.disposed.Store(true)
		m.stopTimer()
		m.stopPostFlush()
	})
	m.scheduleNext()
	return m
}

func (m *memoryMonitor) scheduleNext() {
	if m.disposed.Load() {
		return
	}
	m.stopTimer()
	m.stopTimer = m.cx.AfterFunc(memorySampleInterval, func() {
		m.sampleAsync(true)
	})
}

func (m *memoryMonitor) sampleAsync(reschedule bool) {
	if m.disposed.Load() || !m.sampling.CompareAndSwap(false, true) {
		if reschedule && !m.disposed.Load() {
			m.scheduleNext()
		}
		return
	}
	appMem := m.app.collectAppMemory()
	go func() {
		defer m.sampling.Store(false)
		next := m.sampler.Sample(appMem)
		if m.disposed.Load() {
			return
		}
		m.cx.Post(func() {
			if m.disposed.Load() {
				return
			}
			m.snap.Set(next)
			m.history.Update(func(h memoryHistory) memoryHistory { return h.withSample(next) })
			if reschedule {
				m.scheduleNext()
			}
		})
	}()
}

func (m *memoryMonitor) freeMemory() {
	if m.freeing.GetUntracked() {
		return
	}
	m.freeing.Set(true)
	appMem := m.app.collectAppMemory()
	go func() {
		memstat.Reclaim()
		next := m.sampler.Sample(appMem)
		if m.disposed.Load() {
			return
		}
		m.cx.Post(func() {
			if m.disposed.Load() {
				return
			}
			m.freeing.Set(false)
			m.snap.Set(next)
			m.history.Update(func(h memoryHistory) memoryHistory { return h.withSample(next) })
			m.app.showToast(locales.SettingsDevMemoryFreed(m.cx))
		})
	}()
}

func (m *memoryMonitor) clearMediaCache() {
	if m.freeing.GetUntracked() {
		return
	}
	m.app.clearRebuildableCaches()
	m.app.flushPlatformImageCache(m.cx)
	m.app.showToast(locales.SettingsDevMemoryCacheCleared(m.cx))
	m.sampleAsync(false)
	// Platform image cache eviction runs on the main thread when this frame
	// commits; re-sample shortly after so the native drop shows up promptly.
	m.stopPostFlush()
	m.stopPostFlush = m.cx.AfterFunc(memoryPostFlushSampleDelay, func() {
		m.sampleAsync(false)
	})
}

func (a *App) collectAppMemory() memstat.AppMemory {
	var app memstat.AppMemory
	switch {
	case a.accounts != nil:
		st := a.accounts.MediaMemoryStats()
		app.MediaBytes = uint64(max(st.Bytes, 0))
		app.MediaMaxBytes = uint64(max(st.MaxBytes, 0))
		app.MediaItems = st.Items
		app.MediaMaxItems = st.MaxItems
		app.Accounts = a.accounts.AccountCount()
	case a.matrix != nil:
		st := a.matrix.MediaMemoryStats()
		app.MediaBytes = uint64(max(st.Bytes, 0))
		app.MediaMaxBytes = uint64(max(st.MaxBytes, 0))
		app.MediaItems = st.Items
		app.MediaMaxItems = st.MaxItems
		app.Accounts = 1
	}
	if a.store != nil {
		sum := a.store.MemorySummary()
		app.LoadedRooms = sum.Rooms
		app.TimelineMsgs = sum.Messages
	}
	if a.offlineRuntime != nil {
		app.HasOffline = true
		app.OfflineLoaded = a.offlineRuntime.Loaded()
	}
	return app
}

func (a *App) clearMediaMemoryCaches() {
	if a.accounts != nil {
		a.accounts.ClearMediaMemoryCaches()
		return
	}
	if a.matrix != nil {
		a.matrix.ClearMediaMemoryCache()
	}
}

func (a *App) clearRebuildableCaches() {
	a.clearMediaMemoryCaches()
	a.mediaState.clear()
}

// flushPlatformImageCache evicts unkept entries from nsgo's platform image
// caches (macOS imageload/decodedCache/canvasImages, Linux/Windows picture and
// canvas caches), then restores the budget the user set.
func (a *App) flushPlatformImageCache(cx *core.Scope) {
	if cx == nil {
		return
	}
	cx.SetImageCacheLimit(0)
	cx.SetImageCacheLimit(imageCacheBytes(a.memoryCacheMB.GetUntracked()))
}

func imageCacheBytes(mb int) int64 { return int64(mb) << 20 }

func (a *App) handleMemoryPressure(level core.MemoryPressure) {
	a.clearRebuildableCaches()
	if level == core.MemoryPressureCritical && a.offlineRuntime != nil {
		go a.offlineRuntime.Reset()
	}
}

func formatMemoryBytes(n uint64) string {
	if n > math.MaxInt64 {
		return storageSize(math.MaxInt64)
	}
	return storageSize(int64(n))
}

// memoryOverviewRow renders the live memory total, segmented allocation bar,
// compact legend, and 60-second trend plot inside the Development Memory card.
func (s *settingsState) memoryOverviewRow(cx *core.Scope, mon *memoryMonitor) core.Node {
	a := s.app
	p := a.roles
	title := func() string { return locales.SettingsDevMemoryUsage(cx) }

	clearBtn := withTestID(a.adwCompactButtonBusy(
		cx,
		func() string { return locales.SettingsDevMemoryClearCache(cx) },
		adwButtonRegular,
		mon.freeing.Get,
		func() bool { return false },
		mon.clearMediaCache,
	), "dev-memory-clear-cache")

	freeBtn := withTestID(a.adwCompactButtonBusy(
		cx,
		func() string { return locales.SettingsDevMemoryFree(cx) },
		adwButtonRegular,
		mon.freeing.Get,
		mon.freeing.Get,
		mon.freeMemory,
	), "dev-memory-free")

	header := core.View{
		Style: core.Style{
			Direction:      core.Row,
			Wrap:           core.Wrap,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifySpaceBetween,
			ColumnGap:      uiPt(12),
			RowGap:         uiPt(8),
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{MinWidth: core.Pt(0), Gap: uiPt(2)},
				Children: []core.Node{
					core.Text{
						TestID: "dev-memory-total",
						ContentFunc: func() string {
							return formatMemoryBytes(mon.snap.Get().Breakdown.Total)
						},
						StyleFunc: func() core.Style {
							return core.Style{
								FontSize:    uiPt(18),
								FontWeight:  core.FontWeightSemibold,
								FontVariant: core.FontTabularNums,
								Color:       p().Text,
							}
						},
					},
					core.Text{
						TestID: "dev-memory-summary",
						ContentFunc: func() string {
							sn := mon.snap.Get()
							return locales.SettingsDevMemorySummary(cx, formatMemoryBytes(sn.Runtime.HeapObjects), formatMemoryBytes(sn.App.MediaBytes))
						},
						StyleFunc: func() core.Style {
							return core.Style{
								FontSize:    uiPt(12),
								FontVariant: core.FontTabularNums,
								Color:       p().TextMuted,
							}
						},
					},
				},
			},
			core.View{
				Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(6), FlexShrink: core.NoShrink},
				Children: []core.Node{clearBtn, freeBtn},
			},
		},
	}

	return a.settingsAnchor(cx, title, core.View{
		LabelFunc: title,
		Style:     core.Style{Padding: core.Edges{Left: uiPt(14), Top: uiPt(12), Right: uiPt(14), Bottom: uiPt(14)}, Gap: uiPt(12)},
		Children: []core.Node{
			header,
			s.memoryBreakdownBar(mon),
			s.memoryBreakdownLegend(cx, mon),
			s.memoryTrendPlot(cx, mon),
		},
	}, true)
}

func (s *settingsState) memoryBreakdownBar(mon *memoryMonitor) core.Node {
	grow := func(bytes, total uint64) float32 {
		if total == 0 || bytes == 0 {
			return 0
		}
		return float32(float64(bytes) / float64(total) * 1000)
	}
	transition := core.Transition{Duration: 240 * time.Millisecond, Easing: snappyCurve, Properties: core.TransitionLayout}
	segments := make([]core.Node, 0, len(memorySegments))
	for _, seg := range memorySegments {
		seg := seg
		segments = append(segments, core.View{
			StyleFunc: func() core.Style {
				b := mon.snap.Get().Breakdown
				bytes := seg.bytes(b)
				st := core.Style{
					FlexGrow:   grow(bytes, b.Total),
					FlexBasis:  core.Pt(0),
					MinWidth:   core.Pt(uiPt(3)),
					Background: seg.color(s.app.roles()),
					Transition: transition,
				}
				if bytes == 0 {
					st.Display = core.DisplayNone
				}
				return st
			},
		})
	}
	return core.View{
		TestID: "dev-memory-bar",
		StyleFunc: func() core.Style {
			return core.Style{
				Direction:    core.Row,
				Height:       core.Pt(uiPt(6)),
				Gap:          uiPt(2),
				CornerRadius: uiPt(3),
				Overflow:     core.Hidden,
				Background:   s.app.roles().Fill,
			}
		},
		Children: segments,
	}
}

func (s *settingsState) memoryBreakdownLegend(cx *core.Scope, mon *memoryMonitor) core.Node {
	p := s.app.roles
	items := make([]core.Node, 0, len(memorySegments))
	for _, seg := range memorySegments {
		seg := seg
		items = append(items, core.View{
			StyleFunc: func() core.Style {
				st := core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(5)}
				if seg.bytes(mon.snap.Get().Breakdown) == 0 {
					st.Display = core.DisplayNone
				}
				return st
			},
			Children: []core.Node{
				core.View{
					StyleFunc: func() core.Style {
						return core.Style{
							Width:        core.Pt(uiPt(8)),
							Height:       core.Pt(uiPt(8)),
							CornerRadius: uiPt(4),
							FlexShrink:   core.NoShrink,
							Background:   seg.color(p()),
						}
					},
				},
				core.Text{
					ContentFunc: func() string { return seg.label(cx) },
					StyleFunc: func() core.Style {
						return core.Style{FontSize: uiPt(11.5), Color: p().TextSecondary}
					},
				},
				core.Text{
					ContentFunc: func() string { return formatMemoryBytes(seg.bytes(mon.snap.Get().Breakdown)) },
					StyleFunc: func() core.Style {
						return core.Style{
							FontSize:    uiPt(11.5),
							FontWeight:  core.FontWeightMedium,
							FontVariant: core.FontTabularNums,
							Color:       p().Text,
						}
					},
				},
			},
		})
	}
	return core.View{
		Style:    core.Style{Direction: core.Row, Wrap: core.Wrap, ColumnGap: uiPt(14), RowGap: uiPt(6)},
		Children: items,
	}
}

var memoryCeilingStepsMB = []float64{16, 32, 48, 64, 96, 128, 192, 256, 384, 512, 768, 1024, 1536, 2048}

// memoryCeilingMB snaps the plot's y-axis ceiling to coarse steps so minor
// sample jitter does not rescale the chart or twitch the axis label each tick.
func memoryCeilingMB(peak, limit float64) float64 {
	need := math.Max(peak*1.15, 16)
	if limit > 0 && peak >= limit*0.5 {
		need = math.Max(need, limit*1.08)
	}
	for _, step := range memoryCeilingStepsMB {
		if step >= need {
			return step
		}
	}
	return math.Ceil(need/512) * 512
}

func (s *settingsState) memoryTrendPlot(cx *core.Scope, mon *memoryMonitor) core.Node {
	a := s.app
	p := a.roles

	totalYs := func() []float64 { return mon.history.Get().totalMB }
	heapYs := func() []float64 { return mon.history.Get().heapMB }
	limitMB := func() float64 {
		if a.memoryLimitEnabled != nil && a.memoryLimitEnabled.Get() && a.memoryLimitMB != nil {
			return float64(a.memoryLimitMB.Get())
		}
		if lim := mon.snap.Get().Runtime.Limit; lim > 0 {
			return float64(lim) / mibBytes
		}
		return 0
	}
	yCeiling := func() float64 {
		peak := max(slices.Max(totalYs()), slices.Max(heapYs()))
		return memoryCeilingMB(peak, limitMB())
	}
	limitVisible := func() bool {
		lim := limitMB()
		return lim > 0 && lim <= yCeiling()
	}
	limitYs := func() []float64 {
		n := len(totalYs())
		out := make([]float64, n)
		if limitVisible() {
			lim := limitMB()
			for i := range out {
				out[i] = lim
			}
		}
		return out
	}

	swatch := func(color func() core.Color, label func() string) core.Node {
		return core.View{
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(5)},
			Children: []core.Node{
				core.View{StyleFunc: func() core.Style {
					return core.Style{Width: core.Pt(uiPt(10)), Height: core.Pt(uiPt(2)), CornerRadius: 1, Background: color()}
				}},
				core.Text{
					ContentFunc: label,
					StyleFunc: func() core.Style {
						return core.Style{FontSize: uiPt(11), FontVariant: core.FontTabularNums, Color: p().TextMuted}
					},
				},
			},
		}
	}

	limitKey := core.View{
		StyleFunc: func() core.Style {
			st := core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(5)}
			if !limitVisible() {
				st.Display = core.DisplayNone
			}
			return st
		},
		Children: []core.Node{
			core.View{StyleFunc: func() core.Style {
				return core.Style{Width: core.Pt(uiPt(10)), Height: core.Pt(uiPt(2)), CornerRadius: 1, Background: p().Warning}
			}},
			core.Text{
				ContentFunc: func() string {
					lim := limitMB()
					if lim <= 0 {
						return ""
					}
					return locales.SettingsDevMemoryTrendLimit(cx, formatMemoryBytes(uint64(lim*mibBytes)))
				},
				StyleFunc: func() core.Style {
					return core.Style{FontSize: uiPt(11), FontVariant: core.FontTabularNums, Color: p().TextMuted}
				},
			},
		},
	}

	return core.View{
		Style: core.Style{Gap: uiPt(4)},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: uiPt(8)},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Wrap: core.Wrap, ColumnGap: uiPt(12), RowGap: uiPt(4)},
						Children: []core.Node{
							swatch(func() core.Color { return p().Accent }, func() string { return locales.SettingsDevMemoryTrendProcess(cx) }),
							swatch(func() core.Color { return p().Identity[7] }, func() string { return locales.SettingsDevMemoryTrendHeap(cx) }),
							limitKey,
						},
					},
					core.Text{
						ContentFunc: func() string {
							return formatMemoryBytes(uint64(math.Ceil(yCeiling()) * mibBytes))
						},
						StyleFunc: func() core.Style {
							return core.Style{FontSize: uiPt(11), FontVariant: core.FontTabularNums, Color: p().TextMuted, FlexShrink: core.NoShrink}
						},
					},
				},
			},
			plot.Plot{
				TestID:  "dev-memory-plot",
				Y:       totalYs,
				NoHover: true,
				YScale:  func() plot.Scale { return plot.LinearScale(0, yCeiling()) },
				LabelFunc: func() string {
					return locales.SettingsDevMemoryUsage(cx) + ": " + formatMemoryBytes(mon.snap.Get().Breakdown.Total)
				},
				Style: core.Style{Height: core.Pt(uiPt(48))},
				Children: []core.Node{
					plot.Area{
						Y1:    totalYs,
						Curve: plot.CurveLinear,
						BackgroundStyleFunc: func() core.Style {
							c := p().Accent
							return core.Style{Gradients: []core.Gradient{{Angle: 180, Stops: []core.ColorStop{{Color: nsui.Alpha(c, 0.14)}, {Color: nsui.Alpha(c, 0)}}}}}
						},
						HoverDotStyle: core.Style{Display: core.DisplayNone},
					},
					plot.Line{
						Y:     totalYs,
						Curve: plot.CurveLinear,
						StyleFunc: func() core.Style {
							return core.Style{Stroke: core.PaintColor(p().Accent), StrokeWidth: uiPt(1.5)}
						},
					},
					plot.Line{
						Y:     heapYs,
						Curve: plot.CurveLinear,
						StyleFunc: func() core.Style {
							return core.Style{Stroke: core.PaintColor(p().Identity[7]), StrokeWidth: uiPt(1.25)}
						},
					},
					plot.Line{
						Y:     limitYs,
						Curve: plot.CurveLinear,
						StyleFunc: func() core.Style {
							if !limitVisible() {
								return core.Style{Stroke: core.PaintColor(core.Transparent), StrokeWidth: 0}
							}
							return core.Style{
								Stroke:      core.PaintColor(p().Warning),
								StrokeWidth: 1,
								StrokeDash:  []core.Points{uiPt(4), uiPt(3)},
							}
						},
					},
				},
			},
		},
	}
}

// memoryDetailsRow renders a single collapsible row that expands into the
// process, Go runtime, and application cache breakdown.
func (s *settingsState) memoryDetailsRow(cx *core.Scope, mon *memoryMonitor) core.Node {
	a := s.app
	p := a.roles

	kvRow := func(label, value func() string, show func() bool) core.Node {
		return core.View{
			StyleFunc: func() core.Style {
				st := core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: uiPt(12)}
				if show != nil && !show() {
					st.Display = core.DisplayNone
				}
				return st
			},
			Children: []core.Node{
				core.Text{
					ContentFunc: label,
					StyleFunc: func() core.Style {
						return core.Style{FlexGrow: 1, MinWidth: core.Pt(0), FontSize: uiPt(12.5), Color: p().TextSecondary}
					},
				},
				core.Text{
					ContentFunc: value,
					MaxLines:    1,
					StyleFunc: func() core.Style {
						return core.Style{FontSize: uiPt(12.5), FontVariant: core.FontTabularNums, Color: p().Text, FlexShrink: core.NoShrink}
					},
				},
			},
		}
	}

	section := func(heading func() string, show func() bool, rows ...core.Node) core.Node {
		children := make([]core.Node, 0, len(rows)+1)
		children = append(children, core.Text{
			ContentFunc: heading,
			StyleFunc: func() core.Style {
				return core.Style{FontSize: uiPt(11.5), FontWeight: core.FontWeightSemibold, Color: p().TextMuted, Margin: core.Edges{Bottom: uiPt(2)}}
			},
		})
		children = append(children, rows...)
		return core.View{
			StyleFunc: func() core.Style {
				st := core.Style{Gap: uiPt(5)}
				if show != nil && !show() {
					st.Display = core.DisplayNone
				}
				return st
			},
			Children: children,
		}
	}

	toggle := withTestID(a.adwActionRowFunc(
		cx,
		func() string { return locales.SettingsDevMemoryDetails(cx) },
		nil,
		adwRowTrailingIcon(core.Icon{
			SVGFunc: func() *core.SVG {
				if mon.detailsOpen.Get() {
					return lucide.ChevronUp()
				}
				return lucide.ChevronDown()
			},
			StyleFunc: func() core.Style {
				return core.Style{FontSize: uiPt(16), Color: p().TextMuted}
			},
		}),
		func() { mon.detailsOpen.Set(!mon.detailsOpen.GetUntracked()) },
	), "dev-memory-details-toggle")

	detailsBody := core.Show{
		When: mon.detailsOpen.Get,
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				TestID: "dev-memory-details",
				Children: []core.Node{
					hairline(a),
					core.View{
						Style: core.Style{Padding: core.Edges{Left: uiPt(14), Top: uiPt(10), Right: uiPt(14), Bottom: uiPt(12)}, Gap: uiPt(12)},
						Children: []core.Node{
							section(
								func() string { return locales.SettingsDevMemorySectionProcess(cx) },
								func() bool { return mon.snap.Get().Process.Available },
								kvRow(
									func() string { return locales.SettingsDevMemoryMetricPSS(cx) },
									func() string { return formatMemoryBytes(mon.snap.Get().Process.PSS) },
									func() bool { return mon.snap.Get().Process.PSS > 0 },
								),
								kvRow(
									func() string { return locales.SettingsDevMemoryMetricFootprint(cx) },
									func() string { return formatMemoryBytes(mon.snap.Get().Process.Footprint) },
									func() bool { return mon.snap.Get().Process.Footprint > 0 },
								),
								kvRow(
									func() string { return locales.SettingsDevMemoryMetricPrivateCommit(cx) },
									func() string { return formatMemoryBytes(mon.snap.Get().Process.PrivateUsage) },
									func() bool { return mon.snap.Get().Process.PrivateUsage > 0 },
								),
								kvRow(
									func() string {
										if mon.snap.Get().Process.PrivateUsage > 0 {
											return locales.SettingsDevMemoryMetricWorkingSet(cx)
										}
										return locales.SettingsDevMemoryMetricRSS(cx)
									},
									func() string { return formatMemoryBytes(mon.snap.Get().Process.RSS) },
									func() bool { return mon.snap.Get().Process.RSS > 0 },
								),
								kvRow(
									func() string { return locales.SettingsDevMemoryMetricPrivateDirty(cx) },
									func() string { return formatMemoryBytes(mon.snap.Get().Process.PrivateDirty) },
									func() bool { return mon.snap.Get().Process.PrivateDirty > 0 },
								),
								kvRow(
									func() string { return locales.SettingsDevMemoryMetricCompressed(cx) },
									func() string { return formatMemoryBytes(mon.snap.Get().Process.Compressed) },
									func() bool { return mon.snap.Get().Process.Compressed > 0 },
								),
								kvRow(
									func() string { return locales.SettingsDevMemoryMetricSwap(cx) },
									func() string { return formatMemoryBytes(mon.snap.Get().Process.Swap) },
									func() bool { return mon.snap.Get().Process.Swap > 0 },
								),
							),
							section(
								func() string { return locales.SettingsDevMemorySectionGo(cx) },
								nil,
								kvRow(
									func() string { return locales.SettingsDevMemoryMetricHeapObjects(cx) },
									func() string { return formatMemoryBytes(mon.snap.Get().Runtime.HeapObjects) },
									nil,
								),
								kvRow(
									func() string { return locales.SettingsDevMemoryMetricHeapLive(cx) },
									func() string { return formatMemoryBytes(mon.snap.Get().Runtime.HeapLive) },
									nil,
								),
								kvRow(
									func() string { return locales.SettingsDevMemoryMetricHeapGoal(cx) },
									func() string { return formatMemoryBytes(mon.snap.Get().Runtime.HeapGoal) },
									nil,
								),
								kvRow(
									func() string { return locales.SettingsDevMemoryMetricHeapUnused(cx) },
									func() string { return formatMemoryBytes(mon.snap.Get().Runtime.HeapUnused) },
									nil,
								),
								kvRow(
									func() string { return locales.SettingsDevMemoryMetricHeapFree(cx) },
									func() string { return formatMemoryBytes(mon.snap.Get().Runtime.HeapFree) },
									nil,
								),
								kvRow(
									func() string { return locales.SettingsDevMemoryMetricHeapReleased(cx) },
									func() string { return formatMemoryBytes(mon.snap.Get().Runtime.HeapReleased) },
									nil,
								),
								kvRow(
									func() string { return locales.SettingsDevMemoryMetricStacksRuntime(cx) },
									func() string {
										rt := mon.snap.Get().Runtime
										return formatMemoryBytes(rt.Stacks + rt.Metadata)
									},
									nil,
								),
								kvRow(
									func() string { return locales.SettingsDevMemoryMetricGoroutines(cx) },
									func() string { return strconv.Itoa(mon.snap.Get().Runtime.Goroutines) },
									nil,
								),
							),
							section(
								func() string { return locales.SettingsDevMemorySectionApp(cx) },
								nil,
								kvRow(
									func() string { return locales.SettingsDevMemoryMetricMediaCache(cx) },
									func() string {
										am := mon.snap.Get().App
										return locales.SettingsDevMemoryMetricMediaCacheValue(
											cx,
											formatMemoryBytes(am.MediaBytes),
											formatMemoryBytes(am.MediaMaxBytes),
											strconv.Itoa(am.MediaItems),
											strconv.Itoa(am.MediaMaxItems),
										)
									},
									func() bool { return mon.snap.Get().App.MediaMaxBytes > 0 },
								),
								kvRow(
									func() string { return locales.SettingsDevMemoryMetricState(cx) },
									func() string {
										am := mon.snap.Get().App
										return locales.SettingsDevMemoryMetricStateValue(cx, am.LoadedRooms, am.TimelineMsgs)
									},
									nil,
								),
								kvRow(
									func() string { return locales.SettingsDevMemoryMetricOffline(cx) },
									func() string {
										if mon.snap.Get().App.OfflineLoaded {
											return locales.SettingsDevMemoryOfflineLoaded(cx)
										}
										return locales.SettingsDevMemoryOfflineUnloaded(cx)
									},
									func() bool { return mon.snap.Get().App.HasOffline },
								),
							),
						},
					},
				},
			}
		},
	}

	return core.View{Children: []core.Node{toggle, detailsBody}}
}
