// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"crychic/internal/config"
	"crychic/internal/locales"
)

func TestPushToTalkNeedsHardwareKeyboard(t *testing.T) {
	prefs := config.DefaultPreferences()
	prefs.Calls.PushToTalk = true
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, prefs), loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(480, 720), nsgotest.Environment(mobileTestEnv()))
	a.openSettingsTab("voice")
	app.Settle()
	if app.Exists(`text:"Transmit"`) {
		t.Fatal("push to talk settings shown without a hardware keyboard")
	}
	if a.audioPrefs().PushToTalk {
		t.Fatal("calls use push to talk without a hardware keyboard")
	}
	requireSettingsUnlisted(t, a, locales.Messages.SettingsVoicePushToTalk)

	app.SetEnvironment(core.Environment{OS: core.OSAndroid, Idiom: core.IdiomTablet, Locale: "en-US", HardwareKeyboard: true})
	app.Settle()
	if !app.Exists(`text:"Transmit"`) {
		t.Fatal("push to talk settings hidden with a hardware keyboard")
	}
	if !a.audioPrefs().PushToTalk {
		t.Fatal("calls ignore push to talk with a hardware keyboard")
	}
}
