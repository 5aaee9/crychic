// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"fmt"
	"slices"
	"strconv"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/state"
	"crychic/internal/theme"
)

const (
	maxVisibleReceipts         = 3
	trailingMetaGap            = core.Points(12)
	trailingMetaInlineGap      = core.Points(24)
	trailingMetaMaxShrinkRatio = 0.15
	trailingSpacerCustomName   = "crychic-trailing-meta-spacer"
)

type trailingMetaMode uint8

const (
	trailingMetaBeside trailingMetaMode = iota
	trailingMetaInline
	trailingMetaBelow
)

// trailingMetaFitsBeside reports whether placing trailingMeta (of width need,
// including its gap) beside content whose natural width is natW inside avail
// shrinks the content by at most trailingMetaMaxShrinkRatio.
func trailingMetaFitsBeside(avail, natW, need core.Points) bool {
	if avail <= 0 {
		return true
	}
	if natW <= 0 || natW > avail {
		natW = avail
	}
	if natW+need <= avail {
		return true
	}
	rem := avail - need
	if rem <= 0 {
		return false
	}
	return (natW-rem)/natW <= trailingMetaMaxShrinkRatio
}

// estimateTrailingMetaWidth estimates trailingMeta's rendered width before
// OnLayout reports its exact measurement, avoiding a first-frame jump.
func estimateTrailingMetaWidth(m *state.Message, compact bool) core.Points {
	if m == nil {
		return 0
	}
	var w core.Points
	if n := len(m.Receipts); n > 0 {
		vis := min(n, maxVisibleReceipts)
		w += uiPt(6) + uiPt(17) + core.Points(vis-1)*uiPt(13)
		if n > maxVisibleReceipts {
			w += uiPt(34)
		}
	}
	if compact && (m.IsEdited || m.IsPending) && !m.IsRedacted {
		if w > 0 {
			w += uiPt(trailingMetaGap)
		}
		w += uiPt(44)
	}
	return w
}

// trailingMetaContentNaturalWidth returns the preferred width of non-text
// bottom content (such as an image or card) before any shrinking, or avail for
// full-width blocks.
func (a *App) trailingMetaContentNaturalWidth(m *state.Message, avail core.Points, hasLinkPreview bool) core.Points {
	if m == nil || avail <= 0 {
		return avail
	}
	if hasLinkPreview {
		return min(avail, uiPt(360))
	}
	if showMessageBodyText(m) && !m.IsIgnored && !m.IsRedacted {
		// Bottom content is a full-width non-paragraph text block (e.g. code
		// block, blockquote, list); drop trailingMeta below rather than
		// shrinking media above it.
		return avail
	}
	if len(m.Gallery) > 0 {
		return galleryLayoutMetrics(a.chatImageScaleFactor(), a.chatTextScaleFactor(), avail).width
	}
	if isImageMessage(m) || isVideoMessage(m) {
		w, _ := inlineImageBoxSizeScaled(m.MediaWidth, m.MediaHeight, m.IsSticker, a.chatImageScaleFactor(), avail)
		return w
	}
	if isAttachmentMessage(m) || isVoiceMessage(m) || isLocationMessage(m) || isPollMessage(m) {
		return min(avail, uiPt(360))
	}
	return avail
}

func documentEndsInParagraph(doc textview.Document) bool {
	if len(doc.Footnotes) > 0 || len(doc.Blocks) == 0 {
		return false
	}
	_, ok := doc.Blocks[len(doc.Blocks)-1].(textview.Paragraph)
	return ok
}

func appendTrailingSpacer(doc textview.Document) textview.Document {
	if !documentEndsInParagraph(doc) {
		return doc
	}
	blocks := slices.Clone(doc.Blocks)
	last, ok := blocks[len(blocks)-1].(textview.Paragraph)
	if !ok {
		return doc
	}
	content := make([]textview.Inline, len(last.Content)+1)
	copy(content, last.Content)
	content[len(last.Content)] = textview.Custom{Name: trailingSpacerCustomName}
	last.Content = content
	blocks[len(blocks)-1] = last
	doc.Blocks = blocks
	return doc
}

// readReceiptsPopover makes a message's read receipt stack open the list of
// users whose read position stops at that message.
func (a *App) readReceiptsPopover(cx *core.Scope, msgAt func() *state.Message, stack core.Node) core.Node {
	open := core.NewSignal(cx, false)
	receipts := func() []state.Receipt {
		if m := msgAt(); m != nil {
			return m.Receipts
		}
		return nil
	}
	roomID := func() id.RoomID {
		if m := msgAt(); m != nil && m.RoomID != "" {
			return m.RoomID
		}
		return a.selectedRoom.Get()
	}
	title := func() string { return locales.ReceiptsReadBy(cx, strconv.Itoa(len(receipts()))) }

	return core.Show{When: func() bool { return len(receipts()) > 0 }, Then: func(cx *core.Scope) core.Node {
		return base.Popover{
			Open:         open.Get,
			OnOpenChange: func(v bool, _ base.Reason) { open.Set(v) },
			// Small scrolls carry the list along with the stack; once the stack
			// scrolls out of sight the list would pin to the viewport edge, so it
			// closes instead.
			OnPosition: func(p core.OverlayPosition) {
				if p.AnchorHidden {
					open.Set(false)
				}
			},
			Placement:     core.PlaceTop,
			Align:         core.AlignEnd,
			Offset:        uiPt(4),
			Margin:        uiPt(8),
			LabelFunc:     title,
			TestID:        "read-receipts",
			Tooltip:       a.tooltipFunc(title),
			StartingStyle: popoverEnterStyle(motionFromBelow),
			EndingStyle:   popoverExitStyle(),
			PopupStyleFunc: func() core.Style {
				p := a.roles()
				return core.Style{
					Padding:      core.All(uiPt(6)),
					Gap:          uiPt(2),
					CornerRadius: uiPt(10),
					Background:   p.Popover,
					BorderWidth:  1,
					BorderColor:  p.Border,
					FontFamily:   a.effectiveUIFontFamilyOverride(),
					Shadows:      []core.BoxShadow{{Offset: core.Point{Y: uiPt(6)}, Blur: uiPt(18), Color: p.Shadow}},
					Transition:   motionTransitionPopover(),
				}
			},
			StyleFunc: func() core.Style {
				return core.Style{
					Padding:       edgesXY(uiPt(3), uiPt(2)),
					CornerRadius:  uiPt(999),
					Cursor:        core.CursorPointer,
					PointerEvents: a.messageContentPointerEvents(),
					Hover:         &core.Style{Background: a.roles().Hover},
				}
			},
			Trigger: stack,
			Children: []core.Node{
				core.Text{
					ContentFunc: title,
					Style: core.Style{
						FontSize:   uiPt(11.5),
						FontWeight: core.FontWeightSemibold,
						Color:      theme.ColorTextMuted,
						Padding:    edgesXY(uiPt(10), uiPt(4)),
					},
				},
				core.Scroll{
					Style: core.Style{MaxHeight: core.Pt(uiPt(240)), MinWidth: core.Pt(uiPt(220)), MaxWidth: core.Pt(uiPt(280))},
					Children: []core.Node{
						core.Each(receipts, func(r state.Receipt) id.UserID { return r.UserID }, func(cx *core.Scope, item func() state.Receipt, _ func() int) core.Node {
							return a.readReceiptRow(cx, item, func() {
								open.Set(false)
								a.openUserDetails(cx, item().UserID, roomID())
							})
						}),
					},
				},
			},
		}
	}}
}

func (a *App) readReceiptRow(cx *core.Scope, item func() state.Receipt, onPress func()) core.Node {
	name := func() string {
		if r := item(); r.Display != "" {
			return r.Display
		}
		return string(item().UserID)
	}
	return core.View{
		TestID:    "read-receipt-" + string(item().UserID),
		LabelFunc: name,
		OnPress:   func(core.PressEvent) { onPress() },
		Style: core.Style{
			Direction:    core.Row,
			AlignItems:   core.AlignCenter,
			MinHeight:    core.Pt(uiPt(32)),
			Padding:      edgesXY(uiPt(8), uiPt(3)),
			Gap:          uiPt(8),
			CornerRadius: uiPt(7),
			Cursor:       core.CursorPointer,
			Hover:        &core.Style{Background: theme.ColorHover},
			Active:       &core.Style{Background: theme.ColorActive},
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{FlexShrink: core.NoShrink},
				Children: []core.Node{
					a.adwAvatar(
						cx,
						func() id.ContentURIString { return item().AvatarMXC },
						func() string { return item().Abbr },
						func() int { return item().ColorIndex },
						uiPt(22), uiPt(999), uiPt(9.5),
					),
				},
			},
			core.Text{
				ContentFunc: name,
				MaxLines:    1,
				Style:       core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), FontSize: uiPt(13), Color: theme.ColorText},
			},
			core.Text{
				ContentFunc: func() string { return formatSidebarTimestamp(locales.For(cx), item().Timestamp) },
				MaxLines:    1,
				Style:       core.Style{FlexShrink: core.NoShrink, FontSize: uiPt(11.5), Color: theme.ColorTextSubtle},
			},
		},
	}
}

func (a *App) inlineReadReceipts(cx *core.Scope, msgAt func() *state.Message) core.Node {
	children := make([]core.Node, 0, maxVisibleReceipts+1)
	for i := range maxVisibleReceipts {
		item := func() state.Receipt {
			if m := msgAt(); m != nil && i < len(m.Receipts) {
				return m.Receipts[i]
			}
			return state.Receipt{}
		}
		children = append(children, core.View{
			StyleFunc: func() core.Style {
				if m := msgAt(); m == nil || i >= len(m.Receipts) {
					return core.Style{Display: core.DisplayNone}
				}
				marginLeft := core.Points(0)
				if i > 0 {
					marginLeft = uiPt(-4)
				}
				return core.Style{
					Width:        core.Pt(uiPt(17)),
					Height:       core.Pt(uiPt(17)),
					CornerRadius: uiPt(999),
					BorderWidth:  uiPt(1.5),
					BorderColor:  theme.ColorView,
					Margin:       core.Edges{Left: marginLeft},
					Overflow:     core.Hidden,
				}
			},
			Children: []core.Node{
				a.adwAvatar(
					cx,
					func() id.ContentURIString { return item().AvatarMXC },
					func() string { return item().Abbr },
					func() int { return item().ColorIndex },
					uiPt(14), uiPt(999), uiPt(8.5),
				),
			},
		})
	}
	children = append(children, core.Show{
		When: func() bool {
			m := msgAt()
			return m != nil && len(m.Receipts) > maxVisibleReceipts
		},
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				StyleFunc: func() core.Style {
					p := a.roles()
					return core.Style{
						Height:         core.Pt(max(uiPt(17), a.chatTextPt(uiPt(17)))),
						Padding:        edgesXY(uiPt(5), 0),
						Margin:         core.Edges{Left: uiPt(3)},
						CornerRadius:   uiPt(999),
						Background:     p.Card,
						BorderWidth:    1,
						BorderColor:    p.Border,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
					}
				},
				Children: []core.Node{
					core.Text{
						ContentFunc: func() string {
							if m := msgAt(); m != nil && len(m.Receipts) > maxVisibleReceipts {
								return fmt.Sprintf("+%d", len(m.Receipts)-maxVisibleReceipts)
							}
							return ""
						},
						StyleFunc: func() core.Style {
							return core.Style{
								Color:      a.roles().TextMuted,
								FontSize:   a.chatTextPt(uiPt(10)),
								FontWeight: core.FontWeightSemibold,
							}
						},
					},
				},
			}
		},
	})
	return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter}, Children: children}
}
