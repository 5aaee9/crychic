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
	return chatBottomMetrics{windowHeight: 844, safeTop: 47, safeBottom: 34, lastKeyboardHeight: 336}
}

func TestEmojiPanelPeekHeight(t *testing.T) {
	setTestUIScale(t, 1)
	for _, tc := range []struct {
		name                        string
		window, last, current, want core.Points
	}{
		{"last keyboard", 844, 336, 0, 336},
		{"closing keyboard frame", 844, 336, 240, 336},
		{"taller live keyboard", 844, 336, 360, 360},
		{"first keyboard", 844, 0, 300, 300},
		{"opening frame of the first keyboard", 844, 0, 120, 844*0.38 + 34},
		{"no keyboard seen", 844, 0, 0, 844*0.38 + 34},
		{"tall window", 1200, 0, 0, 360 + 34},
		{"at most half the window", 600, 336, 0, 300},
		{"at least the search height", 390, 200, 0, 220},
		{"window size unknown", 0, 0, 0, 280 + 34},
	} {
		m := phoneBottomMetrics()
		m.windowHeight, m.lastKeyboardHeight, m.keyboardHeight = tc.window, tc.last, tc.current
		if got := m.panelPeekHeight(); !near(got, tc.want) {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestEmojiPanelFullHeight(t *testing.T) {
	setTestUIScale(t, 1)
	for _, tc := range []struct {
		name                 string
		window, column, want core.Points
	}{
		{"column not laid out", 844, 0, 844 - 47 - 52 - 128},
		{"measured column", 844, 700, 700 - 128},
		{"window fraction", 844, 800, 844 * 0.78},
		{"never below the peek", 844, 400, 336},
		{"window size unknown", 0, 0, 336},
	} {
		m := phoneBottomMetrics()
		m.windowHeight, m.columnHeight = tc.window, tc.column
		if got := m.panelFullHeight(); !near(got, tc.want) {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestEmojiPanelSearchHeight(t *testing.T) {
	setTestUIScale(t, 1)
	for _, tc := range []struct {
		name         string
		expanded     bool
		column, want core.Points
	}{
		{"from the peek", false, 700, 220},
		{"from expanded", true, 700, 700 - 300 - 128},
		{"from expanded, column not laid out", true, 0, 844 - 47 - 52 - 300 - 128},
		{"from expanded, short column", true, 400, 220},
	} {
		m := phoneBottomMetrics()
		m.keyboardHeight, m.columnHeight = 300, tc.column
		if got := m.panelSearchHeight(tc.expanded); !near(got, tc.want) {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}
