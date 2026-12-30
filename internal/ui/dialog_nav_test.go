// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestDialogNavStack(t *testing.T) {
	var nav *dialogNav[string]
	var changes int
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		nav = newDialogNav(cx, "root")
		cx.Effect(func() {
			_ = nav.Current()
			changes++
		})
		return core.View{}
	})
	check := func(want ...string) {
		t.Helper()
		app.Settle()
		if got := nav.Routes(); !slices.Equal(got, want) {
			t.Fatalf("routes = %v, want %v", got, want)
		}
		if nav.Current() != want[len(want)-1] || nav.Depth() != len(want) || nav.CanPop() != (len(want) > 1) {
			t.Fatalf("routes %v: current=%q depth=%d canPop=%t", want, nav.Current(), nav.Depth(), nav.CanPop())
		}
	}
	check("root")
	if nav.Pop() {
		t.Fatal("pop consumed Back at the root")
	}
	nav.Push("list")
	nav.Push("item")
	check("root", "list", "item")
	before := changes
	nav.Push("item")
	nav.ResetTo("root", "list", "item")
	check("root", "list", "item")
	if changes != before {
		t.Fatal("identical navigation invalidated the current page")
	}
	if !nav.Pop() {
		t.Fatal("pop did not consume Back on a subpage")
	}
	check("root", "list")
	nav.Reset("other")
	check("other")
	nav.ResetTo("new", "list", "item")
	check("new", "list", "item")
	nav.ResetTo()
	check("new")
}

func TestDialogNavView(t *testing.T) {
	var nav *dialogNav[string]
	mounts := make(map[string]int)
	var dismissed string
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		nav = newDialogNav(cx, "home")
		return nav.View(func(_ *core.Scope, route string) base.NavPage {
			mounts[route]++
			return base.NavPage{
				TestID:    route,
				OnDismiss: func() { dismissed = route },
				Children:  []core.Node{core.Text{Content: route}},
			}
		})
	}, nsgotest.Environment(mobileTestEnv()))
	app.Find("id:home")
	nav.Push("list")
	app.Settle()
	app.Find("id:list")
	nav.ResetTo("home", "list", "item")
	app.Settle()
	app.Find("id:item >> text:item")
	if mounts["home"] != 1 || mounts["list"] != 1 || mounts["item"] != 1 {
		t.Fatalf("reset remounted a retained page: %v", mounts)
	}
	app.StartBack(core.BackEdgeLeft, 0.4).Cancel()
	if nav.Current() != "item" || dismissed != "" {
		t.Fatal("canceling a swipe dismissed a page")
	}
	app.StartBack(core.BackEdgeLeft, 0.8).Finish()
	app.Settle()
	app.Find("id:list")
	if nav.Current() != "list" || dismissed != "item" || app.Exists("id:item") {
		t.Fatalf("swipe: routes=%v dismissed=%q", nav.Routes(), dismissed)
	}
}

func TestDialogNavOnOpenChange(t *testing.T) {
	var nav *dialogNav[string]
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		nav = newDialogNav(cx, "root")
		return core.View{}
	})
	closed := 0
	change := nav.OnOpenChange(func() { closed++ })
	nav.Push("item")
	change(true, base.ReasonTriggerPress)
	if closed != 0 || nav.Current() != "item" {
		t.Fatal("opening the dialog changed the route or closed it")
	}
	change(false, base.ReasonCancel)
	if closed != 0 || nav.CanPop() {
		t.Fatal("cancel should pop a subpage before closing")
	}
	change(false, base.ReasonCancel)
	if closed != 1 {
		t.Fatal("cancel at the root did not close the dialog once")
	}
	nav.Push("item")
	change(false, base.ReasonBackdropPress)
	if closed != 2 || nav.Current() != "item" {
		t.Fatal("backdrop press should dismiss the dialog directly")
	}
}

func TestDialogNavPopupBack(t *testing.T) {
	for _, tc := range []struct {
		name  string
		env   core.Environment
		width core.Points
		back  func(*nsgotest.App)
	}{
		{"Escape", core.Environment{OS: core.OSLinux, Idiom: core.IdiomDesktop}, 900, func(app *nsgotest.App) { app.Key("escape") }},
		{"Back", mobileTestEnv(), 390, (*nsgotest.App).Back},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var nav *dialogNav[string]
			var open *core.Signal[bool]
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				a := &App{modalState: newModalState(cx), rawWidth: core.NewSignal(cx, float32(tc.width))}
				open = core.NewSignal(cx, true)
				nav = newDialogNav(cx, "root")
				nav.ResetTo("root", "list", "item")
				return a.adwPopup(cx, adwPopupSpec{
					Open:             open.Get,
					CanPop:           nav.CanPop,
					OnOpenChange:     nav.OnOpenChange(func() { open.Set(false) }),
					Width:            320,
					Height:           320,
					MobileFullScreen: true,
					Body: []core.Node{nav.View(func(_ *core.Scope, route string) base.NavPage {
						return base.NavPage{TestID: route}
					})},
				})
			}, nsgotest.Environment(tc.env), nsgotest.Size(tc.width, 844))
			app.Find("id:item")
			for _, want := range []string{"list", "root"} {
				tc.back(app)
				app.Settle()
				if !open.Get() || nav.Current() != want {
					t.Fatalf("want open on %q, got open=%t routes=%v", want, open.Get(), nav.Routes())
				}
				app.Find("id:" + want)
			}
			tc.back(app)
			app.Settle()
			if open.Get() || app.Exists("role:dialog") || app.BackUnhandled != 0 {
				t.Fatal("Back at the root should close only the dialog")
			}
		})
	}
}
