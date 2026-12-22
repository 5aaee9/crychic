// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"math"

	"github.com/nsgo-dev/nsgo/core"
)

// layoutMode classifies the window width into four adaptive tiers:
//
//   - layoutMobile: the room header fits at most one tool alongside the
//     overflow menu; single-pane room list/chat navigation and full-window
//     opt-in dialogs.
//   - layoutNarrow: wider than mobile, still single-pane room list/chat
//     navigation; dialogs stay centered cards.
//   - layoutHalf: room list and conversation show side-by-side; right sidebar
//     content opens in a popup (or replaces chat for threads).
//   - layoutFull: room list, conversation, and inline right sidebar all fit.
type layoutMode uint8

const (
	layoutMobile layoutMode = iota
	layoutNarrow
	layoutHalf
	layoutFull
)

func (m layoutMode) String() string {
	switch m {
	case layoutMobile:
		return "mobile"
	case layoutNarrow:
		return "narrow"
	case layoutHalf:
		return "half"
	case layoutFull:
		return "full"
	default:
		return "unknown"
	}
}

func (m layoutMode) isMobile() bool { return m == layoutMobile }

// isSinglePane reports whether only the room list or the conversation can be
// shown at once (mobile and narrow modes).
func (m layoutMode) isSinglePane() bool { return m <= layoutNarrow }

// allowsRightPane reports whether the inline right sidebar fits alongside the
// room list and conversation (full mode).
func (m layoutMode) allowsRightPane() bool { return m == layoutFull }

// singlePane identifies which pane is visible in single-pane layout modes
// (layoutMobile and layoutNarrow).
type singlePane string

const (
	paneRooms singlePane = "rooms"
	paneChat  singlePane = "chat"
)

const (
	// narrowLayoutMaxWidth is the smallest unscaled window width that fits the
	// room list and conversation side-by-side (layoutHalf).
	narrowLayoutMaxWidth core.Points = 720
	// halfLayoutMaxWidth is the smallest unscaled window width that fits the
	// inline right sidebar alongside the room list and conversation (layoutFull).
	halfLayoutMaxWidth core.Points = 1080
)

// mobileLayoutThreshold returns the smallest scaled window width at which the
// single-pane room header fits two toolbar tools alongside the overflow button.
// Below this width, at most one tool fits and the window is in layoutMobile.
func mobileLayoutThreshold() core.Points {
	byShare := (headerSinglePaneChrome - headerActionGap + 3*headerActionPitch) / (1 - headerTitleShare)
	byMinTitle := headerSinglePaneChrome + headerTitleMinW - headerActionGap + 3*headerActionPitch
	return core.Points(math.Ceil(float64(uiPt(max(byShare, byMinTitle)))))
}

func layoutModeForWidth(w core.Points) layoutMode {
	if w <= 0 {
		return layoutFull
	}
	switch {
	case w < mobileLayoutThreshold():
		return layoutMobile
	case w < uiPt(narrowLayoutMaxWidth):
		return layoutNarrow
	case w < uiPt(halfLayoutMaxWidth):
		return layoutHalf
	default:
		return layoutFull
	}
}

func (a *App) logicalWidth() float32 {
	if a.rawWidth == nil {
		return 0
	}
	w := a.rawWidth.Get()
	if w <= 0 {
		return 0
	}
	return w
}

func (a *App) layoutMode() layoutMode {
	return layoutModeForWidth(core.Points(a.logicalWidth()))
}

func (a *App) isMobileLayout() bool { return a.layoutMode().isMobile() }

func (a *App) isSinglePane() bool { return a.layoutMode().isSinglePane() }

func (a *App) allowsRightPane() bool { return a.layoutMode().allowsRightPane() }
