// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build linux && !android

package nativecomponents

import (
	"os"
	"strings"
	"sync"

	"github.com/ebitengine/purego"
	"github.com/nsgo-dev/nsgo/core"
)

const gtkFileChooserSchema = "org.gtk.gtk4.Settings.FileChooser"

var (
	glycinAvailable    = sync.OnceValue(checkGlycin)
	gtkSchemaAvailable = sync.OnceValue(checkGTKSchema)
	gstreamerAvailable = sync.OnceValue(checkGStreamer)
)

// Probe reports the native components Crychic uses on Linux. The Wayland
// input method check is included only in a Wayland session.
func Probe(displayServer string) []Component {
	out := []Component{
		{ID: Glycin, OK: glycinAvailable()},
		{ID: GTKSchema, OK: gtkSchemaAvailable()},
		{ID: GStreamer, OK: gstreamerAvailable()},
	}
	if onWayland(displayServer) {
		out = append(out, Component{ID: WaylandIM, OK: strings.TrimSpace(os.Getenv("GTK_IM_MODULE")) == ""})
	}
	return out
}

func onWayland(displayServer string) bool {
	if displayServer != "" {
		return displayServer == "wayland"
	}
	return os.Getenv("WAYLAND_DISPLAY") != "" || os.Getenv("XDG_SESSION_TYPE") == "wayland"
}

// checkGlycin follows the decoder nsgo actually picks, so it accounts for
// NSGO_GLYCIN=0 and missing glycin loaders as well as a missing library.
func checkGlycin() bool {
	for _, d := range core.NativeRuntime().Images {
		if d.Name == "glycin" {
			return d.Off == ""
		}
	}
	return false
}

func checkGTKSchema() bool {
	gio := dlopenAny("libgio-2.0.so.0", "libgio-2.0.so")
	if gio == 0 {
		return false
	}
	var getDefault func() uintptr
	var lookup func(uintptr, *byte, int32) uintptr
	var unref func(uintptr)
	if !bindFunc(&getDefault, gio, "g_settings_schema_source_get_default") ||
		!bindFunc(&lookup, gio, "g_settings_schema_source_lookup") {
		return false
	}
	// Older GLib still has unref; treat it as optional like nsgo does.
	bindFunc(&unref, gio, "g_settings_schema_unref")
	src := getDefault()
	if src == 0 {
		return false
	}
	found := lookup(src, cstring(gtkFileChooserSchema), 1)
	if found == 0 {
		return false
	}
	if unref != nil {
		unref(found)
	}
	return true
}

func checkGStreamer() bool {
	gst := dlopenAny("libgstreamer-1.0.so.0", "libgstreamer-1.0.so")
	if gst == 0 {
		return false
	}
	var initCheck func(argc, argv, gerr uintptr) int32
	var findFactory func(name *byte) uintptr
	var unref func(uintptr)
	if !bindFunc(&initCheck, gst, "gst_init_check") ||
		!bindFunc(&findFactory, gst, "gst_element_factory_find") ||
		!bindFunc(&unref, gst, "gst_object_unref") {
		return false
	}
	if initCheck(0, 0, 0) == 0 {
		return false
	}
	factory := findFactory(cstring("playbin3"))
	if factory == 0 {
		return false
	}
	unref(factory)
	return true
}

func dlopenAny(names ...string) uintptr {
	for _, name := range names {
		if h, err := purego.Dlopen(name, purego.RTLD_NOW|purego.RTLD_GLOBAL); err == nil && h != 0 {
			return h
		}
	}
	return 0
}

func bindFunc(fn any, lib uintptr, name string) (ok bool) {
	if sym, err := purego.Dlsym(lib, name); err != nil || sym == 0 {
		return false
	}
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	purego.RegisterLibFunc(fn, lib, name)
	return true
}

func cstring(s string) *byte {
	b := make([]byte, len(s)+1)
	copy(b, s)
	return &b[0]
}
