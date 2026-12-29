// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"crychic/internal/state"
)

func assertPaneInert(t *testing.T, app *nsgotest.App, selector string) {
	t.Helper()
	v := app.FindMounted(selector)
	if v.Focused || !v.Props.NoFocus || !v.Props.ElementsHidden || v.Props.PointerEvents != core.PointerEventsNone {
		t.Fatalf("%s: focused=%v noFocus=%v elementsHidden=%v pointerEvents=%v", selector,
			v.Focused, v.Props.NoFocus, v.Props.ElementsHidden, v.Props.PointerEvents)
	}
}

func TestNavigationPaneInert(t *testing.T) {
	for _, mode := range []string{"stack", "overlay"} {
		t.Run(mode, func(t *testing.T) {
			var a App
			var pushed *core.Signal[bool]
			type pane struct {
				name, key     string
				ref           core.Ref
				presses, keys int
			}
			base := &pane{name: "base", key: "f3"}
			page := &pane{name: "page", key: "f4"}
			button := func(p *pane) core.Node {
				return core.Func(func(cx *core.Scope) core.Node {
					cx.OnKey(p.key, func() { p.keys++ })
					return core.View{
						TestID:  p.name,
						Ref:     &p.ref,
						Style:   core.Style{Width: core.Pct(100), Height: core.Pct(100)},
						OnPress: func(core.PressEvent) { p.presses++ },
					}
				})
			}
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				pushed = core.NewSignal(cx, true)
				if mode == "overlay" {
					return a.pushPopOverlay(cx, pushed.Get, button(base), func(*core.Scope) core.Node {
						return button(page)
					}, pushPopBack{})
				}
				return a.pushPopStack(cx, pushed.Get, button(base), button(page), pushPopBack{})
			}, nsgotest.ManualFrames(), nsgotest.Environment(core.Environment{OS: core.OSLinux, Idiom: core.IdiomDesktop}))

			check := func(active, inactive *pane) {
				t.Helper()
				app.Settle()
				assertPaneInert(t, app, "id:"+inactive.name)
				active.presses, active.keys = 0, 0
				inactive.presses, inactive.keys = 0, 0
				app.PressAt("id:"+active.name, core.Point{X: 20, Y: 20})
				active.ref.Focus()
				app.Settle()
				inactive.ref.Focus()
				app.Settle()
				app.Key(inactive.key)
				app.Key(active.key)
				if !app.Find("id:"+active.name).Focused || app.FindMounted("id:"+inactive.name).Focused {
					t.Fatalf("focus did not stay on %s", active.name)
				}
				if active.presses != 1 || active.keys != 1 || inactive.presses != 0 || inactive.keys != 0 {
					t.Fatalf("presses/keys: %s = %d/%d, %s = %d/%d", active.name, active.presses, active.keys, inactive.name, inactive.presses, inactive.keys)
				}
			}
			check(page, base)
			pushed.Set(false)
			check(base, page)
			// Reverse the pop while the exiting page is still mounted.
			pushed.Set(true)
			check(page, base)
		})
	}
}

func TestInviteMakesRoomPaneInert(t *testing.T) {
	const inviteID = "!invited:example.org"
	a, _, app := newInviteTestApp(t, 1100, 700, func(s *state.Store) {
		s.Rooms["!joined:example.org"] = &state.Room{ID: "!joined:example.org", Name: "General"}
		s.Invites[inviteID] = state.Invite{RoomID: inviteID, Name: "Book Club", Abbr: "B"}
	})
	app.Press(composerEditorTextbox)
	field := app.Find(composerEditorTextbox)
	if !field.Focused {
		t.Fatal("press did not focus the room composer")
	}
	a.selectInvite(inviteID)
	app.Settle()
	app.Find("id:invite-title")
	a.composer.focusEditor()
	app.Settle()
	app.Key("x")
	assertPaneInert(t, app, composerEditorTextbox)
	if app.Exists(composerEditorTextbox) || !field.Input.Disabled {
		t.Fatal("covered composer should be hidden and disabled")
	}
	if got := a.composer.text.Get(); got != "" {
		t.Fatalf("covered composer accepted input: %q", got)
	}

	app.Press("id:room-sidebar-list >> text:General")
	app.Press(composerEditorTextbox)
	app.Key("y")
	if editor := app.Find(composerEditorTextbox); editor.ID != field.ID || !editor.Focused || a.composer.text.Get() != "y" {
		t.Fatal("returning to the room did not restore composer interaction")
	}
}
