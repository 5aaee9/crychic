// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"

	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/config/configtest"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

func emoteChoiceTestApp(t *testing.T, packs []state.CustomEmojiPack) (*App, *nsgotest.App, *sendKeySpy) {
	t.Helper()
	rid := id.RoomID("!emotes:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Emotes"}
	})
	a := NewApp(config.Dirs{}, configtest.PrefsStore(t, t.TempDir(), config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	a.customEmojiPacksFn = func(id.RoomID) []state.CustomEmojiPack { return packs }
	spy := &sendKeySpy{calls: make(chan sendKeyCall, 8)}
	a.composerSendHook = spy
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1100, 720))
	app.Advance(0)
	return a, app, spy
}

func sameNamedWavePacks() []state.CustomEmojiPack {
	return []state.CustomEmojiPack{
		{ID: "a", Name: "Cats", RoomID: "!one:example.org", RoomName: "Cat Club", Emojis: []state.CustomEmoji{{Shortcode: "wave", URL: "mxc://example.org/one"}}},
		{ID: "b", Name: "Cats", RoomID: "!two:example.org", RoomName: "Cat Corner", Emojis: []state.CustomEmoji{{Shortcode: "wave", URL: "mxc://example.org/two"}}},
		{ID: "c", Name: "Dogs", RoomID: "!dogs:example.org", RoomName: "Dogs", Emojis: []state.CustomEmoji{{Shortcode: "wave", URL: "mxc://example.org/dog"}, {Shortcode: "bark", URL: "mxc://example.org/bark"}}},
		{ID: "d", Name: "Birds", RoomID: "!birds:example.org", RoomName: "Birds", Emojis: []state.CustomEmoji{{Shortcode: "bark", URL: "mxc://example.org/bird"}}},
	}
}

func TestComposerPickerInsertsUniqueEmoteToken(t *testing.T) {
	packs := sameNamedWavePacks()
	a, app, _ := emoteChoiceTestApp(t, packs)
	opts := a.composerPickerOptions(nil, a.composer, nil, false)
	opts.OnSelectCustom(packs[2], packs[2].Emojis[0])
	if got := a.composer.text.Get(); got != " :wave/dogs: " {
		t.Fatalf("draft after picking the dog = %q", got)
	}
	// A recent item carries only its pack's room.
	opts.OnSelectCustom(state.CustomEmojiPack{Name: "Cats", RoomID: "!one:example.org"}, packs[0].Emojis[0])
	club := matrix.NewEmoteIndex(packs).TokenFor(packs[0], packs[0].Emojis[0])
	if got, want := a.composer.text.Get(), " :wave/dogs: :"+club+": "; got != want {
		t.Fatalf("draft after picking a recent cat = %q, want %q", got, want)
	}
	app.Advance(0)
}
