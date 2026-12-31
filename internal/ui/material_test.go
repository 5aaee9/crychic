// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"crychic/internal/config"
)

func TestWorkspaceMaterial(t *testing.T) {
	if nsgotest.Target() != "" {
		t.Skip("simulates compositor responses")
	}
	for os, material := range map[core.OS]desktop.WindowMaterial{
		core.OSMacOS:   desktop.WindowMaterialSidebar,
		core.OSWindows: desktop.WindowMaterialMica,
	} {
		t.Run(string(os), func(t *testing.T) {
			env := core.Environment{OS: os, Idiom: core.IdiomDesktop, Locale: "en-US", ReduceMotion: true}
			a, app := newMobileFullScreenTestApp(t, env, 1100, 720, nil)
			check := func(request desktop.WindowMaterial, translucent bool) {
				t.Helper()
				app.Settle()
				var last *nsgotest.WindowRequest
				for i := range app.Window {
					if app.Window[i].Action == nsgotest.WindowSetMaterial {
						last = &app.Window[i]
					}
				}
				if last == nil || last.Material != request {
					t.Fatalf("last material request = %+v, want %v", last, request)
				}
				// An opaque ancestor would cover the system material even with a translucent list.
				var tint, opaque bool
				for v := app.Find("id:room-sidebar-list"); v != nil; v = v.Parent {
					_, _, _, alpha := v.Style.Background.Components()
					tint = tint || alpha > 0 && alpha < 1
					opaque = opaque || alpha == 1
				}
				if opaque == translucent || translucent && !tint {
					t.Fatalf("sidebar: opaque=%v, tint=%v; want translucent=%v", opaque, tint, translucent)
				}
			}
			check(material, false)
			env.WindowMaterial = material
			app.SetEnvironment(env)
			check(material, true)
			env.ReduceTransparency = true
			app.SetEnvironment(env)
			check(desktop.WindowMaterialNone, false)
			env.ReduceTransparency = false
			app.SetEnvironment(env)
			check(material, true)
			a.setContrast(config.ContrastHard)
			check(desktop.WindowMaterialNone, false)
			a.setContrast(config.ContrastStandard)
			app.Resize(420, 720)
			check(desktop.WindowMaterialNone, false)
		})
	}
}

func TestNavigationGlassPolicy(t *testing.T) {
	if nsgotest.Target() != "" {
		t.Skip("simulates Apple versions and accessibility preferences")
	}
	a := new(App)
	var glass bool
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		cx.Effect(func() { glass = a.useNavigationGlass(cx) })
		return core.View{}
	})
	for _, os := range []core.OS{core.OSIOS, core.OSMacOS, core.OSWindows, core.OSLinux, core.OSAndroid} {
		env := core.Environment{OS: os, OSVersion: core.OSVersion{Major: 26}}
		check := func(want bool) {
			t.Helper()
			app.SetEnvironment(env)
			app.Settle()
			if glass != want {
				t.Fatalf("%s %v, contrast=%v, reduced=%v, simulated=%v: glass=%v, want %v", os, env.OSVersion, env.IncreaseContrast, env.ReduceTransparency, env.Simulated, glass, want)
			}
		}
		check(os == core.OSIOS || os == core.OSMacOS)
		env.IncreaseContrast = true
		check(false)
		env.IncreaseContrast, env.ReduceTransparency = false, true
		check(false)
		env.ReduceTransparency, env.Simulated = false, true
		check(false)
		env.Simulated, env.OSVersion.Major = false, 18
		check(false)
	}
}
