// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func checkFloatingGlass(t *testing.T, app *nsgotest.App, selector string) {
	t.Helper()
	st := app.Find(selector).Style
	if st.Glass != core.GlassRegular || !st.GlassInteractive || st.Background != core.Transparent {
		t.Errorf("%s: glass=%v interactive=%v background=%v", selector, st.Glass, st.GlassInteractive, st.Background)
	}
}

func TestFloatingVerticalBarBack(t *testing.T) {
	resetUIScale(t)
	placeBarBack(t, foldedBack)
	env := duoEnv(core.VerticalBarTrailing)
	a, app := newMobileFullScreenTestApp(t, env, duoFolded.Width, duoFolded.Height, seedBarTest)
	a.selectRoom(barTestRoom)
	settleMobileFullScreenDialog(t, app)
	if st := app.Find(barBack).Style; st.Glass != core.GlassNone || st.GlassInteractive || st.Background != a.roles().Popover {
		t.Fatalf("back button: glass=%v interactive=%v background=%v", st.Glass, st.GlassInteractive, st.Background)
	}
	env.OSVersion.Major = 26
	app.SetEnvironment(env)
	app.Settle()
	checkFloatingGlass(t, app, barBack)
}

func TestFloatingJumpPills(t *testing.T) {
	a, app, _, rid, msgs := newJumpBackTestApp(t, 80, 900, 600, nil)
	app.SetEnvironment(core.Environment{OS: core.OSMacOS, OSVersion: core.OSVersion{Major: 26}})
	app.Settle()
	a.jumpToMessageFrom(rid, msgs[10].EventID, msgs[78].EventID)
	app.Advance(motionQuick)
	checkFloatingGlass(t, app, "id:chat-jump-back-pill")
	checkFloatingGlass(t, app, "id:chat-new-messages-pill")
}

func TestFloatingUnreadPillKeepsAccentUntilJump(t *testing.T) {
	a, _, _, _ := newManyUnreadPillTestApp(t, 60, 9)
	env := core.Environment{OS: core.OSIOS, OSVersion: core.OSVersion{Major: 26}}
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600), nsgotest.Environment(env))
	waitRestored(t, app, a.chatView)
	const pill = "id:chat-new-messages-pill"
	if st := app.Find(pill).Style; st.Glass != core.GlassNone || st.GlassInteractive || st.Background != a.roles().Accent {
		t.Fatalf("unread pill: glass=%v interactive=%v background=%v", st.Glass, st.GlassInteractive, st.Background)
	}
	app.Press(pill)
	app.Advance(motionQuick)
	checkFloatingGlass(t, app, pill)
}

func TestFloatingLightboxNavigation(t *testing.T) {
	_, app := openLightboxGallery(t, core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, OSVersion: core.OSVersion{Major: 26}})
	app.Key("f")
	app.Advance(motionNav)
	checkFloatingGlass(t, app, "label:Previous")
	checkFloatingGlass(t, app, "label:Next")
}
