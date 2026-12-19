// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"fmt"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/config/configtest"
	"crychic/internal/state"
)

func TestRoomTranslationPopoverTranslatesRoomAndSkipsOwnMessages(t *testing.T) {
	room := id.RoomID("!room-trans:example.org")
	now := time.Now()
	otherMsg := &state.Message{RoomID: room, EventID: "$other1", Sender: "@alice:example.org", SenderName: "Alice", Body: "おはようございます", Timestamp: now}
	ownMsg := &state.Message{RoomID: room, EventID: "$own1", Sender: "@me:example.org", SenderName: "Me", Body: "My own message", Timestamp: now.Add(time.Second)}
	store := state.NewStore()
	store.WithLock(func(st *state.Store) {
		st.Account.LoggedIn = true
		st.Account.Verified = true
		st.Account.UserID = "@me:example.org"
		st.Rooms[room] = &state.Room{ID: room, Name: "Japanese Chat"}
		st.UpsertMessageLocked(room, otherMsg)
		st.UpsertMessageLocked(room, ownMsg)
	})
	prefs := config.DefaultPreferences()
	prefs.Translation.Enabled = true
	prefs.Translation.TargetLanguage = "en"
	app := NewApp(config.Dirs{}, config.NewPrefsStore(nil, prefs), store)
	translator := &testMessageTranslator{calls: make(chan translationCall, 8), results: make(chan string, 8)}
	app.translator = translator
	app.SetInitialRoom(room)
	ui := nsgotest.Start(t, app.Root, nsgotest.Size(1100, 700))
	ui.Settle()

	// Open room translation popover from the header toolbar button.
	ui.Press("id:chat-room-translate")
	ui.Settle()
	ui.Find("id:room-translation-source")
	ui.Find("id:room-translation-target")

	// Choose Japanese as source language and Simplified Chinese as target language.
	ui.Press("id:room-translation-source")
	ui.Settle()
	ui.Press("text:日本語")
	ui.Settle()
	if got := app.roomTranslationPrefs(room).SourceLanguage; got != "ja" {
		t.Fatalf("room source language = %q, want ja", got)
	}

	// Verify popover stayed open (or re-open if menu closed it) and pick target language.
	if !ui.Exists("id:room-translation-target") {
		t.Fatal("selecting source language closed the room translation popover")
	}
	ui.Press("id:room-translation-target")
	ui.Settle()
	ui.Press("text:简体中文")
	ui.Settle()
	if got := app.roomTranslationPrefs(room).TargetLanguage; got != "zh-Hans" {
		t.Fatalf("room target language = %q, want zh-Hans", got)
	}
	if translator.closed.Load() {
		t.Fatal("changing room translation settings closed the shared translator")
	}

	// Trigger one-time room translation.
	ui.Press("id:room-translation-toggle")
	ui.Settle()

	select {
	case call := <-translator.calls:
		if call.message.EventID != "$other1" {
			t.Fatalf("translated event = %s, want $other1", call.message.EventID)
		}
		if call.request.Languages.Source != "ja" || call.request.Languages.Target != "zh-Hans" {
			t.Fatalf("languages = %+v, want ja -> zh-Hans", call.request.Languages)
		}
	case <-time.After(time.Second):
		t.Fatal("expected room translation request for other user's message")
	}
	translator.results <- "早上好"
	settleTranslation(t, ui, "text:早上好")

	// Own message must NOT be auto-translated.
	select {
	case call := <-translator.calls:
		t.Fatalf("own message was unexpectedly auto-translated: %+v", call)
	default:
	}

	// Incoming message from another user translates automatically while active.
	incoming := &state.Message{RoomID: room, EventID: "$other2", Sender: "@alice:example.org", SenderName: "Alice", Body: "元気ですか", Timestamp: now.Add(2 * time.Second)}
	store.WithLock(func(st *state.Store) { st.UpsertMessageLocked(room, incoming) })
	app.NotifyStateChanged()
	ui.Settle()
	select {
	case call := <-translator.calls:
		if call.message.EventID != "$other2" {
			t.Fatalf("incoming event = %s, want $other2", call.message.EventID)
		}
	case <-time.After(time.Second):
		t.Fatal("incoming message did not auto-translate")
	}
	translator.results <- "你好吗"
	settleTranslation(t, ui, "text:你好吗")

	// Manual right-click still translates own message on demand.
	ui.RightClick("text:My own message")
	ui.Settle()
	ui.Press("text:Translate")
	ui.Settle()
	select {
	case call := <-translator.calls:
		if call.message.EventID != "$own1" {
			t.Fatalf("manual own event = %s, want $own1", call.message.EventID)
		}
	case <-time.After(time.Second):
		t.Fatal("manual translation of own message failed")
	}
	translator.results <- "我自己的消息"
	settleTranslation(t, ui, "text:我自己的消息")

	// Stopping room translation hides translations in this room.
	ui.Press("id:chat-room-translate")
	ui.Settle()
	ui.Find("text:Stop translating")
	ui.Press("id:room-translation-toggle")
	ui.Settle()
	if ui.Exists("text:早上好") || ui.Exists("text:你好吗") {
		t.Fatal("stopping room translation left translations visible")
	}
	if ui.Exists("label:Show original") || ui.Exists("label:Show translation") {
		t.Fatal("stopping room translation left inline translation badges visible")
	}
}

func TestRoomTranslationAutoPersistsAndRestores(t *testing.T) {
	room := id.RoomID("!auto-room:example.org")
	dir := t.TempDir()
	now := time.Now()
	msg := &state.Message{RoomID: room, EventID: "$auto1", Sender: "@bob:example.org", SenderName: "Bob", Body: "Bonjour", Timestamp: now}

	// Session 1: enable persistent AutoTranslate for this room.
	prefs := config.DefaultPreferences()
	prefs.Translation.Enabled = true
	prefs.Translation.TargetLanguage = "en"
	prefsStore := configtest.PrefsStore(t, dir, prefs)
	store := state.NewStore()
	store.WithLock(func(st *state.Store) {
		st.Account.LoggedIn = true
		st.Account.Verified = true
		st.Account.UserID = "@me:example.org"
		st.Rooms[room] = &state.Room{ID: room, Name: "French Chat"}
		st.UpsertMessageLocked(room, msg)
	})
	accDir := t.TempDir()
	app1 := NewApp(config.Dirs{Config: dir}, prefsStore, store)
	app1.accountPrefsStore = configtest.AccountPrefsStore(t, accDir, "acc", config.DefaultAccountPreferences())
	tr1 := &testMessageTranslator{calls: make(chan translationCall, 4), results: make(chan string, 4)}
	app1.translator = tr1
	app1.SetInitialRoom(room)
	ui1 := nsgotest.Start(t, app1.Root, nsgotest.Size(1100, 700))
	ui1.Settle()

	ui1.Press("id:chat-room-translate")
	ui1.Settle()
	ui1.Press("role:switch")
	ui1.Settle()
	prefsStore.Flush()
	app1.accountPrefs().Flush()

	select {
	case call := <-tr1.calls:
		if call.message.EventID != "$auto1" {
			t.Fatalf("event = %s", call.message.EventID)
		}
	case <-time.After(time.Second):
		t.Fatal("enabling auto-translate did not trigger translation")
	}
	tr1.results <- "Hello"
	settleTranslation(t, ui1, "text:Hello")

	// Session 2: reload preferences from disk and verify room auto-translates immediately.
	reloaded := configtest.LoadPreferences(t, dir)
	reloadedAcc, err := config.OpenAccountPrefsStore(t.Context(), configtest.DB(t, accDir), "acc", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !reloadedAcc.TranslationRoom(string(room)).AutoTranslate {
		t.Fatalf("reloaded room prefs = %+v, want AutoTranslate=true", reloadedAcc.TranslationRooms())
	}
	app2 := NewApp(config.Dirs{Config: dir}, configtest.PrefsStore(t, dir, reloaded), store)
	app2.accountPrefsStore = reloadedAcc
	tr2 := &testMessageTranslator{calls: make(chan translationCall, 4), results: make(chan string, 4)}
	app2.translator = tr2
	app2.SetInitialRoom(room)
	ui2 := nsgotest.Start(t, app2.Root, nsgotest.Size(1100, 700))
	ui2.Settle()

	select {
	case call := <-tr2.calls:
		if call.message.EventID != "$auto1" {
			t.Fatalf("restored event = %s", call.message.EventID)
		}
	case <-time.After(time.Second):
		t.Fatal("reloaded room did not auto-translate on open")
	}
	tr2.results <- "Hello restored"
	settleTranslation(t, ui2, "text:Hello restored")
}

func TestRoomTranslationPopoverOpensSettingsWhenDisabled(t *testing.T) {
	room := id.RoomID("!disabled-room:example.org")
	store := state.NewStore()
	store.WithLock(func(st *state.Store) {
		st.Account.LoggedIn = true
		st.Account.Verified = true
		st.Account.UserID = "@me:example.org"
		st.Rooms[room] = &state.Room{ID: room, Name: "General"}
	})
	prefs := config.DefaultPreferences()
	prefs.Translation.Enabled = false
	app := NewApp(config.Dirs{}, config.NewPrefsStore(nil, prefs), store)
	app.SetInitialRoom(room)
	ui := nsgotest.Start(t, app.Root, nsgotest.Size(1100, 700))
	ui.Settle()

	ui.Press("id:chat-room-translate")
	ui.Settle()
	ui.Find("text:Message translation is turned off.")
	ui.Press("id:room-translation-open-settings")
	ui.Settle()
	if !app.settingsOpen.Get() || app.settingsTab.Get() != "translation" {
		t.Fatalf("settings open=%v tab=%q", app.settingsOpen.Get(), app.settingsTab.Get())
	}
}

func TestRoomTranslationTranslatesOnlyVisibleViewport(t *testing.T) {
	room := id.RoomID("!viewport-room:example.org")
	now := time.Now()
	store := state.NewStore()
	store.WithLock(func(st *state.Store) {
		st.Account.LoggedIn = true
		st.Account.Verified = true
		st.Account.UserID = "@me:example.org"
		st.Rooms[room] = &state.Room{ID: room, Name: "Long Room"}
		for i := range 120 {
			st.UpsertMessageLocked(room, &state.Message{
				RoomID:     room,
				EventID:    id.EventID(fmt.Sprintf("$m%03d", i)),
				Sender:     "@alice:example.org",
				SenderName: "Alice",
				Body:       fmt.Sprintf("Message number %d", i),
				Timestamp:  now.Add(time.Duration(i) * time.Second),
			})
		}
	})
	prefs := config.DefaultPreferences()
	prefs.Translation.Enabled = true
	prefs.Translation.TargetLanguage = "fr"
	app := NewApp(config.Dirs{}, config.NewPrefsStore(nil, prefs), store)
	translator := &testMessageTranslator{calls: make(chan translationCall, 140), results: make(chan string, 140)}
	app.translator = translator
	app.SetInitialRoom(room)
	ui := nsgotest.Start(t, app.Root, nsgotest.Size(1100, 700))
	ui.Settle()

	ui.Press("id:chat-room-translate")
	ui.Settle()
	ui.Press("id:room-translation-toggle")
	ui.Settle()

	seen := map[string]bool{}
	for {
		select {
		case call := <-translator.calls:
			seen[call.message.EventID] = true
			translator.results <- "ok"
		default:
			goto done
		}
	}
done:
	if !seen["$m119"] || seen["$m000"] || len(seen) >= 120 {
		t.Fatalf("translated %d/120 messages (latest=%v oldest=%v), want visible window only", len(seen), seen["$m119"], seen["$m000"])
	}
}
