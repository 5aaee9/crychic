// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"

	"crychic/internal/locales"
	"crychic/internal/nativecomponents"
)

// nativeComponentsProbe lists the platform's native component checks. Tests
// replace it to control the rows without depending on the host libraries.
var nativeComponentsProbe = nativecomponents.Probe

// nativeComponentsGroup shows which optional native runtime components are
// available on Linux. Passed checks start collapsed behind their count, while
// missing or misconfigured components stay visible. It is absent on platforms
// without any checks.
func (s *settingsState) nativeComponentsGroup(cx *core.Scope) core.Node {
	displayServer := ""
	if env := cx.Env(); env != nil {
		displayServer = env.DisplayServer()
	}
	components := nativeComponentsProbe(displayServer)
	if len(components) == 0 {
		return nil
	}
	var passed, failed []nativecomponents.Component
	for _, component := range components {
		if component.OK {
			passed = append(passed, component)
		} else {
			failed = append(failed, component)
		}
	}
	return core.Dynamic(func(cx *core.Scope) core.Node {
		rows := make([]core.Node, 0, len(components)+1)
		if len(passed) > 0 {
			expanded := s.nativePassedOpen.Get()
			toggle := s.app.adwActionRowFunc(
				cx,
				func() string { return locales.SettingsDevNativePassed(cx, len(passed)) },
				nil,
				adwRowTrailingIcon(core.Icon{
					SVGFunc: func() *core.SVG {
						if expanded {
							return lucide.ChevronUp()
						}
						return lucide.ChevronDown()
					},
					StyleFunc: func() core.Style {
						return core.Style{FontSize: uiPt(16), Color: s.app.roles().TextSecondary}
					},
				}),
				func() { s.nativePassedOpen.Set(!s.nativePassedOpen.GetUntracked()) },
			)
			rows = append(rows, withTestID(toggle, "settings-native-passed-toggle"))
			if expanded {
				for _, c := range passed {
					rows = append(rows, s.nativeComponentRow(cx, c))
				}
			}
		}
		for _, c := range failed {
			rows = append(rows, s.nativeComponentRow(cx, c))
		}
		return s.app.adwPreferencesGroupFunc(cx, func() string { return locales.SettingsDevGroupNativeComponents(cx) }, nil, rows...)
	})
}

func (s *settingsState) nativeComponentRow(cx *core.Scope, c nativecomponents.Component) core.Node {
	row := s.app.adwActionRowFunc(
		cx,
		func() string { return nativeComponentTitle(cx, c.ID) },
		func() string { return nativeComponentStatus(cx, c) },
		adwRowTrailingIcon(core.Icon{
			SVGFunc: func() *core.SVG {
				if c.OK {
					return lucide.CircleCheck()
				}
				return lucide.TriangleAlert()
			},
			StyleFunc: func() core.Style {
				color := s.app.roles().Success
				if !c.OK {
					color = s.app.roles().Warning
				}
				return core.Style{FontSize: uiPt(16), Color: color}
			},
		}),
		nil,
	)
	return withTestID(row, "settings-native-"+string(c.ID))
}

func nativeComponentTitle(cx *core.Scope, id nativecomponents.ID) string {
	switch id {
	case nativecomponents.Glycin:
		return locales.SettingsDevNativeGlycin(cx)
	case nativecomponents.GTKSchema:
		return locales.SettingsDevNativeGTKSchema(cx)
	case nativecomponents.GStreamer:
		return locales.SettingsDevNativeGStreamer(cx)
	case nativecomponents.WaylandIM:
		return locales.SettingsDevNativeWaylandIM(cx)
	}
	return string(id)
}

func nativeComponentStatus(cx *core.Scope, c nativecomponents.Component) string {
	switch c.ID {
	case nativecomponents.Glycin:
		if c.OK {
			return locales.SettingsDevNativeGlycinOK(cx)
		}
		return locales.SettingsDevNativeGlycinMissing(cx)
	case nativecomponents.GTKSchema:
		if c.OK {
			return locales.SettingsDevNativeGTKSchemaOK(cx)
		}
		return locales.SettingsDevNativeGTKSchemaMissing(cx)
	case nativecomponents.GStreamer:
		if c.OK {
			return locales.SettingsDevNativeGStreamerOK(cx)
		}
		return locales.SettingsDevNativeGStreamerMissing(cx)
	case nativecomponents.WaylandIM:
		if c.OK {
			return locales.SettingsDevNativeWaylandIMOK(cx)
		}
		return locales.SettingsDevNativeWaylandIMWarning(cx)
	}
	return ""
}
