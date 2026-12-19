// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package nativecomponents probes optional native runtime components that
// Crychic can use on the current platform.
package nativecomponents

// ID identifies a native component check.
type ID string

const (
	// Glycin reports whether GNOME's glycin image decoding library is usable.
	Glycin ID = "glycin"
	// GTKSchema reports whether GTK's file chooser GSettings schema is installed.
	GTKSchema ID = "gtk-schema"
	// GStreamer reports whether GStreamer and its playbin3 element are usable.
	GStreamer ID = "gstreamer"
	// WaylandIM reports whether GTK_IM_MODULE is unset in a Wayland session.
	WaylandIM ID = "wayland-im"
)

// Component is the status of one native component. OK is false when the
// component is missing, unusable, or misconfigured.
type Component struct {
	ID ID
	OK bool
}
