// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package theme

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
)

func sampleDynamicColors() core.DynamicColors {
	return core.DynamicColors{
		Light: core.ColorScheme{
			Primary:                 core.RGB(0x3a6a4c),
			OnPrimary:               core.RGB(0xffffff),
			Surface:                 core.RGB(0xf7fbf5),
			OnSurface:               core.RGB(0x181d19),
			OnSurfaceVariant:        core.RGB(0x414942),
			SurfaceContainerLowest:  core.RGB(0xffffff),
			SurfaceContainerLow:     core.RGB(0xf1f5ef),
			SurfaceContainer:        core.RGB(0xebefe9),
			SurfaceContainerHigh:    core.RGB(0xe5eae3),
			SurfaceContainerHighest: core.RGB(0xe0e4de),
			Outline:                 core.RGB(0x717971),
			OutlineVariant:          core.RGB(0xc1c9c0),
		},
		Dark: core.ColorScheme{
			Primary:                 core.RGB(0x9fd4b0),
			OnPrimary:               core.RGB(0x063820),
			Surface:                 core.RGB(0x101511),
			OnSurface:               core.RGB(0xe0e4de),
			OnSurfaceVariant:        core.RGB(0xc1c9c0),
			SurfaceContainerLowest:  core.RGB(0x0b0f0c),
			SurfaceContainerLow:     core.RGB(0x181d19),
			SurfaceContainer:        core.RGB(0x1c211d),
			SurfaceContainerHigh:    core.RGB(0x272b27),
			SurfaceContainerHighest: core.RGB(0x313632),
			Outline:                 core.RGB(0x8b938b),
			OutlineVariant:          core.RGB(0x414942),
		},
	}
}

func TestWithDynamicDefaultsAndAMOLED(t *testing.T) {
	dc := sampleDynamicColors()
	reg := Builtin.WithDynamic(dc)

	if got := reg.Lookup("", true); got.ID != SystemDarkID || got.Family != SystemFamily {
		t.Fatalf("default dark = %+v, want %s", got, SystemDarkID)
	}
	if got := reg.Lookup("", false); got.ID != SystemLightID || got.Family != SystemFamily {
		t.Fatalf("default light = %+v, want %s", got, SystemLightID)
	}
	if got := reg.Lookup("catppuccin-mocha", true); got.ID != "catppuccin-mocha" {
		t.Fatalf("explicit dark = %q, want catppuccin-mocha", got.ID)
	}

	darkMembers := reg.Members(SystemFamily, true)
	if len(darkMembers) != 2 || darkMembers[0].ID != SystemDarkID || darkMembers[1].ID != SystemAMOLEDID {
		t.Fatalf("System dark members = %+v, want [system-dark, system-amoled]", darkMembers)
	}
	lightMembers := reg.Members(SystemFamily, false)
	if len(lightMembers) != 1 || lightMembers[0].ID != SystemLightID {
		t.Fatalf("System light members = %+v, want [system-light]", lightMembers)
	}

	lightRoles := Derive(reg.Lookup(SystemLightID, false), Look{})
	if lightRoles.View != dc.Light.Surface || lightRoles.Accent != dc.Light.Primary {
		t.Fatalf("light roles: View=%x Accent=%x, want %x %x", lightRoles.View, lightRoles.Accent, dc.Light.Surface, dc.Light.Primary)
	}

	normalRoles := Derive(reg.Lookup(SystemDarkID, true), Look{})
	if normalRoles.View != dc.Dark.Surface || normalRoles.Accent != dc.Dark.Primary {
		t.Fatalf("dark normal roles: View=%x Accent=%x, want %x %x", normalRoles.View, normalRoles.Accent, dc.Dark.Surface, dc.Dark.Primary)
	}

	amoledRoles := Derive(reg.Lookup(SystemAMOLEDID, true), Look{})
	black := core.RGB(0x000000)
	if amoledRoles.View != black || amoledRoles.Sidebar != black || amoledRoles.Rail != black {
		t.Fatalf("AMOLED backgrounds = View:%x Sidebar:%x Rail:%x, want pure black", amoledRoles.View, amoledRoles.Sidebar, amoledRoles.Rail)
	}
	if amoledRoles.Card == black || amoledRoles.Field == black || amoledRoles.Popover == black {
		t.Fatalf("AMOLED elevated surfaces should stay subtly tinted above black: Card=%x Field=%x Popover=%x", amoledRoles.Card, amoledRoles.Field, amoledRoles.Popover)
	}
	if amoledRoles.Accent != dc.Dark.Primary {
		t.Fatalf("AMOLED accent = %x, want %x", amoledRoles.Accent, dc.Dark.Primary)
	}
}
