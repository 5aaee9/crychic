// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"crychic/internal/config"
	"crychic/internal/state"
)

func TestAdwButtonsFaceFillsBounds(t *testing.T) {
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), state.NewStore())
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return core.View{
			Style: core.Style{Direction: core.Column, AlignItems: core.AlignStart, Gap: 12},
			Children: []core.Node{
				core.View{
					Style: core.Style{Direction: core.Row, Gap: 8},
					Children: []core.Node{
						withTestID(a.adwCompactButton(cx, func() string { return "Mention" }, adwButtonRegular, func() {}), "compact-a"),
						withTestID(a.adwCompactButton(cx, func() string { return "Direct Message" }, adwButtonSuggested, func() {}), "compact-b"),
					},
				},
				withTestID(a.adwPillButton(cx, func() string { return "Accept" }, adwButtonSuggested, func() {}), "pill"),
			},
		}
	}, nsgotest.Size(480, 200))

	for _, id := range []string{"id:compact-a", "id:compact-b", "id:pill"} {
		btn := app.Find(id)
		if len(btn.Children) != 1 {
			t.Fatalf("%s children = %d, want 1 face", id, len(btn.Children))
		}
		face := btn.Children[0]
		if face.Frame.Origin.X != 0 || face.Frame.Origin.Y != 0 || face.Frame.Size != btn.Frame.Size {
			t.Fatalf("%s face = %+v, want origin (0,0) and size %+v", id, face.Frame, btn.Frame.Size)
		}
	}
	aBtn := app.Find("id:compact-a")
	bBtn := app.Find("id:compact-b")
	if gap := bBtn.Frame.Origin.X - (aBtn.Frame.Origin.X + aBtn.Frame.Size.Width); gap != 8 {
		t.Fatalf("gap between compact buttons = %v, want 8", gap)
	}
}
