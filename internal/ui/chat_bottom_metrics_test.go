// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
)

func setTestUIScale(t *testing.T, scale float32) {
	t.Helper()
	prev := interfaceScaleBits.Load()
	t.Cleanup(func() { interfaceScaleBits.Store(prev) })
	setEffectiveUIScale(scale)
}

func phoneBottomMetrics() chatBottomMetrics {
	return chatBottomMetrics{
		windowHeight:       844,
		safeTop:            47,
		safeBottom:         34,
		lastKeyboardHeight: 336,
		isMobile:           true,
		usesEmojiPanel:     true,
	}
}

// rootSafeBottom is the bottom inset the app root's EnvSafeArea adds: nsgo
// takes the keyboard or its floor, whichever is higher, off the safe area.
func rootSafeBottom(m chatBottomMetrics) core.Points {
	return max(m.safeBottom-max(m.keyboardHeight, m.keyboardFloor()), 0)
}

// composerCardInset is the resting distance from the window bottom to the
// composer card, added up as layout does.
func composerCardInset(m chatBottomMetrics) core.Points {
	inset := rootSafeBottom(m) + m.composerBottomPadding()
	if m.composerPaddingEnv().Bottom == core.EnvKeyboard {
		inset += m.keyboardHeight
	}
	switch m.mode() {
	case bottomChromePanelCollapsed:
		inset += uiPt(emojiPanelTopGap) + m.panelCollapsedHeight()
	case bottomChromePanelExpanded:
		inset += uiPt(emojiPanelTopGap) + m.panelExpandedHeight(0)
	case bottomChromePanelSearch:
		inset += uiPt(emojiPanelTopGap) + m.panelSearchHeight(0)
	}
	return inset
}

func TestChatBottomMetricsTransitions(t *testing.T) {
	setTestUIScale(t, 1)
	m := phoneBottomMetrics()
	keyboardEnv := core.EnvEdges{Bottom: core.EnvKeyboard}
	const travel core.Points = 277

	for _, step := range []struct {
		name      string
		change    func()
		mode      bottomChromeMode
		padding   core.Points
		env       core.EnvEdges
		topMargin core.Points
		floor     core.Points
	}{
		{"idle", func() {}, bottomChromeIdle, 8, keyboardEnv, 0, 0},
		{"idle to keyboard", func() { m.keyboardHeight = 336 }, bottomChromeKeyboard, 8, keyboardEnv, 0, 0},
		{"keyboard to panel", func() { m.panelOpen = true }, bottomChromePanelCollapsed, 0, core.EnvEdges{}, -travel, 340},
		{"keyboard gone below panel", func() { m.keyboardHeight = 0 }, bottomChromePanelCollapsed, 0, core.EnvEdges{}, -travel, 340},
		{"panel expands", func() { m.panelExpanded = true }, bottomChromePanelExpanded, 0, core.EnvEdges{}, -travel, 340},
		{"search opens before its keyboard", func() { m.panelSearch = true }, bottomChromePanelExpanded, 0, core.EnvEdges{}, -travel, 340},
		{"expanded to search", func() { m.keyboardHeight = 300 }, bottomChromePanelSearch, 8, keyboardEnv, 0, 0},
		{"search to expanded", func() { m.keyboardHeight = 0 }, bottomChromePanelExpanded, 0, core.EnvEdges{}, -travel, 340},
		{"panel collapses", func() { m.panelExpanded, m.panelSearch = false, false }, bottomChromePanelCollapsed, 0, core.EnvEdges{}, -travel, 340},
		{"collapsed to search", func() { m.panelSearch, m.keyboardHeight = true, 300 }, bottomChromePanelSearch, 8, keyboardEnv, 0, 0},
		{"search closes above its keyboard", func() { m.panelSearch = false }, bottomChromePanelCollapsed, 0, core.EnvEdges{}, -travel, 340},
		{"panel to keyboard", func() { m.panelOpen = false }, bottomChromeKeyboard, 8, keyboardEnv, 0, 0},
		{"panel reopens", func() { m.panelOpen, m.keyboardHeight = true, 0 }, bottomChromePanelCollapsed, 0, core.EnvEdges{}, -travel, 340},
		{"panel slides out", func() { m.panelClosing = true }, bottomChromeIdle, 8, keyboardEnv, 0, 0},
		{"back to idle", func() { m.panelOpen, m.panelClosing = false, false }, bottomChromeIdle, 8, keyboardEnv, 0, 0},
		{"window too wide for the panel", func() { m.panelOpen, m.usesEmojiPanel = true, false }, bottomChromeIdle, 8, keyboardEnv, 0, 0},
	} {
		step.change()
		if got := m.mode(); got != step.mode {
			t.Fatalf("%s: mode = %d, want %d", step.name, got, step.mode)
		}
		if got := m.composerBottomPadding(); !near(got, step.padding) {
			t.Errorf("%s: composer bottom padding = %v, want %v", step.name, got, step.padding)
		}
		if got := m.composerPaddingEnv(); got != step.env {
			t.Errorf("%s: composer PaddingEnv = %+v, want %+v", step.name, got, step.env)
		}
		if got := m.mode().composerTopMargin(m.panelTravel(0)); !near(got, step.topMargin) {
			t.Errorf("%s: composer top margin = %v, want %v", step.name, got, step.topMargin)
		}
		if got := m.keyboardFloor(); !near(got, step.floor) {
			t.Errorf("%s: keyboard floor = %v, want %v", step.name, got, step.floor)
		}
	}
}

func TestChatBottomMetricsSwapHoldsComposer(t *testing.T) {
	for _, scale := range []float32{1, 1.25} {
		setTestUIScale(t, scale)
		m := phoneBottomMetrics()
		m.keyboardHeight = m.lastKeyboardHeight
		withKeyboard := composerCardInset(m)
		if got := m.keyboardHeightMatchingPanel(); !near(got, m.lastKeyboardHeight) {
			t.Errorf("scale %v: keyboard height matching the panel = %v, want %v", scale, got, m.lastKeyboardHeight)
		}

		m.panelOpen = true
		floor := m.keyboardFloor()
		for _, kb := range []core.Points{336, 240, 120, 20, 0, 40, 240, 336} {
			m.keyboardHeight = kb
			if got := composerCardInset(m); !near(got, withKeyboard) {
				t.Errorf("scale %v, keyboard %v: composer inset = %v, want %v", scale, kb, got, withKeyboard)
			}
			// nsgo animates LayoutKeyboard when this maximum changes.
			if got := max(kb, m.keyboardFloor()); got != floor {
				t.Errorf("scale %v, keyboard %v: effective bottom = %v, want %v", scale, kb, got, floor)
			}
		}
	}
}

func TestChatBottomMetricsConsumesSafeAreaOnce(t *testing.T) {
	setTestUIScale(t, 1)

	t.Run("without panel", func(t *testing.T) {
		m := phoneBottomMetrics()
		for _, kb := range []core.Points{0, 20, 34, 120, 336} {
			m.keyboardHeight = kb
			if got, want := composerCardInset(m), 8+max(kb, m.safeBottom); !near(got, want) {
				t.Errorf("keyboard %v: composer inset = %v, want %v", kb, got, want)
			}
		}
	})
	t.Run("panel in the keyboard's place", func(t *testing.T) {
		m := phoneBottomMetrics()
		m.panelOpen = true
		for _, expanded := range []bool{false, true} {
			m.panelExpanded = expanded
			if root, panel := rootSafeBottom(m), m.panelSafeInset(); root != 0 || panel != m.safeBottom {
				t.Errorf("expanded %v: root inset %v, panel inset %v, want 0 and %v", expanded, root, panel, m.safeBottom)
			}
		}
	})
	t.Run("panel search", func(t *testing.T) {
		m := phoneBottomMetrics()
		m.panelOpen, m.panelSearch, m.keyboardHeight = true, true, 300
		if root, panel := rootSafeBottom(m), m.panelSafeInset(); root != 0 || panel != 0 {
			t.Errorf("root inset %v, panel inset %v, want none above the keyboard", root, panel)
		}
		if got, want := composerCardInset(m), core.Points(300+8+4+220); !near(got, want) {
			t.Errorf("composer inset = %v, want %v", got, want)
		}
	})
	t.Run("closing panel keeps its bottom bar still", func(t *testing.T) {
		m := phoneBottomMetrics()
		m.panelOpen, m.panelClosing = true, true
		if got := m.panelSafeInset(); got != m.safeBottom {
			t.Errorf("panel inset = %v, want %v", got, m.safeBottom)
		}
		if got, want := composerCardInset(m), 8+m.safeBottom; !near(got, want) {
			t.Errorf("composer inset = %v, want its idle %v", got, want)
		}
	})
}

// The panel is laid out expanded; the composer's margin takes the difference
// back, so the timeline above has the same height in both modes.
func TestChatBottomMetricsExpandingKeepsTimelineHeight(t *testing.T) {
	setTestUIScale(t, 1)
	m := phoneBottomMetrics()
	m.panelOpen = true
	for _, column := range []core.Points{0, 700, 400} {
		for _, expanded := range []bool{false, true} {
			m.panelExpanded = expanded
			taken := m.panelExpandedHeight(column) + m.mode().composerTopMargin(m.panelTravel(column))
			if want := m.panelCollapsedHeight(); !near(taken, want) {
				t.Errorf("column %v, expanded %v: panel takes %v from the timeline, want %v", column, expanded, taken, want)
			}
		}
	}
}

func TestChatBottomMetricsNarrowDesktop(t *testing.T) {
	setTestUIScale(t, 1)
	m := chatBottomMetrics{windowHeight: 720, usesEmojiPanel: true}
	if got := m.composerBottomPadding(); !near(got, 16) {
		t.Errorf("idle padding = %v, want 16", got)
	}
	m.panelOpen = true
	if got := m.mode(); got != bottomChromePanelCollapsed {
		t.Fatalf("mode = %d, want the collapsed panel", got)
	}
	if padding, floor := m.composerBottomPadding(), m.keyboardFloor(); padding != 0 || floor != 0 {
		t.Errorf("panel open: padding %v, keyboard floor %v, want 0 and 0", padding, floor)
	}
	m.panelOpen, m.keyboardHeight = false, 300
	if got := m.composerBottomPadding(); !near(got, 8) {
		t.Errorf("padding above an on-screen keyboard = %v, want 8", got)
	}
}

func TestChatBottomMetricsPanelHeights(t *testing.T) {
	setTestUIScale(t, 1)

	for _, tc := range []struct {
		name                        string
		window, last, current, want core.Points
	}{
		{"last keyboard", 844, 336, 0, 340},
		{"closing keyboard frame", 844, 336, 240, 340},
		{"taller live keyboard", 844, 336, 360, 364},
		{"first keyboard", 844, 0, 300, 304},
		{"opening frame of the first keyboard", 844, 0, 120, 844*0.38 + 34},
		{"no keyboard seen", 844, 0, 0, 844*0.38 + 34},
		{"tall window", 1200, 0, 0, 360 + 34},
		{"at most half the window", 600, 336, 0, 300},
		{"at least the search height", 390, 200, 0, 220},
		{"window size unknown", 0, 0, 0, 280 + 34},
	} {
		m := phoneBottomMetrics()
		m.windowHeight, m.lastKeyboardHeight, m.keyboardHeight = tc.window, tc.last, tc.current
		if got := m.panelCollapsedHeight(); !near(got, tc.want) {
			t.Errorf("collapsed, %s: %v, want %v", tc.name, got, tc.want)
		}
	}

	for _, tc := range []struct {
		name                 string
		window, column, want core.Points
	}{
		{"column not laid out", 844, 0, 844 - 47 - 52 - 128},
		{"measured column", 844, 700, 700 - 128},
		{"window fraction", 844, 800, 844 * 0.78},
		{"never below collapsed", 844, 400, 340},
		{"window size unknown", 0, 0, 340},
	} {
		m := phoneBottomMetrics()
		m.windowHeight = tc.window
		if got := m.panelExpandedHeight(tc.column); !near(got, tc.want) {
			t.Errorf("expanded, %s: %v, want %v", tc.name, got, tc.want)
		}
	}

	for _, tc := range []struct {
		name         string
		expanded     bool
		column, want core.Points
	}{
		{"from collapsed", false, 700, 220},
		{"from expanded", true, 700, 700 - 300 - 128},
		{"from expanded, column not laid out", true, 0, 844 - 47 - 52 - 300 - 128},
		{"from expanded, short column", true, 400, 220},
	} {
		m := phoneBottomMetrics()
		m.panelOpen, m.panelSearch, m.keyboardHeight = true, true, 300
		m.panelExpanded = tc.expanded
		if got := m.panelSearchHeight(tc.column); !near(got, tc.want) {
			t.Errorf("search %s: %v, want %v", tc.name, got, tc.want)
		}
	}
}
