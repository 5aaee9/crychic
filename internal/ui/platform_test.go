// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestIsMobilePlatform(t *testing.T) {
	if isMobilePlatform(nil) {
		t.Error("no scope counts as mobile")
	}
	for os, want := range map[core.OS]bool{
		core.OSAndroid: true,
		core.OSIOS:     true,
		core.OSLinux:   false,
		core.OSMacOS:   false,
		core.OSWindows: false,
	} {
		var got bool
		nsgotest.Start(t, func(cx *core.Scope) core.Node {
			got = isMobilePlatform(cx)
			return core.View{}
		}, nsgotest.Environment(core.Environment{OS: os}))
		if got != want {
			t.Errorf("isMobilePlatform on %s = %v, want %v", os, got, want)
		}
	}
}

func TestTimelineScrollBehaviorByOS(t *testing.T) {
	cases := []struct {
		os   core.OS
		want core.KeyboardDismissMode
	}{
		{core.OSIOS, core.KeyboardDismissInteractive},
		{core.OSAndroid, core.KeyboardDismissOnDrag},
		{core.OSLinux, core.KeyboardDismissOnDrag},
	}
	for _, tc := range cases {
		var got core.ScrollBehavior
		nsgotest.Start(t, func(cx *core.Scope) core.Node {
			got = timelineScrollBehavior(cx)
			return core.View{}
		}, nsgotest.Environment(core.Environment{OS: tc.os}))
		if got.KeyboardDismissMode != tc.want || got.KeyboardShouldPersistTaps != core.KeyboardTapsHandled {
			t.Errorf("timelineScrollBehavior(%s) = %+v, want dismiss=%v persist=%v", tc.os, got, tc.want, core.KeyboardTapsHandled)
		}
	}
}

func TestTouchHitSlop(t *testing.T) {
	resetUIScale(t)
	var desktopSlop, iosSlop, iosRowSlop core.Edges
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		desktopSlop = touchHitSlop(cx, 32)
		return core.View{}
	}, nsgotest.Environment(core.Environment{OS: core.OSLinux, Idiom: core.IdiomDesktop}))
	if desktopSlop != (core.Edges{}) {
		t.Fatalf("desktop hit slop = %+v, want zero", desktopSlop)
	}

	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		iosSlop = touchHitSlop(cx, 32)
		iosRowSlop = rowTouchHitSlop(cx, 32, 4)
		return core.View{}
	}, nsgotest.Environment(core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone}))
	if iosSlop != core.All(6) {
		t.Fatalf("ios 32pt hit slop at 1x = %+v, want all 6", iosSlop)
	}
	if iosRowSlop != edgesXY(2, 6) {
		t.Fatalf("ios 32pt row hit slop (gap 4) = %+v, want {2,6}", iosRowSlop)
	}
}
