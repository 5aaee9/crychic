// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import "github.com/nsgo-dev/nsgo/core"

const (
	// composerRestGap is the space below the composer card on desktop.
	composerRestGap core.Points = 16
	// composerKeyboardGap separates the composer card from the keyboard, or
	// from the emoji panel standing in its place.
	composerKeyboardGap core.Points = 8

	emojiPanelFallbackMinH     core.Points = 280
	emojiPanelFallbackMaxH     core.Points = 360
	emojiPanelFallbackFraction float64     = 0.38
	emojiPanelSearchH          core.Points = 220
	emojiPanelExpandedFraction float64     = 0.78
	emojiPanelMinColClearance  core.Points = 128
	// chatColumnFallbackTop is the header height assumed until the chat column
	// has been laid out.
	chatColumnFallbackTop core.Points = 52
)

// chatBottomMetrics derives the emoji panel's heights from one snapshot of the
// environment.
type chatBottomMetrics struct {
	windowHeight       core.Points
	safeTop            core.Points
	safeBottom         core.Points
	keyboardHeight     core.Points
	lastKeyboardHeight core.Points // settled height for this orientation, 0 if unknown
	columnHeight       core.Points // timeline and composer column, 0 until laid out
}

// panelPeekHeight is the keyboard's height, so the composer card stays where it
// is when the two trade places.
func (m chatBottomMetrics) panelPeekHeight() core.Points {
	h := m.lastKeyboardHeight
	// Lower heights are frames of the keyboard's own animation.
	if m.keyboardHeight >= uiPt(emojiPanelSearchH) {
		h = max(h, m.keyboardHeight)
	}
	if h <= 0 {
		h = core.Points(float64(m.windowHeight) * emojiPanelFallbackFraction)
		h = min(max(h, uiPt(emojiPanelFallbackMinH)), uiPt(emojiPanelFallbackMaxH)) + m.safeBottom
	}
	if m.windowHeight > 0 {
		h = min(h, m.windowHeight/2)
	}
	return max(h, uiPt(emojiPanelSearchH))
}

// panelFullHeight fits the panel and the composer card into the chat column.
func (m chatBottomMetrics) panelFullHeight() core.Points {
	peek := m.panelPeekHeight()
	if m.windowHeight <= 0 {
		return peek
	}
	h := core.Points(float64(m.windowHeight) * emojiPanelExpandedFraction)
	if room := m.columnRoom(); room > 0 {
		h = min(h, room)
	}
	return max(h, peek)
}

// panelSearchHeight is the panel's height above the keyboard its search raised.
func (m chatBottomMetrics) panelSearchHeight(expanded bool) core.Points {
	if !expanded {
		return uiPt(emojiPanelSearchH)
	}
	return max(m.columnRoom()-m.keyboardHeight, uiPt(emojiPanelSearchH))
}

// columnRoom is what the chat column leaves for a panel below the composer.
func (m chatBottomMetrics) columnRoom() core.Points {
	column := m.columnHeight
	if column <= 0 {
		column = m.windowHeight - m.safeTop - uiPt(chatColumnFallbackTop)
	}
	return column - uiPt(emojiPanelMinColClearance)
}
