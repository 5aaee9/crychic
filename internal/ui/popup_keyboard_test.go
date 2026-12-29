// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// popupCard returns the vertical extent of the open card dialog.
func popupCard(app *nsgotest.App) (top, bottom core.Points) {
	f := app.Find("role:dialog >> role:dialog").WindowFrame()
	return f.Origin.Y, f.Origin.Y + f.Size.Height
}

func TestPopupCardClearsKeyboard(t *testing.T) {
	const height, statusBar, keyboard = 874, 62, 336
	for _, os := range []core.OS{core.OSIOS, core.OSAndroid} {
		t.Run(string(os), func(t *testing.T) {
			env := core.Environment{OS: os, Idiom: core.IdiomPhone, Locale: "en-US", SafeArea: core.Edges{Top: statusBar, Bottom: 34}}
			a, app := newMobileFullScreenTestApp(t, env, 402, height, nil)
			a.openPassphraseVaultDialog(passphraseActionEnable)
			settleMobileFullScreenDialog(t, app)
			restTop, restBottom := popupCard(app)

			app.Type("id:passphrase-new >> role:textbox", "tea time")
			env.KeyboardHeight = keyboard
			app.SetEnvironment(env)
			settleMobileFullScreenDialog(t, app)
			top, bottom := popupCard(app)
			if top < statusBar || bottom > height-keyboard {
				t.Fatalf("card with keyboard = %v..%v, want between the status bar at %v and the keyboard at %v", top, bottom, statusBar, height-keyboard)
			}
			if got, want := bottom-top, restBottom-restTop; got != want {
				t.Fatalf("card height with keyboard = %v, want %v as there is room for it", got, want)
			}
			if above, below := top-statusBar, height-keyboard-bottom; math.Abs(float64(above-below)) > 1 {
				t.Fatalf("card with keyboard leaves %v above and %v below, want it centered", above, below)
			}
			if in := app.Find("id:passphrase-new >> role:textbox"); !in.Focused || in.Text != "tea time" {
				t.Fatalf("input with keyboard: focused=%v text=%q", in.Focused, in.Text)
			}

			env.KeyboardHeight = 0
			app.SetEnvironment(env)
			settleMobileFullScreenDialog(t, app)
			if top, bottom := popupCard(app); top != restTop || bottom != restBottom {
				t.Fatalf("card after keyboard = %v..%v, want %v..%v again", top, bottom, restTop, restBottom)
			}
		})
	}
}

func TestPopupCardScrollsWhenKeyboardLeavesTooLittleRoom(t *testing.T) {
	const height, statusBar, keyboard = 667, 20, 304
	env := core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone, Locale: "en-US", SafeArea: core.Edges{Top: statusBar}, KeyboardHeight: keyboard}
	a, app := newMobileFullScreenTestApp(t, env, 375, height, nil)
	a.openPassphraseVaultDialog(passphraseActionChange)
	settleMobileFullScreenDialog(t, app)

	top, bottom := popupCard(app)
	if top < statusBar || bottom > height-keyboard {
		t.Fatalf("card = %v..%v, want between the status bar at %v and the keyboard at %v", top, bottom, statusBar, height-keyboard)
	}
	submit := app.Find("id:passphrase-submit").WindowFrame()
	if submit.Origin.Y+submit.Size.Height > bottom {
		t.Fatalf("submit button = %+v, want inside the card ending at %v", submit, bottom)
	}
	for _, id := range []string{"id:passphrase-confirm", "id:passphrase-current"} {
		app.ScrollIntoView(id)
		app.Settle()
		row := app.Find(id).WindowFrame()
		if row.Origin.Y < top || row.Origin.Y+row.Size.Height > submit.Origin.Y {
			t.Fatalf("%s scrolled into view = %+v, want between the card's top at %v and its buttons at %v", id, row, top, submit.Origin.Y)
		}
	}
}

func TestPopupCardOnTabletClearsKeyboard(t *testing.T) {
	const height, statusBar, keyboard = 820, 24, 420
	env := core.Environment{OS: core.OSIOS, Idiom: core.IdiomTablet, Locale: "en-US", SafeArea: core.Edges{Top: statusBar, Bottom: 20}}
	a, app := newMobileFullScreenTestApp(t, env, 1180, height, nil)
	a.openCreateRoom(createRoomTarget{})
	settleMobileFullScreenDialog(t, app)

	env.KeyboardHeight = keyboard
	app.SetEnvironment(env)
	settleMobileFullScreenDialog(t, app)
	if top, bottom := popupCard(app); top < statusBar || bottom > height-keyboard {
		t.Fatalf("card = %v..%v, want between the status bar at %v and the keyboard at %v", top, bottom, statusBar, height-keyboard)
	}
	submit := app.Find("id:create-room-submit").WindowFrame()
	if submit.Origin.Y+submit.Size.Height > height-keyboard {
		t.Fatalf("submit button = %+v, want above the keyboard at %v", submit, height-keyboard)
	}
}
