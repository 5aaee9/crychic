// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"

	"maunium.net/go/mautrix/id"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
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

func TestAdwStandaloneColors(t *testing.T) {
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		a := &App{rootCx: cx}
		roles := uiRoles(cx)
		button := a.adwIconButtonFunc(cx, lucide.Copy, nil, nil, nil)
		row := a.adwContextMenuSplitRow(cx, lucide.Copy, nil, false, nil, lucide.Plus, nil, false, nil).(core.View)
		secondary := row.Children[2].(base.MenuItem).Children[0].(core.Icon)
		sw := a.adwSwitch(cx, nil, nil, nil, nil).(base.Switch)
		check := func(name string, color, want core.Color) {
			t.Helper()
			if got := cx.ResolveColor(color); got != want {
				t.Errorf("%s = %#x, want %#x", name, got, want)
			}
		}
		check("idle button icon", button.Style.Color, roles.TextSecondary)
		check("secondary action icon", secondary.Style.Color, roles.TextSecondary)
		check("popup shadow", a.adwMenuPopupStyle().Shadows[0].Color, roles.Shadow)
		check("switch thumb shadow", sw.ThumbStyleFunc().Shadows[0].Color, roles.Shadow)
		return core.Group{button, row, sw}
	})
}

func TestAdwToolbarKeyboardFocus(t *testing.T) {
	for _, os := range []core.OS{core.OSLinux, core.OSWindows} {
		t.Run(string(os), func(t *testing.T) {
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				a := &App{rootCx: cx}
				copyButton := a.adwIconButtonFunc(cx, lucide.Copy, func() string { return "Copy" }, nil, func() {})
				return core.Group{
					copyButton,
					a.dropdown(cx, dropdownMenu{
						testID: "options", label: func() string { return "Options" },
						trigger: a.adwIconButtonFunc(cx, lucide.Settings, nil, nil, nil),
						items:   []dropdownItem{{label: func() string { return "Open" }, onSelect: func() {}}},
					}),
					a.adwCloseButton(cx, func() {}),
				}
			}, desktopEnv(os))
			check := func(selector string, visible bool) {
				t.Helper()
				if w := app.Find(selector).Style.Outline.Width; (w > 0) != visible {
					t.Fatalf("%s: focus ring width %v, want visible=%v", selector, w, visible)
				}
			}
			app.Focus("label:Copy")
			check("label:Copy", true)
			app.Key("tab")
			check("label:Copy", false)
			check("id:options", true)
			app.Key("enter")
			if os == core.OSWindows {
				app.ClosePopup()
			} else {
				app.Key("escape")
			}
			app.Settle()
			check("id:options", true)
			app.Key("tab")
			check("label:Close", true)
			app.Press("label:Copy")
			check("label:Copy", false)
		})
	}
}

func TestAdwCloseButtonNeutral(t *testing.T) {
	var roles theme.Roles
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		roles = uiRoles(cx)
		a := &App{rootCx: cx}
		return a.adwCloseButton(cx, func() {})
	}, nsgotest.Environment(core.Environment{OS: core.OSLinux, Locale: "en-US"}))
	const closeButton = "label:Close"
	check := func(want core.Color) {
		t.Helper()
		app.Advance(motionMicro)
		if got := app.Find(closeButton).Style.Background; got != want {
			t.Fatalf("close background = %#x, want %#x", got, want)
		}
	}
	check(roles.Fill)
	app.Hover(closeButton)
	check(roles.Hover)
	app.PressDown(closeButton)
	check(roles.Active)
	app.PressUp(closeButton)
}

func TestAdwColorsFollowInstalledTheme(t *testing.T) {
	cx := core.NewRoot(core.RootOptions{})
	defer cx.Dispose()
	a := &App{rootCx: cx}
	roles := uiRoles(cx)
	cx.SetTheme(theme.Theme(roles, roles))
	button := a.adwIconButtonFunc(cx, lucide.Copy, nil, nil, nil)
	popup := a.adwMenuPopupStyle()

	roles.TextSecondary, roles.Shadow = core.RGB(0x123456), core.Transparent
	cx.SetTheme(theme.Theme(roles, roles))
	if got := cx.ResolveColor(button.Style.Color); got != roles.TextSecondary {
		t.Errorf("icon after theme change = %#x, want %#x", got, roles.TextSecondary)
	}
	if got := cx.ResolveColor(popup.Shadows[0].Color); got != roles.Shadow {
		t.Errorf("shadow after theme change = %#x, want %#x", got, roles.Shadow)
	}
}

func TestThreadFilterToggleGroupFitsDefaultSidebar(t *testing.T) {
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), state.NewStore())
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		a.selectedRoom = core.NewSignal(cx, id.RoomID("!room:example.org"))
		return a.threadsPaneBody(cx)
	}, nsgotest.Size(640, 480), nsgotest.Environment(core.Environment{Locale: "en-US"}))

	const mine = `role:radio >> text:"My Threads"`
	natural := app.Find(mine).Frame.Size.Width
	app.Resize(defaultRightSidebarW, 480)
	label := app.Find(mine)
	if width := label.Frame.Size.Width; width+1 < natural {
		t.Fatalf("My Threads width = %v, want natural width %v", width, natural)
	}
	segment := label.Parent.Frame
	if all := app.Find("role:radio All").Frame; segment.Size.Width <= all.Size.Width {
		t.Fatalf("My Threads segment = %v, want wider than All %v", segment, all)
	}
	app.Press(mine)
	app.Settle()
	if got := app.Find(mine).Parent.Frame; got != segment {
		t.Fatalf("My Threads segment moved on selection: %v -> %v", segment, got)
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
