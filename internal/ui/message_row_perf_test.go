// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/matrix/media"
	"crychic/internal/state"
	"crychic/internal/translation"
)

func TestMessageRowMemberPowerCache(t *testing.T) {
	const room, other = id.RoomID("!one:example.org"), id.RoomID("!two:example.org")
	const alice = id.UserID("@alice:example.org")
	store := state.NewStore()
	store.WithLock(func(st *state.Store) {
		st.Rooms[room] = &state.Room{ID: room}
		st.Rooms[other] = &state.Room{ID: other}
		st.Members[room] = []state.Member{{UserID: alice, PowerLevel: 50}}
		st.Members[other] = []state.Member{{UserID: alice, PowerLevel: 100}}
	})
	var cache memberPowerCache
	first := cache.room(store, room)
	if first == nil || first.levels[alice] != 50 || first.levels["@bob:example.org"] != 0 {
		t.Fatalf("initial index = %+v", first)
	}
	if got := cache.room(store, other); got == nil || got.levels[alice] != 100 {
		t.Fatalf("other room index = %+v", got)
	}
	if cache.room(store, room) != first {
		t.Fatal("rebuilt the index at the same member revision")
	}
	store.WithLock(func(st *state.Store) {
		st.Members[room][0].PowerLevel = -1
		st.MembersRev[room]++
	})
	if next := cache.room(store, room); next == nil || next == first || next.levels[alice] != -1 || first.levels[alice] != 50 {
		t.Fatalf("indexes before and after revision: %+v, %+v", first, next)
	}
	store.WithLock(func(st *state.Store) { st.Rooms[room].DMUserID = alice })
	if cache.room(store, room) != nil {
		t.Fatal("DM retained a sender badge index")
	}
	second := state.NewStore()
	second.WithLock(func(st *state.Store) { st.Rooms[other] = &state.Room{ID: other} })
	if got := cache.room(second, other); got == nil || got.levels[alice] != 0 {
		t.Fatalf("reused another account's power levels: %+v", got)
	}
}

func TestMessageRowSenderFollowsRoomRevisions(t *testing.T) {
	message := &state.Message{RoomID: "!room:example.org", Sender: "@alice:example.org"}
	app := &App{store: state.NewStore()}
	app.store.WithLock(func(st *state.Store) {
		st.Rooms[message.RoomID] = &state.Room{ID: message.RoomID}
		st.Members[message.RoomID] = []state.Member{{UserID: message.Sender, PowerLevel: 50}}
	})
	var power, reads int
	ui := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		app.rootCx = cx
		app.rev = core.NewSignal(cx, uint64(0))
		app.selectedRoom = core.NewSignal(cx, message.RoomID)
		app.roomListRev = core.NewSignal(cx, uint64(0))
		app.activeRoomTimelineRev = core.NewSignal(cx, uint64(0))
		level := app.rowSenderPowerLevel(cx, func() *state.Message {
			reads++
			return message
		})
		cx.Effect(func() { power = level.Get() })
		return core.View{}
	})
	ui.Settle()
	if power != 50 {
		t.Fatalf("initial power = %d", power)
	}
	app.rev.Set(1)
	app.roomListRev.Set(1)
	app.activeRoomTimelineRev.Set(1)
	ui.Settle()
	if power != 50 || reads != 1 {
		t.Fatalf("unchanged members: power = %d, reads = %d", power, reads)
	}
	app.store.WithLock(func(st *state.Store) {
		st.Members[message.RoomID][0].PowerLevel = 100
		st.MembersRev[message.RoomID]++
	})
	app.activeRoomTimelineRev.Set(2)
	ui.Settle()
	if power != 100 {
		t.Fatalf("updated power = %d", power)
	}
	app.store.WithLock(func(st *state.Store) { st.Rooms[message.RoomID].DMUserID = message.Sender })
	app.roomListRev.Set(2)
	ui.Settle()
	if power != 0 {
		t.Fatalf("DM power = %d", power)
	}
}

func TestMessageRowSharesPendingReactionProjection(t *testing.T) {
	app := &App{}
	var slot *core.Signal[*state.Message]
	var reactions *core.Memo[[]state.Reaction]
	reads := 0
	ui := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		app.messageOps = newKeyedValues[messageOp, int](cx)
		slot = core.NewSignal(cx, &state.Message{EventID: "$one", Reactions: []state.Reaction{{Key: "x", Count: 2}}})
		reactions = app.rowReactions(cx, func() *state.Message {
			reads++
			return slot.Get()
		})
		return core.View{}
	})
	ui.Settle()
	finish := app.beginMessageOp(reactionOp("$one", "b"))
	app.beginMessageOp(reactionOp("$one", "a"))
	app.beginMessageOp(reactionOp("$one", "x"))
	app.beginMessageOp(reactionOp("$two", "z"))
	want := []state.Reaction{{Key: "x", Count: 2}, {Key: "a", Reacted: true}, {Key: "b", Reacted: true}}
	for range 4 {
		if got := reactions.Get(); !slices.Equal(got, want) || reads != 1 {
			t.Fatalf("reactions = %+v, reads = %d, want %+v in one read", got, reads, want)
		}
	}
	finish()
	if got := reactions.Get(); !slices.Equal(got, want[:2]) || reads != 2 {
		t.Fatalf("after finishing reaction: %+v, reads = %d", got, reads)
	}
	slot.Set(&state.Message{EventID: "$two"})
	if got := reactions.Get(); len(got) != 1 || got[0].Key != "z" || reads != 3 {
		t.Fatalf("recycled row: %+v, reads = %d", got, reads)
	}
	slot.Set(&state.Message{EventID: "$two", IsIgnored: true})
	if got := reactions.Get(); len(got) != 0 {
		t.Fatalf("ignored row: %+v", got)
	}
}

func TestMessageRowLazyLanguageBindings(t *testing.T) {
	stubMediaSupport(t)
	const room = id.RoomID("!room:example.org")
	plain := &state.Message{RoomID: room, EventID: "$plain", Body: "Hello"}
	voice := &state.Message{
		RoomID: room, EventID: "$voice", IsVoice: true, MsgType: string(event.MsgAudio),
		MediaMXC: "mxc://example.org/voice", MediaMime: "audio/ogg", Body: "voice.ogg", MediaFilename: "voice.ogg",
	}
	app := &App{}
	app.translator = newTestMessageTranslator()
	var slot *core.Signal[*state.Message]
	var translated messageTranslation
	var transcript messageTranscription
	ui := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		app.rootCx = cx
		app.initTranslation(cx, config.TranslationPrefs{Enabled: true, TargetLanguage: "fr"})
		app.initTranscription(cx, config.TranscriptionPrefs{Enabled: true})
		slot = core.NewSignal(cx, plain)
		readTranslation := app.bindRowTranslation(cx, slot.Get)
		readTranscript := app.bindRowTranscription(cx, slot.Get)
		cx.Effect(func() { translated, transcript = readTranslation(), readTranscript() })
		return core.View{}
	})
	ui.Settle()
	if len(app.translations) != 0 || len(app.transcriptions) != 0 || !translated.Hidden || !transcript.Hidden {
		t.Fatal("idle text allocated event signals or showed a result")
	}
	slot.Set(voice)
	ui.Settle()
	signal := app.transcriptions[transcriptionMessageRef(voice)]
	if signal == nil || len(app.transcriptions) != 1 || len(app.translations) != 0 {
		t.Fatal("voice row should only bind transcription")
	}
	signal.Set(messageTranscription{
		FileKey: media.FileKey(voice.MediaMXC, voice.MediaFile), Language: app.transcriptionPrefs.Get().Language, Text: "Meet at three",
	})
	ui.Settle()
	if transcript.Text != "Meet at three" {
		t.Fatalf("transcript = %+v", transcript)
	}
	slot.Set(&state.Message{RoomID: room, EventID: voice.EventID, IsRedacted: true})
	ui.Settle()
	if !transcript.Hidden || signal.Get().Text != "" {
		t.Fatal("redacted voice message kept its transcript")
	}
	slot.Set(plain)
	ui.Settle()
	if !transcript.Hidden || len(app.transcriptions) != 1 || len(app.translations) != 0 {
		t.Fatal("recycled text row kept the previous result or allocated an idle signal")
	}
	app.translationFor(plain).Set(messageTranslation{Body: plain.Body, Format: translation.TextPlain, Target: "fr", Text: "Bonjour"})
	ui.Settle()
	if translated.Text != "Bonjour" || len(app.translations) != 1 {
		t.Fatalf("manual translation did not wake the row: %+v", translated)
	}
	slot.Set(&state.Message{RoomID: room, EventID: plain.EventID, IsRedacted: true})
	ui.Settle()
	if !translated.Hidden || app.translationFor(plain).Get().Text != "" || len(app.transcriptions) != 1 {
		t.Fatal("redacted row retained a translation or bound transcription")
	}
}
