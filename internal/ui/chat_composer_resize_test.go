// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
)

// chatBottomGap is how far the viewport's bottom edge sits above the end of
// the timeline.
func chatBottomGap(a *App) core.Points {
	y, contentH, vpH := a.chatView.Metrics()
	return contentH - vpH - y
}

func TestComposerResizePushesScrolledTimeline(t *testing.T) {
	a, app, _, _, _ := newJumpBackTestApp(t, 80, 900, 600, nil)
	_, contentH, vpH := a.chatView.Metrics()
	app.ScrollTo("id:chat-timeline-scroll", core.Point{Y: contentH - vpH - vpH/2})
	app.Advance(0)
	if a.chatView.IsFollowingBottom() {
		t.Fatal("expected free scrolling half a screen above the bottom")
	}
	y0, _, vpH0 := a.chatView.Metrics()
	gap0 := chatBottomGap(a)

	app.Type("text:Message General", "one\ntwo\nthree\nfour")
	app.Settle()
	y1, _, vpH1 := a.chatView.Metrics()
	if vpH1 >= vpH0 {
		t.Fatalf("composer did not grow: viewport %v -> %v", vpH0, vpH1)
	}
	if gap := chatBottomGap(a); gap != gap0 || y1 != y0+vpH0-vpH1 {
		t.Fatalf("growing composer: gap %v -> %v, scrollY %v -> %v", gap0, gap, y0, y1)
	}

	app.Clear("text:one\ntwo\nthree\nfour")
	app.Settle()
	y2, _, vpH2 := a.chatView.Metrics()
	if vpH2 != vpH0 {
		t.Fatalf("composer did not shrink back: viewport %v -> %v", vpH0, vpH2)
	}
	if gap := chatBottomGap(a); gap != gap0 || y2 != y0 {
		t.Fatalf("shrinking composer: gap %v -> %v, scrollY %v -> %v", gap0, gap, y0, y2)
	}
}

func TestComposerResizeKeepsBottomWhileFollowing(t *testing.T) {
	a, app, _, _, _ := newJumpBackTestApp(t, 80, 900, 600, nil)
	if !a.chatView.IsFollowingBottom() || chatBottomGap(a) != 0 {
		t.Fatalf("expected to rest at the bottom, gap %v", chatBottomGap(a))
	}
	app.Type("text:Message General", "one\ntwo\nthree\nfour")
	app.Settle()
	if gap := chatBottomGap(a); gap != 0 {
		t.Fatalf("growing composer left the bottom: gap %v", gap)
	}
}

func TestWindowResizeKeepsTopOfScrolledTimeline(t *testing.T) {
	a, app, _, _, _ := newJumpBackTestApp(t, 80, 900, 600, nil)
	_, contentH, vpH := a.chatView.Metrics()
	app.ScrollTo("id:chat-timeline-scroll", core.Point{Y: contentH - vpH - vpH/2})
	app.Advance(0)
	y0, _, vpH0 := a.chatView.Metrics()

	app.Resize(900, 540)
	app.Settle()
	y1, _, vpH1 := a.chatView.Metrics()
	if vpH1 >= vpH0 || y1 != y0 {
		t.Fatalf("window resize: viewport %v -> %v, scrollY %v -> %v", vpH0, vpH1, y0, y1)
	}
}
