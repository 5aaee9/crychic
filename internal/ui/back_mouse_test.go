// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// mouseListenerInDialog reports whether the view that hears mouse buttons
// over selector on a desktop is inside a dialog. nsgotest hands a
// press to views behind the frontmost one, but desktops stop at the frontmost
// view under the pointer and give the press to the innermost view on its way
// out that hears mouse buttons, or to none.
func mouseListenerInDialog(t *testing.T, app *nsgotest.App, selector string) bool {
	t.Helper()
	probe := nsgotest.Start(t, func(*core.Scope) core.Node {
		return core.View{
			TestID:      "probe",
			OnMouseDown: func(core.MouseButtonEvent) {},
			Style:       core.Style{Width: core.Pt(10), Height: core.Pt(10)},
		}
	})
	probe.Advance(0)
	hears := probe.Find("id:probe").Events
	for v := app.Find(selector); v != nil; v = v.Parent {
		if v.Events&hears == 0 {
			continue
		}
		for p := v; p != nil; p = p.Parent {
			if p.Props.Role == core.RoleDialog {
				return true
			}
		}
		return false
	}
	return false
}

// clickMouseBack presses the mouse's back button over selector, releasing
// it there when the view is still shown.
func clickMouseBack(app *nsgotest.App, selector string) {
	app.MouseDown(selector, core.MouseButtonBack)
	app.Advance(0)
	if len(app.Query(selector)) > 0 {
		app.MouseUp(selector, core.MouseButtonBack)
		app.Advance(0)
	}
}

func TestMouseBackButtonLeavesRoom(t *testing.T) {
	a, app, _, rid, _ := newJumpBackTestApp(t, 20, 900, 600, nil)

	// Other buttons stay where they were.
	app.MouseDown("text:Message number 19", core.MouseButtonForward)
	app.MouseUp("text:Message number 19", core.MouseButtonForward)
	app.Advance(0)
	if a.selectedRoom.Get() != rid {
		t.Fatalf("forward button left the room")
	}

	clickMouseBack(app, "text:Message number 19")
	if got := a.selectedRoom.Get(); got != "" {
		t.Fatalf("back button over a message should leave the room, still in %q", got)
	}

	// Over the room list too, outside any view that hears mouse buttons.
	a.selectRoom(rid)
	app.Advance(0)
	app.Advance(0)
	clickMouseBack(app, "id:room-sidebar-list >> text:General")
	if got := a.selectedRoom.Get(); got != "" {
		t.Fatalf("back button over the room list should leave the room, still in %q", got)
	}
}

func TestMouseBackButtonClosesThreadPage(t *testing.T) {
	a, app, _, rid, msgs := newJumpBackTestApp(t, 20, 500, 600, nil)
	a.mobilePane.Set("chat")
	app.Advance(0)
	a.openThread(rid, msgs[5].EventID)
	app.Advance(0)
	if !a.threadPageOpen() {
		t.Fatal("expected the thread page open")
	}

	clickMouseBack(app, "text:Message number 5")
	if a.threadPageOpen() {
		t.Fatal("back button should close the thread page")
	}
	if a.selectedRoom.Get() != rid {
		t.Fatal("closing the thread page should stay in the room")
	}
}

func TestMouseBackButtonClosesDialogBeforeRoom(t *testing.T) {
	a, app, _, rid, _ := newJumpBackTestApp(t, 20, 900, 600, nil)

	a.openSettingsTab("development")
	app.Advance(0)
	row := "text:Show Inspect Source in right-click menu"
	if !mouseListenerInDialog(t, app, row) {
		t.Fatal("the dialog should hear the mouse's buttons itself")
	}
	clickMouseBack(app, row)
	if a.settingsOpen.Get() {
		t.Fatal("back button over a dialog should close it")
	}
	if a.selectedRoom.Get() != rid {
		t.Fatal("closing a dialog should stay in the room")
	}

	// The dialog's close button hears mouse buttons itself.
	a.openSettingsTab("development")
	app.Advance(0)
	app.Find(row)
	clickMouseBack(app, "role:dialog >> label:Close")
	if a.settingsOpen.Get() {
		t.Fatal("back button over the close button should close the dialog")
	}
	if a.selectedRoom.Get() != rid {
		t.Fatal("closing a dialog from its close button should stay in the room")
	}
}

func TestMouseBackButtonClosesMenuBeforeRoom(t *testing.T) {
	a, app, _, rid, _ := newJumpBackTestApp(t, 20, 900, 600, nil)

	app.RightClick("text:Message number 19")
	app.Advance(0)
	item := "label:More"
	app.Find(item)
	clickMouseBack(app, item)
	if len(app.Query(item)) != 0 {
		t.Fatal("back button over a menu should close it")
	}
	if a.selectedRoom.Get() != rid {
		t.Fatal("closing a menu should stay in the room")
	}
}
