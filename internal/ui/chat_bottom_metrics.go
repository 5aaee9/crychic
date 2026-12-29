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

	emojiPanelTopGap           core.Points = 4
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

// bottomChromeMode is what occupies the space below the composer card.
type bottomChromeMode uint8

const (
	// bottomChromeIdle also covers a panel sliding out: it no longer takes
	// part in layout.
	bottomChromeIdle bottomChromeMode = iota
	bottomChromeKeyboard
	bottomChromePanelCollapsed
	bottomChromePanelExpanded
	// bottomChromePanelSearch is the panel above the keyboard raised by its own
	// search field. An open search field without a keyboard keeps the panel
	// collapsed or expanded.
	bottomChromePanelSearch
)

// replacesKeyboard reports whether the panel fills the keyboard's place down
// to the window bottom.
func (mode bottomChromeMode) replacesKeyboard() bool {
	return mode == bottomChromePanelCollapsed || mode == bottomChromePanelExpanded
}

// composerTopMargin pulls the composer up by the panel's travel, the distance
// between its expanded and collapsed heights. The panel is laid out expanded in
// both modes, so the timeline keeps its height while the panel moves.
func (mode bottomChromeMode) composerTopMargin(travel core.Points) core.Points {
	if mode.replacesKeyboard() {
		return -travel
	}
	return 0
}

// chatBottomMetrics derives the mobile bottom chrome's geometry from one
// snapshot of the environment and the emoji panel's state.
//
// Together, REPORT_V4 #1, #2, #3 and #5 are the nsgo gaps behind the math below.
// Once nsgo lays out a panel that trades places with the keyboard, these can go:
//   - keyboardFloor, which keeps the root's safe area and LayoutKeyboard still
//     while the keyboard and the panel swap
//   - keyboardHeightMatchingPanel, which tells when a rising keyboard covers the
//     panel
//   - lastKeyboardHeight, which sizes the panel while the keyboard is hidden
//   - panelTravel and composerTopMargin, which keep the timeline from resizing
//     while the panel expands
type chatBottomMetrics struct {
	windowHeight       core.Points
	safeTop            core.Points
	safeBottom         core.Points
	keyboardHeight     core.Points
	lastKeyboardHeight core.Points // settled height for this orientation, 0 if unknown

	isMobile       bool // Android or iOS, where the panel replaces the keyboard
	usesEmojiPanel bool

	panelOpen     bool
	panelClosing  bool
	panelExpanded bool
	panelSearch   bool
}

func (m chatBottomMetrics) mode() bottomChromeMode {
	switch {
	case !m.usesEmojiPanel || !m.panelOpen || m.panelClosing:
		if m.keyboardHeight > 0 {
			return bottomChromeKeyboard
		}
		return bottomChromeIdle
	case m.panelSearch && m.keyboardHeight > 0:
		return bottomChromePanelSearch
	case m.panelExpanded:
		return bottomChromePanelExpanded
	default:
		return bottomChromePanelCollapsed
	}
}

func (m chatBottomMetrics) composerBottomPadding() core.Points {
	switch {
	case m.mode().replacesKeyboard():
		return 0
	case m.isMobile || m.keyboardHeight > 0:
		return uiPt(composerKeyboardGap)
	default:
		return uiPt(composerRestGap)
	}
}

func (m chatBottomMetrics) composerPaddingEnv() core.EnvEdges {
	if m.mode().replacesKeyboard() {
		return core.EnvEdges{}
	}
	return core.EnvEdges{Bottom: core.EnvKeyboard}
}

// keyboardFloor is the target for Scope.SetKeyboardFloor.
func (m chatBottomMetrics) keyboardFloor() core.Points {
	if m.isMobile && m.mode().replacesKeyboard() {
		return m.panelCollapsedHeight()
	}
	return 0
}

// panelSafeInset is the part of the bottom safe area the panel keeps clear
// itself. A closing panel keeps it so its bottom bar does not jump.
func (m chatBottomMetrics) panelSafeInset() core.Points {
	if !m.isMobile || m.mode() == bottomChromePanelSearch {
		return 0
	}
	return m.safeBottom
}

// panelCollapsedHeight puts the composer card where the keyboard puts it:
// keyboard + composerKeyboardGap == panel + emojiPanelTopGap.
func (m chatBottomMetrics) panelCollapsedHeight() core.Points {
	kb := m.lastKeyboardHeight
	// Lower heights are frames of the keyboard's own animation.
	if m.keyboardHeight >= uiPt(emojiPanelSearchH) {
		kb = max(kb, m.keyboardHeight)
	}
	var h core.Points
	switch {
	case kb > 0:
		h = kb + uiPt(composerKeyboardGap-emojiPanelTopGap)
	case m.windowHeight > 0:
		h = core.Points(float64(m.windowHeight) * emojiPanelFallbackFraction)
		h = min(max(h, uiPt(emojiPanelFallbackMinH)), uiPt(emojiPanelFallbackMaxH)) + m.safeBottom
	default:
		h = uiPt(emojiPanelFallbackMinH) + m.safeBottom
	}
	if m.windowHeight > 0 {
		h = min(h, m.windowHeight/2)
	}
	return max(h, uiPt(emojiPanelSearchH))
}

// keyboardHeightMatchingPanel is the keyboard height that holds the composer
// card where the collapsed panel holds it.
func (m chatBottomMetrics) keyboardHeightMatchingPanel() core.Points {
	return m.panelCollapsedHeight() - uiPt(composerKeyboardGap-emojiPanelTopGap)
}

// panelExpandedHeight fits the panel and the composer card into the chat
// column. columnHeight is 0 until the column has been laid out.
func (m chatBottomMetrics) panelExpandedHeight(columnHeight core.Points) core.Points {
	collapsed := m.panelCollapsedHeight()
	if m.windowHeight <= 0 {
		return collapsed
	}
	h := core.Points(float64(m.windowHeight) * emojiPanelExpandedFraction)
	if room := m.columnHeightOr(columnHeight) - uiPt(emojiPanelMinColClearance); room > 0 {
		h = min(h, room)
	}
	return max(h, collapsed)
}

func (m chatBottomMetrics) panelTravel(columnHeight core.Points) core.Points {
	return m.panelExpandedHeight(columnHeight) - m.panelCollapsedHeight()
}

// panelSearchHeight is the panel's height in bottomChromePanelSearch.
func (m chatBottomMetrics) panelSearchHeight(columnHeight core.Points) core.Points {
	if !m.panelExpanded {
		return uiPt(emojiPanelSearchH)
	}
	room := m.columnHeightOr(columnHeight) - m.keyboardHeight - uiPt(emojiPanelMinColClearance)
	return max(room, uiPt(emojiPanelSearchH))
}

func (m chatBottomMetrics) columnHeightOr(measured core.Points) core.Points {
	if measured > 0 {
		return measured
	}
	return m.windowHeight - m.safeTop - uiPt(chatColumnFallbackTop)
}
