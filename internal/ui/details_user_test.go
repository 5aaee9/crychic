// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"crychic/internal/config"
	"crychic/internal/matrix"
)

func TestUserDetailsFullScreenOnPhone(t *testing.T) {
	env := core.Environment{OS: core.OSAndroid, Idiom: core.IdiomPhone, Locale: "en-US"}
	a, app := newMobileFullScreenTestApp(t, env, 390, 844, nil)
	openTestUserDetails(a, app, &matrix.UserDetails{UserID: "@bob:example.org", DisplayName: "Bob", InRoom: true})
	settleMobileFullScreenDialog(t, app)

	frame := app.Find("role:dialog >> role:dialog").WindowFrame()
	if frame != (core.Bounds{Size: core.Size{Width: 390, Height: 844}}) {
		t.Fatalf("user profile frame = %+v, want full phone window", frame)
	}
	app.Find(`role:dialog >> label:"Close"`)
	app.Back()
	app.Settle()
	if got := a.userDetailsID.Get(); got != "" {
		t.Fatalf("user profile stayed open for %q after Back", got)
	}
}

func TestUserDetailsProfileName(t *testing.T) {
	const uid = "@bob:example.org"
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 680))
	a.userDetailsData.Set(&matrix.UserDetails{UserID: uid, DisplayName: "Bob (" + uid + ")", InRoom: true})
	a.userDetailsID.Set(uid)
	app.Advance(0)
	requireTexts(t, app, "Bob", uid)
	idsWithName := len(app.Query("text:" + uid))

	a.userDetailsData.Set(&matrix.UserDetails{UserID: uid, DisplayName: uid, InRoom: true})
	app.Advance(0)
	requireTexts(t, app, uid)
	if got := len(app.Query("text:" + uid)); got != idsWithName {
		t.Fatalf("ID occurrences without a nickname = %d, with nickname = %d", got, idsWithName)
	}
}

func TestUserDetailsAvatarOpensReadOnlyLightbox(t *testing.T) {
	const uid = "@bob:example.org"
	const avatarMXC = "mxc://example.org/avatar"
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 680))
	a.userDetailsData.Set(&matrix.UserDetails{UserID: uid, DisplayName: "Bob", InRoom: true, AvatarMXC: avatarMXC})
	a.userDetailsID.Set(uid)
	app.Advance(0)

	if got := app.Find("id:profile-avatar").Props.Role; got != core.RoleButton {
		t.Fatalf("profile avatar role = %v, want RoleButton", got)
	}
	app.Press("id:profile-avatar")
	app.Advance(0)

	got := a.lightbox.Get()
	if got == nil {
		t.Fatal("expected pressing user details avatar to open the lightbox")
	}
	if string(got.MXC) != avatarMXC {
		t.Fatalf("lightbox MXC = %q, want %q", got.MXC, avatarMXC)
	}
	if !got.ReadOnly {
		t.Fatal("expected user details avatar lightbox to be read-only")
	}
	if got.Caption != "Bob" {
		t.Fatalf("lightbox caption = %q, want Bob", got.Caption)
	}
	if got.Thumb != avatarMediaRef(avatarMXC) {
		t.Fatalf("lightbox thumb = %+v, want avatar media ref", got.Thumb)
	}
	if a.userDetailsID.Get() != uid {
		t.Fatalf("user details closed after opening avatar lightbox: %q", a.userDetailsID.Get())
	}

	app.Key("escape")
	app.Advance(0)
	if a.lightbox.Get() != nil {
		t.Fatal("expected escape to close the avatar lightbox")
	}
	if a.userDetailsID.Get() != uid {
		t.Fatalf("escape closed user details with the avatar lightbox: %q", a.userDetailsID.Get())
	}
}

func TestUserDetailsAvatarPlaceholderInert(t *testing.T) {
	const uid = "@carol:example.org"
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 680))
	a.userDetailsData.Set(&matrix.UserDetails{UserID: uid, DisplayName: "Carol", InRoom: true})
	a.userDetailsID.Set(uid)
	app.Advance(0)

	avatar := app.Find("id:profile-avatar")
	if avatar.Props.Role != core.RoleNone {
		t.Fatalf("placeholder avatar role = %v, want RoleNone", avatar.Props.Role)
	}
	if avatar.Props.Label != "" {
		t.Fatalf("placeholder avatar label = %q, want empty", avatar.Props.Label)
	}
	app.Press("id:profile-avatar")
	app.Advance(0)
	if a.lightbox.Get() != nil {
		t.Fatal("pressing placeholder avatar opened the lightbox")
	}
}
