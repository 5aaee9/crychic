// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"crychic/internal/theme"
)

func TestUIContextScopedLookup(t *testing.T) {
	root := core.NewRoot(core.RootOptions{})
	defer root.Dispose()
	roles := core.NewSignal(root, theme.Roles{Accent: core.RGB(0x123456)})
	font := core.NewSignal(root, "Sans")
	provideUIEnv(root, uiEnv{Roles: roles.Get, OverlayFontFamily: font.Get})

	child := root.Child()
	accent := core.NewMemo(child, func() core.Color { return uiRoles(child).Accent })
	family := core.NewMemo(child, func() string { return uiOverlayFontFamily(child) })
	if accent.Get() != roles.Get().Accent || family.Get() != "Sans" {
		t.Fatal("child did not inherit the root theme and overlay font")
	}
	roles.Set(theme.Roles{Accent: core.RGB(0xabcdef)})
	font.Set("Serif")
	if accent.Get() != roles.Get().Accent || family.Get() != "Serif" {
		t.Fatal("child did not track theme and overlay font changes")
	}
}

func TestUIContextOverride(t *testing.T) {
	root := core.NewRoot(core.RootOptions{})
	defer root.Dispose()
	provideUIEnv(root, uiEnv{OverlayFontFamily: func() string { return "Sans" }})
	child := root.Child()
	env := uiEnvFor(child)
	env.OverlayFontFamily = func() string { return "Serif" }
	provideUIEnv(child, env)

	if got := uiOverlayFontFamily(child.Child()); got != "Serif" {
		t.Fatalf("overridden overlay font = %q, want Serif", got)
	}
	if got := uiOverlayFontFamily(root.Child()); got != "Sans" {
		t.Fatalf("sibling overlay font = %q, want Sans", got)
	}
}

func TestProfileBannerUsesMountScope(t *testing.T) {
	a := &App{}
	banner := a.profileBannerImage(nil, nil, "alice", false)
	var used bool
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		provideUIEnv(cx, uiEnv{Roles: func() theme.Roles {
			used = true
			return a.roles()
		}})
		return banner
	}, nsgotest.Size(300, 100))
	app.Settle()
	if !used {
		t.Error("logo wall did not read the mounted scope's roles")
	}
}

func TestUIContextFallback(t *testing.T) {
	cx := core.NewRoot(core.RootOptions{})
	defer cx.Dispose()
	cx.SetSubtreeAppearance(core.AppearanceLight)
	if uiRoles(cx) != theme.Derive(theme.Builtin.Lookup("", false), theme.Look{}) {
		t.Error("unprovided scope did not use the default light theme")
	}
	if uiRoles(nil) != theme.Derive(theme.Builtin.Lookup("", true), theme.Look{}) {
		t.Error("nil scope did not use the default dark theme")
	}
	if uiOverlayFontFamily(cx) != "" || uiOverlayFontFamily(nil) != "" {
		t.Error("unprovided overlay font should inherit")
	}
}
