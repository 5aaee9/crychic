// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"errors"
	"testing"

	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/event/cmdschema"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

func testBanCommand(bot id.UserID) matrix.BotCommand {
	return matrix.BotCommand{Bot: bot, EventContent: &cmdschema.EventContent{
		Command: "ban",
		Parameters: []*cmdschema.Parameter{
			{Key: "target_room", Schema: cmdschema.PrimitiveTypeRoomID.Schema()},
			{Key: "apply_to_policy", Schema: cmdschema.PrimitiveTypeBoolean.Schema(), Optional: true},
			{Key: "reason", Schema: cmdschema.PrimitiveTypeString.Schema(), Optional: true},
			{Key: "target_users", Schema: cmdschema.Array(cmdschema.PrimitiveTypeUserID.Schema())},
		},
	}}
}

func TestBotCommandUsage(t *testing.T) {
	got := botCommandUsage(testBanCommand("@bot:example.org"))
	const want = "[--apply_to_policy] [--reason={reason}] {target_room} <{target_users…}>"
	if got != want {
		t.Fatalf("usage = %q, want %q", got, want)
	}
}

func TestBotCommandErrors(t *testing.T) {
	ban := testBanCommand("@bot:example.org")
	en, zh := locales.In("en"), locales.In("zh-Hans")
	argsErr := &matrix.BotCommandError{Kind: matrix.BotCmdErrArgs, Command: ban, Err: errors.New("failed to parse target_room")}
	if got := formatMatrixError(en, argsErr); got != "Usage: /ban@bot:example.org [--apply_to_policy] [--reason={reason}] {target_room} <{target_users…}>" {
		t.Fatalf("en args err = %q", got)
	}
	ambiguous := &matrix.BotCommandError{Kind: matrix.BotCmdErrAmbiguous, Command: ban, Bots: []id.UserID{"@bot:example.org", "@other:example.org"}}
	if got := formatMatrixError(en, ambiguous); got != "Several bots offer /ban. Name one, as in /ban@bot:example.org" {
		t.Fatalf("en ambiguous err = %q", got)
	}
	if got := formatMatrixError(zh, ambiguous); got != "多个机器人提供 /ban，请指明其中一个，例如 /ban@bot:example.org" {
		t.Fatalf("zh ambiguous err = %q", got)
	}
}

func TestBotCommandSuggestions(t *testing.T) {
	const alpha, beta = id.UserID("@alpha:example.org"), id.UserID("@beta:example.org")
	rid := id.RoomID("!bots:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "BotRoom"}
		s.Members[rid] = []state.Member{
			{UserID: alpha, DisplayName: "Alpha Bot", Abbr: "AB"},
			{UserID: beta, DisplayName: "Beta Bot", Abbr: "BB"},
		}
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	cmds := []matrix.BotCommand{
		testBanCommand(alpha),
		{Bot: alpha, EventContent: &cmdschema.EventContent{Command: "gif", Description: event.MakeExtensibleText("Find a GIF"),
			Parameters: []*cmdschema.Parameter{{Key: "search", Schema: cmdschema.PrimitiveTypeString.Schema()}}}},
		{Bot: beta, EventContent: &cmdschema.EventContent{Command: "gif"}},
		{Bot: alpha, EventContent: &cmdschema.EventContent{Command: "rooms add"}},
	}
	a.botCommandsFn = func(room id.RoomID) []matrix.BotCommand {
		if room != rid {
			t.Fatalf("bot commands asked for %s", room)
		}
		return cmds
	}
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	app.Advance(0)

	accept := func(typed string, tabs int) string {
		t.Helper()
		a.composer.text.Set("")
		app.Advance(0)
		app.Type("text:Message BotRoom", typed)
		app.Advance(0)
		if len(app.Query("id:composer-suggest-popup")) != 1 {
			t.Fatalf("no suggestions for %q", typed)
		}
		for range tabs {
			app.Key("tab")
			app.Advance(0)
		}
		app.Key("enter")
		app.Advance(0)
		return a.composer.text.Get()
	}

	app.Type("text:Message BotRoom", "/gi")
	app.Advance(0)
	if n := len(app.Query("label:/gif")); n != 2 {
		t.Fatalf("/gif rows = %d, want one per bot", n)
	}
	requireTexts(t, app, "{search}", "Alpha Bot · Find a GIF", "Beta Bot")

	if got := accept("/gi", 0); got != "/gif@alpha:example.org " {
		t.Fatalf("shared command inserted %q, want it to name the bot", got)
	}
	if got := accept("/rooms a", 0); got != "/rooms add " {
		t.Fatalf("unique command inserted %q", got)
	}
	// The built-in /ban comes first; the bot's /ban names the bot.
	if got := accept("/ban", 0); got != "/ban " {
		t.Fatalf("built-in /ban inserted %q", got)
	}
	if got := accept("/ban", 1); got != "/ban@alpha:example.org " {
		t.Fatalf("bot /ban inserted %q", got)
	}
	a.composer.text.Set("")
	app.Advance(0)
	app.Type("text:Message BotRoom", "/gi")
	app.Advance(0)
	app.Key("tab")
	app.Advance(0)
	cmds = append([]matrix.BotCommand{{Bot: alpha, EventContent: &cmdschema.EventContent{Command: "giant"}}}, cmds...)
	a.NotifyStateChanged()
	app.Advance(0)
	app.Key("enter")
	app.Advance(0)
	if got := a.composer.text.Get(); got != "/gif@beta:example.org " {
		t.Fatalf("selection changed after refresh: %q", got)
	}
	a.composer.text.Set("")
	app.Advance(0)
	app.Type("text:Message BotRoom", "/gi")
	app.Advance(0)
	cmds = nil
	a.NotifyStateChanged()
	app.Advance(0)
	if got := len(app.Query("label:/gif")); got != 0 {
		t.Fatalf("deleted commands remain: %d", got)
	}
}

func TestLocalGomuksCommandsInAutocompleteAndErrors(t *testing.T) {
	en := locales.In("en")
	for _, cmd := range matrix.GomuksCommands() {
		err := &matrix.BotCommandError{Kind: matrix.BotCmdErrArgs, Command: cmd, Err: errors.New("bad args")}
		msg := formatMatrixError(en, err)
		if contains := string(cmd.Bot); contains != "" && msg != "" && len(msg) > 0 {
			if got := botCommandInsert(cmd, false); got == "/"+cmd.Command+string(cmd.Bot)+" " {
				t.Fatalf("builtin command %q leaked bot suffix in insert: %q", cmd.Command, got)
			}
		}
		if msg != "" && (msg[len(msg)-1] == ' ' || msg == "Usage: /"+cmd.Command+string(cmd.Bot)) {
			t.Fatalf("unexpected usage error for %q: %q", cmd.Command, msg)
		}
		if cmd.Command == "converttoroom" && msg != "Usage: /converttoroom" {
			t.Fatalf("converttoroom usage err = %q, want %q", msg, "Usage: /converttoroom")
		}
		if cmd.Command == "poll" && msg == "Usage: /poll@gomuks "+botCommandUsage(cmd) {
			t.Fatalf("poll usage err leaked @gomuks: %q", msg)
		}
	}

	// A room bot offering a command that collides with a local command must qualify its bot ID.
	botPoll := matrix.BotCommand{Bot: "@pollbot:example.org", EventContent: &cmdschema.EventContent{Command: "poll"}}
	if got := botCommandInsert(botPoll, false); got != "/poll@pollbot:example.org " {
		t.Fatalf("colliding bot /poll insert = %q, want qualified bot ID", got)
	}
	botAliasAdd := matrix.BotCommand{Bot: "@helper:example.org", EventContent: &cmdschema.EventContent{Command: "alias add"}}
	if got := botCommandInsert(botAliasAdd, false); got != "/alias add@helper:example.org " {
		t.Fatalf("colliding bot /alias add insert = %q, want qualified bot ID", got)
	}

	rid := id.RoomID("!localcmd:example.org")
	st := loggedInStoreForI18nTest()
	st.WithLock(func(s *state.Store) {
		s.Rooms[rid] = &state.Room{ID: rid, Name: "CmdRoom"}
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	app.Advance(0)

	app.Type("text:Message CmdRoom", "/alias")
	app.Advance(0)
	app.Find("label:/alias add")
	app.Find("label:/alias del")
	for _, txt := range app.Texts() {
		if txt == "@gomuks" {
			t.Fatalf("autocomplete exposed internal @gomuks sender in %v", app.Texts())
		}
	}
	app.Key("enter")
	app.Advance(0)
	if got := a.composer.text.Get(); got != "/alias add " {
		t.Fatalf("/alias add inserted %q, want %q", got, "/alias add ")
	}
}
