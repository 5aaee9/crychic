// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package roomstate

import (
	"crychic/internal/hicli/database"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"testing"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/event/cmdschema"
	"maunium.net/go/mautrix/id"
)

func botCommandContent(t *testing.T, ec *cmdschema.EventContent) jsontext.Value {
	t.Helper()
	raw, err := json.Marshal(ec)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func banCommand() *cmdschema.EventContent {
	return &cmdschema.EventContent{
		Command: "ban",
		Parameters: []*cmdschema.Parameter{
			{Key: "target_room", Schema: cmdschema.PrimitiveTypeRoomID.Schema(), Description: event.MakeExtensibleText("The room ID")},
			{Key: "timeout_seconds", Schema: cmdschema.PrimitiveTypeInteger.Schema()},
			{Key: "apply_to_policy", Schema: cmdschema.PrimitiveTypeBoolean.Schema(), Optional: true},
			{Key: "target_users", Schema: cmdschema.Array(cmdschema.PrimitiveTypeUserID.Schema())},
		},
		Description: event.MakeExtensibleFormattedText("Ban users", "<b>Ban</b> users"),
	}
}

func TestParseBotCommandDescription(t *testing.T) {
	t.Parallel()
	const bot = id.UserID("@bot:example.org")
	ban := banCommand()
	dup := &cmdschema.EventContent{Command: "dup", Parameters: []*cmdschema.Parameter{
		{Key: "a", Schema: cmdschema.PrimitiveTypeString.Schema()},
		{Key: "a", Schema: cmdschema.PrimitiveTypeString.Schema()},
	}}
	nestedArray := jsontext.Value(`{"command":"nest","parameters":[{"key":"a","schema":{"schema_type":"array","items":{"schema_type":"array","items":{"schema_type":"primitive","type":"string"}}}}]}`)
	nestKey := (&cmdschema.EventContent{Command: "nest"}).StateKey(bot)
	tests := []struct {
		name     string
		stateKey string
		content  jsontext.Value
		ok       bool
	}{
		{"valid", ban.StateKey(bot), botCommandContent(t, ban), true},
		{"state key of another bot", ban.StateKey("@other:example.org"), botCommandContent(t, ban), false},
		{"state key of another command", (&cmdschema.EventContent{Command: "kick"}).StateKey(bot), botCommandContent(t, ban), false},
		{"duplicate parameter keys", dup.StateKey(bot), botCommandContent(t, dup), false},
		{"array of arrays", nestKey, nestedArray, false},
		{"redacted", ban.StateKey(bot), jsontext.Value(`{}`), false},
		{"not JSON", ban.StateKey(bot), jsontext.Value(`{`), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ec, ok := parseBotCommandDescription(bot, tt.stateKey, tt.content)
			if ok != tt.ok {
				t.Fatalf("ok = %v, want %v", ok, tt.ok)
			}
			if ok && ec.Command != "ban" {
				t.Fatalf("command = %q", ec.Command)
			}
		})
	}
}

func TestBotCommandRedactionTargetsCurrentEvent(t *testing.T) {
	t.Parallel()
	const bot = id.UserID("@bot:example.org")
	const room = id.RoomID("!room:example.org")
	c := newTestCache(nil)
	cmd := &cmdschema.EventContent{Command: "gif"}
	key := cmd.StateKey(bot)
	c.botCommands.apply(room, &database.Event{ID: "$new", Sender: bot, StateKey: &key, Content: botCommandContent(t, cmd)})
	c.SetMember(room, bot, Member{Membership: "join"}, false)
	c.botCommands.redact(room, "$old")
	if len(c.BotCommands(room)) != 1 {
		t.Fatal("old redaction removed current command")
	}
	c.botCommands.redact(room, "$new")
	if len(c.BotCommands(room)) != 0 {
		t.Fatal("redacted command remains")
	}
}
