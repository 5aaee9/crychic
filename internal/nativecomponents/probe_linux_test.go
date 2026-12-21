// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build linux && !android

package nativecomponents

import "testing"

func stubChecks(t *testing.T, gtk bool) {
	t.Helper()
	saved := gtkSchemaAvailable
	t.Cleanup(func() { gtkSchemaAvailable = saved })
	gtkSchemaAvailable = func() bool { return gtk }
}

func componentOK(t *testing.T, components []Component, id ID) bool {
	t.Helper()
	for _, c := range components {
		if c.ID == id {
			return c.OK
		}
	}
	t.Fatalf("component %q not reported in %+v", id, components)
	return false
}

func TestProbeReportsWaylandInputMethodOnlyOnWayland(t *testing.T) {
	stubChecks(t, false)

	t.Setenv("GTK_IM_MODULE", "")
	x11 := Probe("x11")
	if len(x11) != 1 || componentOK(t, x11, GTKSchema) {
		t.Fatalf("x11 components = %+v, want the missing GTK schema only", x11)
	}

	wayland := Probe("wayland")
	if len(wayland) != 2 || !componentOK(t, wayland, WaylandIM) {
		t.Fatalf("wayland components with GTK_IM_MODULE unset = %+v", wayland)
	}

	t.Setenv("GTK_IM_MODULE", "ibus")
	wayland = Probe("wayland")
	if componentOK(t, wayland, WaylandIM) {
		t.Fatalf("wayland components with GTK_IM_MODULE set = %+v, want warning", wayland)
	}
}

func TestProbeFallsBackToSessionEnvironment(t *testing.T) {
	stubChecks(t, true)
	t.Setenv("WAYLAND_DISPLAY", "")
	t.Setenv("XDG_SESSION_TYPE", "x11")
	if len(Probe("")) != 1 {
		t.Fatal("empty display server on x11 session reported Wayland input method")
	}
	t.Setenv("WAYLAND_DISPLAY", "wayland-0")
	if len(Probe("")) != 2 {
		t.Fatal("Wayland session environment did not report the input method check")
	}
}
