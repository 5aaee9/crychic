// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"

	"crychic/internal/state"
	"crychic/internal/theme"
)

func TestDisguisedLinkHidesPreviewAndTakesALine(t *testing.T) {
	preview := &state.LinkPreview{URL: "https://bank.com"}
	honest := &state.Message{Body: "see", FormattedBody: `<a href="https://bank.com/login">bank.com/login</a>`, LinkPreview: preview}
	disguised := &state.Message{Body: "see", FormattedBody: `<a href="https://evil.example">bank.com</a>`, LinkPreview: preview}
	both := &state.Message{Body: "see", FormattedBody: `<a href="https://evil.example">bank.com</a><img src="https://t.example/p.gif">`}

	if linkPreviewOf(honest) != preview || cautionsHeight(honest, 1) != 0 {
		t.Error("an honest link loses its preview or gains a caution")
	}
	if linkPreviewOf(disguised) != nil {
		t.Error("a disguised link keeps its preview")
	}
	if got, want := cautionsHeight(disguised, 1), cautionLineHeight+cautionGap; got != want {
		t.Errorf("one caution takes %v, want %v", got, want)
	}
	if got, want := cautionsHeight(both, 1), 2*cautionLineHeight+cautionGap; got != want {
		t.Errorf("two cautions take %v, want %v", got, want)
	}
}

func TestCautionYellowReadsInEitherTheme(t *testing.T) {
	// Catppuccin's yellow and base, which is the view's background.
	mochaYellow, mochaBase := core.RGB(0xf9e2af), core.RGB(0x1e1e2e)
	latteYellow, latteBase := core.RGB(0xdf8e1d), core.RGB(0xeff1f5)
	if got := theme.Readable(mochaYellow, mochaBase, cautionContrast); got != mochaYellow {
		t.Errorf("Mocha's yellow changed to %08x", got)
	}
	got := theme.Readable(latteYellow, latteBase, cautionContrast)
	if r := theme.Contrast(got, latteBase); r < cautionContrast {
		t.Errorf("Latte's caution %08x contrasts %.2f, want at least %v", got, r, cautionContrast)
	}
	if theme.Luminance(got) >= theme.Luminance(latteYellow) {
		t.Errorf("Latte's caution %08x is not darker than its yellow", got)
	}
}
