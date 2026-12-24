// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package theme

import (
	"github.com/nsgo-dev/nsgo/core"
	nsui "github.com/nsgo-dev/nsgo/ui"
)

const (
	// SystemFamily is the family name of the dynamic OS color scheme (Android Material You).
	SystemFamily = "System"
	// SystemLightID, SystemDarkID, and SystemAMOLEDID identify the dynamic OS scheme variants.
	SystemLightID  = "system-light"
	SystemDarkID   = "system-dark"
	SystemAMOLEDID = "system-amoled"
)

// WithDynamic returns a copy of r with Android's dynamic Material You variants
// prepended so they appear first and act as the default when no explicit scheme
// has been chosen.
func (r Registry) WithDynamic(dc core.DynamicColors) Registry {
	sys := SystemVariants(dc)
	out := make([]Variant, 0, len(sys)+len(r.Variants))
	out = append(out, sys...)
	out = append(out, r.Variants...)
	return Registry{Variants: out}
}

// SystemVariants builds the light, dark (Normal), and dark (AMOLED) scheme
// variants from Material You's light and dark color schemes.
func SystemVariants(dc core.DynamicColors) []Variant {
	return []Variant{
		systemDarkVariant(dc.Dark),
		systemAMOLEDVariant(dc.Dark),
		systemLightVariant(dc.Light),
	}
}

func systemLightVariant(s core.ColorScheme) Variant {
	ramp := Builtin.Lookup("catppuccin-latte", false).Ramp
	if s.Primary != 0 {
		ramp[Blue] = s.Primary
	}
	fillDynamicTextSlots(&ramp, s)
	ramp[Surface2] = nsui.Mix(s.SurfaceContainerHighest, s.OutlineVariant, 0.35)
	ramp[Surface1] = s.SurfaceContainerHighest
	ramp[Surface0] = s.SurfaceContainerHigh
	ramp[Base] = s.Surface
	ramp[Mantle] = s.SurfaceContainerLow
	ramp[Crust] = s.SurfaceContainer

	var o RoleOverrides
	o.Set(RoleCard, s.SurfaceContainerLow)
	o.Set(RolePopover, s.SurfaceContainerLowest)
	o.Set(RoleField, s.SurfaceContainer)

	return Variant{
		ID:        SystemLightID,
		Name:      "System",
		Family:    SystemFamily,
		Dark:      false,
		Ramp:      ramp,
		Overrides: o,
	}
}

func systemDarkVariant(s core.ColorScheme) Variant {
	ramp := Builtin.Lookup("catppuccin-mocha", true).Ramp
	if s.Primary != 0 {
		ramp[Blue] = s.Primary
	}
	fillDynamicTextSlots(&ramp, s)
	ramp[Surface2] = nsui.Mix(s.SurfaceContainerHighest, s.OutlineVariant, 0.35)
	ramp[Surface1] = s.SurfaceContainerHighest
	ramp[Surface0] = s.SurfaceContainerHigh
	ramp[Base] = s.Surface
	ramp[Mantle] = s.SurfaceContainerLow
	ramp[Crust] = s.SurfaceContainerLowest

	var o RoleOverrides
	o.Set(RoleCard, s.SurfaceContainerLow)
	o.Set(RolePopover, s.SurfaceContainer)
	o.Set(RoleField, s.SurfaceContainer)

	return Variant{
		ID:        SystemDarkID,
		Name:      "System",
		Family:    SystemFamily,
		Flavor:    "Normal",
		Dark:      true,
		Ramp:      ramp,
		Overrides: o,
	}
}

func systemAMOLEDVariant(s core.ColorScheme) Variant {
	ramp := Builtin.Lookup("catppuccin-mocha", true).Ramp
	if s.Primary != 0 {
		ramp[Blue] = s.Primary
	}
	fillDynamicTextSlots(&ramp, s)
	black := core.RGB(0x000000)
	ramp[Surface2] = nsui.Mix(black, s.SurfaceContainerHighest, 0.85)
	ramp[Surface1] = nsui.Mix(black, s.SurfaceContainerHigh, 0.80)
	ramp[Surface0] = nsui.Mix(black, s.SurfaceContainer, 0.72)
	ramp[Base] = black
	ramp[Mantle] = black
	ramp[Crust] = black

	var o RoleOverrides
	o.Set(RoleCard, nsui.Mix(black, s.SurfaceContainerLow, 0.75))
	o.Set(RolePopover, nsui.Mix(black, s.SurfaceContainer, 0.85))
	o.Set(RoleField, nsui.Mix(black, s.SurfaceContainer, 0.78))

	return Variant{
		ID:        SystemAMOLEDID,
		Name:      "System AMOLED",
		Family:    SystemFamily,
		Flavor:    "AMOLED",
		Dark:      true,
		Ramp:      ramp,
		Overrides: o,
	}
}

func fillDynamicTextSlots(ramp *Ramp, s core.ColorScheme) {
	ramp[Text] = s.OnSurface
	ramp[Subtext1] = nsui.Mix(s.OnSurface, s.OnSurfaceVariant, 0.45)
	ramp[Subtext0] = s.OnSurfaceVariant
	ramp[Overlay2] = nsui.Mix(s.OnSurfaceVariant, s.Outline, 0.5)
	ramp[Overlay1] = s.Outline
	ramp[Overlay0] = nsui.Mix(s.Outline, s.OutlineVariant, 0.5)
}
