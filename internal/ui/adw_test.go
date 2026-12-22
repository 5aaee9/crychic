// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"

	"maunium.net/go/mautrix/id"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"crychic/internal/config"
	"crychic/internal/state"
	"crychic/internal/theme"
)

func TestRoomPillLeftRoomAndRemoval(t *testing.T) {
	const rid = "!old:example.org"
	st := state.NewStore()
	st.LeftRooms[rid] = &state.LeftRoom{Room: state.Room{ID: rid, Name: "Archive"}}
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	var opened id.RoomID
	a.onSelectRoom = func(room id.RoomID) { opened = room }
	removed := 0
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return a.adwRoomPill(cx, adwRoomPillOptions{Target: func() string { return rid }, OnRemove: func() { removed++ }, TestID: "room"})
	}, nsgotest.Size(320, 120))
	app.Press("label:Remove Archive")
	if removed != 1 || opened != "" {
		t.Fatalf("remove: removed=%d opened=%q", removed, opened)
	}
	app.Press("id:room")
	if removed != 1 || opened != rid {
		t.Fatalf("open: removed=%d opened=%q", removed, opened)
	}
}

func TestAdwButtonsFaceFillsBounds(t *testing.T) {
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), state.NewStore())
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

func TestPasswordRevealKeepsTheField(t *testing.T) {
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), state.NewStore())
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		a.shownRoles = core.NewMemo(cx, func() theme.Roles { return theme.Roles{} })
		a.modalState = newModalState(cx)
		return core.View{TestID: "row", Children: []core.Node{
			a.adwEntryRowFunc(cx, func() string { return "Password" }, nil, core.NewSignal(cx, ""), true, func() {}),
		}}
	}, nsgotest.Size(400, 120))
	app.Type("role:textbox", "secret")
	field := app.Find("role:textbox")
	id := field.ID
	if !field.Input.Masked || !field.Focused {
		t.Fatalf("masked=%v focused=%v before revealing, want both", field.Input.Masked, field.Focused)
	}

	row := app.Find("id:row").Frame.Size
	app.PressAt("id:row", core.Point{X: row.Width - 28, Y: row.Height / 2})
	app.Settle()
	field = app.Find("role:textbox")
	if field.Input.Masked || field.Text != "secret" {
		t.Fatalf("masked=%v text=%q after revealing", field.Input.Masked, field.Text)
	}
	if field.ID != id {
		t.Fatal("revealing the password made the field again")
	}
}
