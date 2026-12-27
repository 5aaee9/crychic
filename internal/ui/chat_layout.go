// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"math"

	"github.com/nsgo-dev/nsgo/core"
)

const (
	messageAvatarGap = core.Points(12)

	// Adaptive horizontal insets for chat timelines: tight on narrow/mobile
	// viewports, smoothly ramping on medium desktop widths, and centering a
	// comfortable reading column on wide viewports (AdwClamp style). The right
	// inset carries a slight optical bias (+4pt narrow -> +16pt wide) to
	// balance the 48pt avatar+gap gutter on the left.
	chatPadLeftMin    = core.Points(12)
	chatPadRightMin   = core.Points(16)
	chatPadXRampStart = core.Points(440)
	chatPadXRampEnd   = core.Points(960)
	chatPadLeftMax    = core.Points(20)
	chatPadRightMax   = core.Points(36)
	chatMaxContentW   = chatPadXRampEnd - chatPadLeftMax - chatPadRightMax // 904pt (continuous at ramp end)
	// chatPadTop is the fixed height of the top-of-history status header
	// ("Loading earlier messages…" / "No earlier messages").
	chatPadTop = core.Points(44)
	// chatTypingStripHeight is the height of the typing indicator overlay at the
	// bottom of the timeline. chatPadBottom reserves this space inside the scroll
	// content so the newest message stays clear of the typing bar when at bottom,
	// while the band stays transparent and click-through when nobody is typing.
	chatTypingStripHeight   = core.Points(18)
	chatPadBottom           = core.Points(10) + chatTypingStripHeight
	chatLoadMoreScreens     = core.Points(1.5)
	chatUnreadDividerHeight = core.Points(32)
	chatDayDividerHeight    = core.Points(32)
	// chatPageFraction matches GTK's page_increment: a page step keeps the
	// previous screen's last tenth in view as reading context.
	chatPageFraction = core.Points(0.9)
	// chatMaxAnimatedScreens caps programmatic animated jumps so long cross-window
	// jumps commit in one step instead of churning rows every animation frame.
	chatMaxAnimatedScreens = core.Points(2)
	// chatAvatarStickyInset is how far a group's avatar pins below the viewport top.
	chatAvatarStickyInset = core.Points(8)
)

type chatRowBox struct {
	marginL, marginR core.Points
	padL, padR       core.Points
	radius           core.Points
}

// chatTimelinePad returns the adaptive left/right content insets for a chat
// timeline of width viewport. Zero/negative widths fall back to messageRowPadLeft.
func chatTimelinePad(viewport core.Points) (left, right core.Points) {
	if viewport <= 0 {
		p := uiPt(messageRowPadLeft)
		return p, p
	}
	switch {
	case viewport <= uiPt(chatPadXRampStart):
		return uiPt(chatPadLeftMin), uiPt(chatPadRightMin)
	case viewport <= uiPt(chatPadXRampEnd):
		t := (viewport - uiPt(chatPadXRampStart)) / uiPt(chatPadXRampEnd-chatPadXRampStart)
		l := core.Points(math.Round(float64(uiPt(chatPadLeftMin) + uiPt(chatPadLeftMax-chatPadLeftMin)*t)))
		r := core.Points(math.Round(float64(uiPt(chatPadRightMin) + uiPt(chatPadRightMax-chatPadRightMin)*t)))
		return l, r
	default:
		extra := core.Points(math.Round(float64((viewport - uiPt(chatMaxContentW) - uiPt(chatPadLeftMax+chatPadRightMax)) / 2)))
		return uiPt(chatPadLeftMax) + extra, uiPt(chatPadRightMax) + extra
	}
}

// chatRowBoxLayout splits chatTimelinePad into the message row's outer margin,
// inner padding, and corner radius. While messages span the full pane width
// (<= chatPadXRampEnd), rows stay full-bleed with square corners; once clamped
// into a centered column on wide screens, the hover/selection surface is
// symmetrically centered (matching the composer) with extra inner right padding
// to balance the left avatar gutter.
func chatRowBoxLayout(viewport core.Points) chatRowBox {
	padL, padR := chatTimelinePad(viewport)
	if viewport <= uiPt(chatPadXRampEnd) {
		return chatRowBox{padL: padL, padR: padR}
	}
	margin := core.Points(math.Round(float64((padL+padR)/2))) - uiPt(20)
	return chatRowBox{
		marginL: margin,
		marginR: margin,
		padL:    padL - margin,
		padR:    padR - margin,
		radius:  uiPt(8),
	}
}

func (a *App) chatViewportW() core.Points {
	if a.chatView == nil || a.chatView.viewportWidth == nil {
		return 0
	}
	return a.chatView.viewportWidth.Get()
}

func (a *App) chatTimelinePadLeft() core.Points {
	left, _ := chatTimelinePad(a.chatViewportW())
	return left
}

func (a *App) chatComposerSideInset() core.Points {
	w := a.chatViewportW()
	if w <= 0 {
		return uiPt(composerSideInset)
	}
	if box := chatRowBoxLayout(w); box.marginL > 0 || box.marginR > 0 {
		return core.Points(math.Round(float64((box.marginL + box.marginR) / 2)))
	}
	padL, padR := chatTimelinePad(w)
	return core.Points(math.Round(float64((padL + padR) / 2)))
}

func messageContentWidth(viewport core.Points) core.Points {
	padL, padR := chatTimelinePad(viewport)
	return max(0, viewport-padL-padR-uiPt(messageAvatarSize+messageAvatarGap))
}

func reactionHeight(textScale float32) core.Points {
	return max(uiPt(24), scalePt(uiPt(18), textScale)+uiPt(6))
}
