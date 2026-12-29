// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"strconv"

	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"

	"crychic/internal/locales"
	"crychic/internal/state"
	"crychic/internal/theme"
)

// pinnedMessageBar renders a Telegram-style pinned message strip directly below
// the room header bar. Clicking jumps to the displayed pinned message (and
// cycles through multiple pins); the Pin button opens the full list dialog;
// the X button hides the bar locally until a new message is pinned.
func (a *App) pinnedMessageBar(cx *core.Scope) core.Node {
	pinIdx := core.NewSignal(cx, 0)

	cx.Effect(func() {
		_ = a.selectedRoom.Get()
		cx.Untrack(func() {
			pinIdx.Set(0)
		})
	})

	visiblePins := func() []state.PinnedMessage {
		rid := a.selectedRoom.Get()
		pins, _ := a.splitRoomPins(rid)
		if len(pins) == 0 {
			return nil
		}
		if a.dismissedPins.Get(a.roomOpKey(rid)) == pins[0].EventID {
			return nil
		}
		return pins
	}

	currentPin := func() (state.PinnedMessage, int, int) {
		pins := visiblePins()
		if len(pins) == 0 {
			return state.PinnedMessage{}, 0, 0
		}
		idx := pinIdx.Get()
		if idx < 0 || idx >= len(pins) {
			idx = 0
		}
		return pins[idx], idx, len(pins)
	}

	return core.Show{
		When: func() bool { return len(visiblePins()) > 0 },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				TestID: "pinned-message-bar",
				Style: core.Style{
					FlexShrink:  core.NoShrink,
					Direction:   core.Row,
					AlignItems:  core.AlignCenter,
					Padding:     core.Edges{Left: uiPt(16), Top: uiPt(6), Right: uiPt(10), Bottom: uiPt(6)},
					Gap:         uiPt(10),
					Background:  theme.ColorView,
					Borders:     core.Edges{Bottom: 1},
					BorderColor: theme.ColorHairline,
				},
				Children: []core.Node{
					// Left Telegram-style vertical accent indicator (segmented when multiple pins)
					core.Dynamic(func(*core.Scope) core.Node {
						_, idx, total := currentPin()
						segs := total
						if segs < 1 {
							segs = 1
						}
						if segs > 4 {
							segs = 4
						}
						activeSeg := idx % segs
						bars := make([]core.Node, 0, segs)
						for i := 0; i < segs; i++ {
							isActive := i == activeSeg
							bars = append(bars, core.View{
								StyleFunc: func() core.Style {
									p := a.roles()
									bg := p.FillStronger
									if isActive {
										bg = p.Accent
									}
									return core.Style{
										Width:        core.Pt(uiPt(3)),
										FlexGrow:     1,
										CornerRadius: uiPt(999),
										Background:   bg,
									}
								},
							})
						}
						return core.View{
							Style: core.Style{
								Width:      core.Pt(uiPt(3)),
								Height:     core.Pt(uiPt(32)),
								Gap:        uiPt(2),
								FlexShrink: core.NoShrink,
							},
							Children: bars,
						}
					}),
					// Clickable title + snippet area
					core.View{
						LabelFunc: func() string { return locales.ChatJumpToPinned(cx) },
						Tooltip:   a.tooltipFunc(func() string { return locales.ChatJumpToPinned(cx) }),
						OnPress: func(core.PressEvent) {
							pm, idx, total := currentPin()
							if pm.EventID == "" {
								return
							}
							a.jumpToMessageWithSource(a.selectedRoom.Get(), pm.EventID, jumpSourcePinned)
							if total > 1 {
								pinIdx.Set((idx + 1) % total)
							}
						},
						Style: core.Style{
							FlexGrow:     1,
							FlexShrink:   core.Shrink(1),
							MinWidth:     core.Pt(0),
							Gap:          1,
							Padding:      edgesXY(uiPt(4), uiPt(2)),
							CornerRadius: uiPt(6),
							Cursor:       core.CursorPointer,
							Hover:        &core.Style{Background: theme.ColorHover},
						},
						Children: []core.Node{
							core.Text{
								ContentFunc: func() string {
									_, idx, total := currentPin()
									if total > 1 {
										return locales.ChatPinnedTitleOf(cx, strconv.Itoa(idx+1), strconv.Itoa(total))
									}
									return locales.ChatPinnedTitle(cx)
								},
								MaxLines: 1,
								Style: core.Style{
									FontSize:   uiPt(12.5),
									FontWeight: core.FontWeightBold,
									Color:      theme.ColorText,
								},
							},
							a.replySnippet(
								func() (textview.Document, []state.PreviewThumb) {
									pm, _, _ := currentPin()
									msgs := locales.For(cx)
									p := a.roles()
									snippet := formatPinnedSnippet(msgs, pm)
									doc, thumbs := a.messagePreviewDoc(a.selectedRoom.Get(), pm.EventID, pm.Preview, snippet, p.Sidebar, p.TextMuted)
									if pm.SenderName != "" && snippet != "" {
										doc = prependInline(doc, textview.Text{Text: msgs.PreviewSenderColon(pm.SenderName)})
									}
									return doc, thumbs
								},
								snippetPinned,
							),
						},
					},
					// View all pinned messages button (when > 1 pinned)
					core.Show{
						When: func() bool {
							_, _, total := currentPin()
							return total > 1
						},
						Then: func(cx *core.Scope) core.Node {
							return a.adwIconButtonFunc(cx, lucide.Pin, func() string { return locales.ChatAllPinned(cx) }, nil, func() {
								a.pinnedOpen.Set(true)
							})
						},
					},
					// Dismiss pinned bar locally
					core.View{
						LabelFunc: func() string { return locales.ChatHidePinned(cx) },
						Tooltip:   a.tooltipFunc(func() string { return locales.ChatHidePinned(cx) }),
						OnPress: func(core.PressEvent) {
							rid := a.selectedRoom.Get()
							pins, _ := a.splitRoomPins(rid)
							if rid != "" && len(pins) > 0 {
								a.dismissedPins.Set(a.roomOpKey(rid), pins[0].EventID)
							}
						},
						Style: core.Style{
							Width:          core.Pt(uiPt(28)),
							Height:         core.Pt(uiPt(28)),
							FlexShrink:     core.NoShrink,
							CornerRadius:   uiPt(7),
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
							Cursor:         core.CursorPointer,
							Hover:          &core.Style{Background: theme.ColorHover},
						},
						Children: []core.Node{
							core.Icon{
								SVG:   lucide.X(),
								Style: core.Style{FontSize: uiPt(15), Color: theme.ColorTextMuted},
							},
						},
					},
				},
			}
		},
	}
}
