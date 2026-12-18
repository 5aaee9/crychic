// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"crychic/internal/hicli/cmdspec"
	"crychic/internal/hicli/database"
	"crychic/internal/hicli/jsoncmd"
	"github.com/tidwall/gjson"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/event/cmdschema"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

func TestGomuksCommandCatalog(t *testing.T) {
	t.Parallel()
	want := []string{"alias add", "alias del", "converttodm", "converttoroom", "poll", "powerlevel", "raw", "rawstate", "redact", "unencryptedraw"}
	var names []string
	for _, cmd := range GomuksCommands() {
		if !cmd.IsBuiltin() || cmd.Bot != cmdspec.FakeGomuksSender {
			t.Fatalf("%s not marked local", cmd.Command)
		}
		names = append(names, cmd.Command)
	}
	if !slices.Equal(names, want) {
		t.Fatalf("local commands = %v, want %v", names, want)
	}
}

func TestGomuksArguments(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ input, name, key, value string }{
		{"/alias add here", "alias add", "name", "here"},
		{"/alias create here", "alias add", "name", "here"},
		{"/alias del here", "alias del", "name", "here"},
		{"/alias rm here", "alias del", "name", "here"},
		{"/alias remove here", "alias del", "name", "here"},
		{"/alias delete here", "alias del", "name", "here"},
		{"/converttodm", "converttodm", "", ""},
		{"/converttodm @bob:example.org", "converttodm", "other_user", "@bob:example.org"},
		{"/converttoroom", "converttoroom", "", ""},
		{`/poll "Which one?" 1 <red "dark blue">`, "poll", "options.1", "dark blue"},
		{"/powerlevel @bob:example.org 50", "powerlevel", "value", "50"},
		{`/raw m.room.message {"body":"hi there"}`, "raw", "json", `{"body":"hi there"}`},
		{`/rawstate m.room.name "" {"name":"hi"}`, "rawstate", "state_key", ""},
		{"/redact $id no spam", "redact", "reason", "no spam"},
		{"/redact https://matrix.to/#/!r:example.org/$id", "redact", "event_id", "https://matrix.to/#/!r:example.org/$id"},
		{"/unencryptedraw example.test {}", "unencryptedraw", "event_type", "example.test"},
	} {
		content, err := matchBotCommand(GomuksCommands(), tc.input)
		if err != nil || content == nil || content.MSC4391BotCommand.Command != tc.name {
			t.Fatalf("%s: %+v, %v", tc.input, content, err)
		}
		if tc.key != "" {
			got := gjson.GetBytes(content.MSC4391BotCommand.Arguments, tc.key)
			if !got.Exists() || got.String() != tc.value {
				t.Errorf("%s: %s = %s, want %q", tc.input, tc.key, got.Raw, tc.value)
			}
		}
	}
	svc := newBotCommandTestService()
	for _, input := range []string{
		"/alias add", "/alias del", "/converttodm not-an-id", "/converttoroom @bob:example.org",
		"/poll question 1", "/poll question many red blue", "/powerlevel kick high",
		"/raw", "/rawstate m.room.name", "/redact not-an-id", "/unencryptedraw",
	} {
		var argErr *BotCommandError
		if _, err := svc.PrepareSlashCommand(testBotRoom, input, Relation{}); !errors.As(err, &argErr) || argErr.Kind != BotCmdErrArgs || !argErr.Command.IsBuiltin() {
			t.Errorf("%q: expected local argument error, got %v", input, err)
		}
	}
}

func TestUpgradeRoomCommand(t *testing.T) {
	t.Parallel()
	svc := newHicliTestService(t, http.NotFoundHandler())
	const bot id.UserID = "@bot:example.org"
	setTestMembership(svc, bot, event.MembershipJoin)
	cmd := &cmdschema.EventContent{Command: "upgraderoom"}
	applyTestState(svc, event.StateMSC4391BotCommand, bot, cmd.StateKey(bot), botCommandContent(t, cmd))
	if _, err := svc.PrepareSlashCommand("", "/upgraderoom", Relation{}); !errors.Is(err, ErrNoRoomSelected) {
		t.Fatalf("without room: %v", err)
	}
	var usage *CommandError
	if _, err := svc.PrepareSlashCommand(testBotRoom, "/upgraderoom 12", Relation{}); !errors.As(err, &usage) || usage.Kind != CmdErrUsage {
		t.Fatalf("with args: %v", err)
	}
	result, err := svc.ExecuteSlashCommand(t.Context(), testBotRoom, "/upgraderoom", Relation{})
	if err != nil || !result.Handled || !result.OpenUpgradeRoom {
		t.Fatalf("upgrade action: %+v, %v", result, err)
	}
}

func TestGomuksReplyNoticeStaysLocal(t *testing.T) {
	t.Parallel()
	const path = "/_matrix/client/v3/directory/room/#new:example.org"
	svc := newHicliTestService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut || r.URL.Path != path {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		_, _ = io.WriteString(w, "{}")
	}))
	changes := 0
	svc.onChange = func() { changes++ }
	rel := Relation{ReplyTo: &state.ReplyRef{Sender: "@alice:example.org", EventID: "$reply"}}
	result, err := svc.ExecuteSlashCommand(t.Context(), testBotRoom, "/alias create new", rel)
	if err != nil || !result.Handled || result.LocalNotice != "Created alias #new:example.org" {
		t.Fatalf("alias action: %+v, %v", result, err)
	}
	if changes != 0 || len(svc.store.Timelines[testBotRoom]) != 0 || len(svc.store.ReadPositions) != 0 {
		t.Fatalf("local response touched store: changes=%d", changes)
	}
	fake := database.MakeFakeEvent(testBotRoom, "<code>foo</code> &amp; &lt;bar&gt;")
	if got := commandNotice(fake); got != "foo & <bar>" {
		t.Fatalf("notice = %q", got)
	}
}

func TestGomuksRedactUsesEventID(t *testing.T) {
	t.Parallel()
	svc := newHicliTestService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Reason string `json:"reason"`
		}
		if err := json.UnmarshalRead(r.Body, &request); err != nil || request.Reason != "no spam" || !strings.Contains(r.URL.Path, "/redact/$target/") {
			t.Errorf("redaction: %s, %+v, %v", r.URL.Path, request, err)
		}
		_, _ = io.WriteString(w, `{"event_id":"$sent"}`)
	}))
	for _, target := range []string{"$target", "https://matrix.to/#/!room:example.org/$target"} {
		result, err := svc.ExecuteSlashCommand(t.Context(), testBotRoom, "/redact "+target+" no spam", Relation{})
		if err != nil || !result.Handled || result.LocalNotice != "" {
			t.Fatalf("redaction: %+v, %v", result, err)
		}
	}
}

func TestGomuksPowerLevelMissingState(t *testing.T) {
	t.Parallel()
	svc := newHicliTestService(t, http.NotFoundHandler())
	if _, err := svc.ExecuteSlashCommand(t.Context(), testBotRoom, "/powerlevel invite 10", Relation{}); err == nil {
		t.Fatal("accepted power level change with missing local state")
	}
}

func TestGomuksPollIsDisclosed(t *testing.T) {
	t.Parallel()
	sent := make(chan []byte, 1)
	svc := newHicliTestService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/send/") {
			body, _ := io.ReadAll(r.Body)
			sent <- body
		}
		_, _ = io.WriteString(w, `{"event_id":"$sent"}`)
	}))
	if err := svc.client.DB.Room.CreateRow(t.Context(), testBotRoom); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ExecuteSlashCommand(t.Context(), testBotRoom, "/poll Lunch? 1 pizza sushi", Relation{}); err != nil {
		t.Fatal(err)
	}
	select {
	case body := <-sent:
		if poll := parsePollStart(event.EventUnstablePollStart.Type, body); poll == nil || !poll.Disclosed {
			t.Fatalf("poll = %+v from %s", poll, body)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("poll was not sent")
	}
}

func TestGomuksCommandPrecedenceAndLocalEcho(t *testing.T) {
	t.Parallel()
	const bot id.UserID = "@bot:example.org"
	for _, tc := range []struct{ text, eventType, bot string }{
		{`/raw m.room.message {"msgtype":"m.text","body":"hi"}`, "m.room.message", ""},
		{`/unencryptedraw m.room.message {"msgtype":"m.text","body":"hi"}`, "m.room.message", ""},
		{"/poll Choose 1 red blue", event.EventUnstablePollStart.Type, ""},
		{"/poll@bot:example.org", "m.room.message", "poll"},
		{"/upgraderoom@bot:example.org", "m.room.message", "upgraderoom"},
	} {
		t.Run(tc.text, func(t *testing.T) {
			release := make(chan struct{})
			complete := make(chan *jsoncmd.SendComplete, 1)
			svc := newHicliTestService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if !strings.Contains(r.URL.Path, "/send/") {
					_, _ = io.WriteString(w, "{}")
					return
				}
				var content event.MessageEventContent
				if err := json.UnmarshalRead(r.Body, &content); err != nil {
					t.Error(err)
				}
				if !strings.Contains(r.URL.Path, "/send/"+tc.eventType+"/") || content.RelatesTo == nil || content.RelatesTo.InReplyTo == nil || content.RelatesTo.InReplyTo.EventID != "$reply" {
					t.Errorf("wrong event type or lost reply: %s %+v", r.URL.Path, content.RelatesTo)
				}
				if tc.bot == "" {
					if content.MSC4391BotCommand != nil || content.Mentions.Has(cmdspec.FakeGomuksSender) {
						t.Errorf("leaked local command to room: %+v", content)
					}
				} else if content.MSC4391BotCommand == nil || content.MSC4391BotCommand.Command != tc.bot || !content.Mentions.Has(bot) {
					t.Errorf("missed explicit bot: %+v", content)
				}
				select {
				case <-release:
				case <-r.Context().Done():
					return
				case <-time.After(5 * time.Second):
					t.Error("local echo timed out")
				}
				_, _ = io.WriteString(w, `{"event_id":"$sent"}`)
			}))
			if err := svc.client.DB.Room.CreateRow(t.Context(), testBotRoom); err != nil {
				t.Fatal(err)
			}
			svc.client.EventHandler = func(evt any) {
				if sent, ok := evt.(*jsoncmd.SendComplete); ok {
					complete <- sent
				}
			}
			setTestMembership(svc, bot, event.MembershipJoin)
			for _, name := range []string{"poll", "upgraderoom"} {
				cmd := &cmdschema.EventContent{Command: name}
				applyTestState(svc, event.StateMSC4391BotCommand, bot, cmd.StateKey(bot), botCommandContent(t, cmd))
			}
			changes := 0
			svc.onChange = func() { changes++ }
			rel := Relation{ReplyTo: &state.ReplyRef{Sender: "@alice:example.org", EventID: "$reply"}}
			result, err := svc.ExecuteSlashCommand(t.Context(), testBotRoom, tc.text, rel)
			close(release)
			if err != nil || !result.Handled || result.LocalNotice != "" {
				t.Fatalf("command: %+v, %v", result, err)
			}
			select {
			case sent := <-complete:
				if sent.Error != nil {
					t.Fatal(sent.Error)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("no send completion")
			}
			messages := svc.store.Timelines[testBotRoom]
			if changes != 1 || len(messages) != 1 || !messages[0].IsPending {
				t.Fatalf("missing local echo: changes=%d messages=%+v", changes, messages)
			}
		})
	}
}
