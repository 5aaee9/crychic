// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/state"
)

// timelineOrderBanner warns when the homeserver is delivering older messages
// out of order in the selected room's live timeline, and offers a one-click
// reload from /messages to restore topological order.
func (a *App) timelineOrderBanner(cx *core.Scope) core.Node {
	var (
		cachedRoom id.RoomID
		cachedRev  uint64
		cachedOut  bool
	)
	reloading := newKeyedValues[accountRoomKey, bool](cx)

	isOutOfOrder := func() bool {
		_ = a.rev.Get()
		rid := a.selectedRoom.Get()
		if rid == "" || a.isSelectedRoomPreview() {
			return false
		}
		if a.dismissedTimelineOrder.Get(a.roomOpKey(rid)) {
			return false
		}
		var (
			rev     uint64
			focused bool
			out     bool
		)
		a.store.WithRLock(func(st *state.Store) {
			focused = st.FocusedTimelines[rid] != nil
			if focused {
				return
			}
			rev = st.TimelineRev[rid]
			if rid == cachedRoom && rev == cachedRev {
				out = cachedOut
				return
			}
			out = state.HasOutOfOrderTimeline(st.Timelines[rid])
			cachedRoom = rid
			cachedRev = rev
			cachedOut = out
		})
		return !focused && out
	}

	reloadCurrent := func() {
		rid := a.selectedRoom.Get()
		if rid == "" {
			return
		}
		reload := a.reloadTimelineFn
		if reload == nil {
			if a.matrix == nil {
				return
			}
			reload = a.matrix.ReloadTimeline
		}
		key := a.roomOpKey(rid)
		if reloading.Get(key) {
			return
		}
		reloading.Set(key, true)
		go func() {
			err := reload(context.Background(), rid)
			cx.Post(func() {
				reloading.Set(key, false)
				if err != nil {
					a.showErrorToast(err, locales.ChatTimelineOrderReloadFailed(cx, formatMatrixError(locales.For(cx), err)))
					return
				}
				a.dismissedTimelineOrder.Set(key, false)
			})
		}()
	}

	return core.Show{
		When: isOutOfOrder,
		Then: func(cx *core.Scope) core.Node {
			isBusy := func() bool {
				rid := a.selectedRoom.Get()
				if rid == "" {
					return false
				}
				return reloading.Get(a.roomOpKey(rid))
			}
			dismissBtn := a.adwIconButtonFunc(cx, lucide.X, func() string { return locales.ChatTimelineOrderDismiss(cx) }, nil, func() {
				if rid := a.selectedRoom.Get(); rid != "" {
					a.dismissedTimelineOrder.Set(a.roomOpKey(rid), true)
				}
			})
			dismissBtn.TestID = "timeline-order-dismiss"
			return core.View{
				TestID: "timeline-order-banner",
				StyleFunc: func() core.Style {
					p := a.roles()
					return core.Style{
						FlexShrink:  core.NoShrink,
						Direction:   core.Row,
						AlignItems:  core.AlignCenter,
						Padding:     core.Edges{Left: uiPt(18), Top: uiPt(6), Right: uiPt(10), Bottom: uiPt(6)},
						Gap:         uiPt(10),
						Background:  p.Fill,
						Borders:     core.Edges{Bottom: 1},
						BorderColor: p.Hairline,
					}
				},
				Children: []core.Node{
					core.Icon{
						SVG: lucide.TriangleAlert(),
						StyleFunc: func() core.Style {
							return core.Style{FontSize: uiPt(16), FlexShrink: core.NoShrink, Color: a.roles().TextSecondary}
						},
					},
					core.View{
						Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Gap: 1},
						Children: []core.Node{
							core.Text{
								ContentFunc: func() string { return locales.ChatTimelineOrderTitle(cx) },
								MaxLines:    1,
								StyleFunc: func() core.Style {
									return core.Style{FontSize: uiPt(13), FontWeight: core.FontWeightSemibold, Color: a.roles().Text}
								},
							},
							core.Text{
								ContentFunc: func() string { return locales.ChatTimelineOrderSubtitle(cx) },
								MaxLines:    2,
								StyleFunc: func() core.Style {
									return core.Style{FontSize: uiPt(12), Color: a.roles().TextMuted}
								},
							},
						},
					},
					core.View{
						Style: core.Style{FlexShrink: core.NoShrink, Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(6)},
						Children: []core.Node{
							a.adwCompactButtonBusy(cx, func() string { return locales.ChatTimelineOrderReload(cx) }, adwButtonRegular, isBusy, isBusy, reloadCurrent),
							dismissBtn,
						},
					},
				},
			}
		},
	}
}
