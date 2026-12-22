// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli/database"
	"crychic/internal/matrix/mxerr"
	"crychic/internal/state"
)

func TestFuduSelectsLastEvent(t *testing.T) {
	t.Parallel()
	roomID := id.RoomID("!room:example.org")
	self := id.UserID("@me:example.org")
	alice := id.UserID("@alice:example.org")
	bob := id.UserID("@bob:example.org")
	svc := &Service{store: state.NewStore()}
	svc.store.WithLock(func(st *state.Store) {
		st.Account.UserID = self
		st.Timelines[roomID] = []*state.Message{
			{EventID: "$old", RoomID: roomID, Sender: alice, MsgType: string(event.MsgText), Body: "old"},
			{EventID: "$self", RoomID: roomID, Sender: self, MsgType: string(event.MsgText), Body: "mine"},
			{EventID: "$image", RoomID: roomID, Sender: alice, MsgType: string(event.MsgImage), Body: "pic.png", MediaMXC: "mxc://example.org/pic"},
			{EventID: "$redacted", RoomID: roomID, Sender: alice, MsgType: string(event.MsgText), Body: "gone", IsRedacted: true},
			{EventID: "$status", RoomID: roomID, Sender: alice, IsStatus: true},
			{EventID: "$pending", RoomID: roomID, Sender: bob, MsgType: string(event.MsgText), Body: "sending", IsPending: true},
			{EventID: "$formatted", RoomID: roomID, Sender: bob, MsgType: string(event.MsgText), Body: "bold text", FormattedBody: "<b>bold text</b>"},
			{EventID: "$notice", RoomID: roomID, Sender: bob, MsgType: string(event.MsgNotice), Body: "notice"},
			{EventID: "$emote", RoomID: roomID, Sender: bob, MsgType: string(event.MsgEmote), Body: "dances"},
		}
	})
	if eventID, ok := svc.lastFuduEvent(roomID, ""); !ok || eventID != "$formatted" {
		t.Fatalf("event = %q, ok=%v; want $formatted", eventID, ok)
	}

	// The user's own repeatable messages are repeated too.
	svc.store.WithLock(func(st *state.Store) {
		st.Timelines[roomID] = []*state.Message{
			{EventID: "$self", RoomID: roomID, Sender: self, MsgType: string(event.MsgText), Body: "mine"},
		}
	})
	if eventID, ok := svc.lastFuduEvent(roomID, ""); !ok || eventID != "$self" {
		t.Fatalf("own event = %q, ok=%v; want $self", eventID, ok)
	}

	// In a thread, the thread timeline is searched instead of the main timeline.
	root := id.EventID("$root")
	svc.store.WithLock(func(st *state.Store) {
		st.OpenThreadLocked(roomID, root)
		st.UpsertThreadMessageLocked(roomID, &state.Message{EventID: root, RoomID: roomID, Sender: alice, MsgType: string(event.MsgText), Body: "root", Timestamp: time.Unix(1, 0)})
		st.UpsertThreadMessageLocked(roomID, &state.Message{EventID: "$reply", RoomID: roomID, Sender: bob, MsgType: string(event.MsgText), Body: "waves", ThreadRoot: root, Timestamp: time.Unix(2, 0)})
		st.UpsertThreadMessageLocked(roomID, &state.Message{EventID: "$emote", RoomID: roomID, Sender: bob, MsgType: string(event.MsgEmote), Body: "dances", ThreadRoot: root, Timestamp: time.Unix(3, 0)})
	})
	if eventID, ok := svc.lastFuduEvent(roomID, root); !ok || eventID != "$reply" {
		t.Fatalf("thread event = %q, ok=%v; want $reply", eventID, ok)
	}

	// An empty or unloaded thread must not fall back to the main timeline.
	if eventID, ok := svc.lastFuduEvent(roomID, "$missing-thread"); ok || eventID != "" {
		t.Fatalf("unloaded thread event = %q, ok=%v; want none", eventID, ok)
	}
	svc.store.WithLock(func(st *state.Store) {
		st.OpenThreadLocked(roomID, "$empty-thread")
	})
	if eventID, ok := svc.lastFuduEvent(roomID, "$empty-thread"); ok || eventID != "" {
		t.Fatalf("empty thread event = %q, ok=%v; want none", eventID, ok)
	}
}

func putFuduTestEvent(svc *Service, rowID database.EventRowID, ev *database.Event) {
	svc.mu.Lock()
	defer svc.mu.Unlock()
	svc.eventCache.Put(rowID, ev)
}

func TestFuduCommand(t *testing.T) {
	t.Parallel()
	roomID := id.RoomID("!room:example.org")
	self := id.UserID("@me:example.org")
	alice := id.UserID("@alice:example.org")
	sent := make(chan map[string]jsontext.Value, 1)
	sentPath := make(chan string, 1)
	svc := newHicliTestService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "/send/") {
			var content map[string]jsontext.Value
			if err := json.UnmarshalRead(r.Body, &content); err != nil {
				t.Error(err)
			}
			sent <- content
			sentPath <- r.URL.Path
			_, _ = io.WriteString(w, `{"event_id":"$fudu"}`)
			return
		}
		_, _ = io.WriteString(w, `{}`)
	}))
	if err := svc.client.DB.Room.CreateRow(context.Background(), roomID); err != nil {
		t.Fatal(err)
	}
	svc.client.EventHandler = func(any) {}
	rawContent := jsontext.Value(`{"msgtype":"m.text","body":"mine","format":"org.matrix.custom.html","formatted_body":"<b>mine</b>","com.example.extra":{"a":1}}`)
	putFuduTestEvent(svc, 1, &database.Event{
		RowID: 1, ID: "$self", RoomID: roomID, Sender: self, Type: event.EventMessage.Type, Content: rawContent,
	})
	svc.store.WithLock(func(st *state.Store) {
		st.Account.UserID = self
		st.Rooms[roomID] = &state.Room{ID: roomID}
		st.Timelines[roomID] = []*state.Message{
			{EventID: "$old", RoomID: roomID, Sender: alice, MsgType: string(event.MsgText), Body: "old"},
			{EventID: "$notice", RoomID: roomID, Sender: alice, MsgType: string(event.MsgNotice), Body: "notice body"},
			{EventID: "$emote", RoomID: roomID, Sender: alice, MsgType: string(event.MsgEmote), Body: "dances"},
			{EventID: "$self", RoomID: roomID, Sender: self, MsgType: string(event.MsgText), Body: "mine"},
		}
	})

	var usage *CommandError
	if _, err := svc.PrepareSlashCommand(roomID, "/fudu extra", Relation{}); !errors.As(err, &usage) || usage.Kind != CmdErrUsage {
		t.Fatalf("with args: %v", err)
	}
	if _, err := svc.PrepareSlashCommand("", "/fudu", Relation{}); !errors.Is(err, mxerr.ErrNoRoomSelected) {
		t.Fatalf("without room: %v", err)
	}
	res, err := svc.ExecuteSlashCommand(context.Background(), roomID, "/fudu", Relation{})
	if err != nil || !res.Handled {
		t.Fatalf("/fudu: %+v, %v", res, err)
	}
	select {
	case content := <-sent:
		if path := <-sentPath; !strings.Contains(path, "/send/m.room.message/") {
			t.Fatalf("path = %q, want m.room.message", path)
		}
		for _, key := range []string{"msgtype", "body", "format", "formatted_body", "com.example.extra"} {
			if string(content[key]) != string(mustFuduJSONField(t, rawContent, key)) {
				t.Fatalf("%s = %s, want raw %s", key, content[key], mustFuduJSONField(t, rawContent, key))
			}
		}
	case <-time.After(5 * time.Second):
		t.Fatal("message send timed out")
	}

	svc.store.WithLock(func(st *state.Store) {
		st.Timelines[roomID] = []*state.Message{
			{EventID: "$notice", RoomID: roomID, Sender: alice, MsgType: string(event.MsgNotice), Body: "notice"},
			{EventID: "$redacted", RoomID: roomID, Sender: self, MsgType: string(event.MsgText), Body: "gone", IsRedacted: true},
			{EventID: "$status", RoomID: roomID, Sender: self, IsStatus: true},
			{EventID: "$pending", RoomID: roomID, Sender: self, MsgType: string(event.MsgText), Body: "sending", IsPending: true},
		}
	})
	if _, err := svc.PrepareSlashCommand(roomID, "/fudu", Relation{}); !errors.Is(err, ErrNothingToRepeat) {
		t.Fatalf("nothing to repeat: %v", err)
	}
}

func mustFuduJSONField(t *testing.T, raw jsontext.Value, key string) jsontext.Value {
	t.Helper()
	var fields map[string]jsontext.Value
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	return fields[key]
}

func TestFuduRepeatsSticker(t *testing.T) {
	t.Parallel()
	roomID := id.RoomID("!room:example.org")
	self := id.UserID("@me:example.org")
	alice := id.UserID("@alice:example.org")
	sent := make(chan map[string]jsontext.Value, 1)
	sentPath := make(chan string, 1)
	svc := newHicliTestService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "/send/") {
			var content map[string]jsontext.Value
			if err := json.UnmarshalRead(r.Body, &content); err != nil {
				t.Error(err)
			}
			sent <- content
			sentPath <- r.URL.Path
			_, _ = io.WriteString(w, `{"event_id":"$fuduSticker"}`)
			return
		}
		_, _ = io.WriteString(w, `{}`)
	}))
	if err := svc.client.DB.Room.CreateRow(context.Background(), roomID); err != nil {
		t.Fatal(err)
	}
	svc.client.EventHandler = func(any) {}
	rawContent := jsontext.Value(`{"body":"cat","url":"mxc://example.org/cat","info":{"mimetype":"image/png","w":32,"h":48,"size":123,"blurhash":"abc"},"com.example.extra":"kept"}`)
	putFuduTestEvent(svc, 1, &database.Event{
		RowID: 1, ID: "$sticker", RoomID: roomID, Sender: alice, Type: event.EventSticker.Type, Content: rawContent,
	})
	svc.store.WithLock(func(st *state.Store) {
		st.Account.UserID = self
		st.Rooms[roomID] = &state.Room{ID: roomID}
		st.Timelines[roomID] = []*state.Message{{
			EventID: "$sticker", RoomID: roomID, Sender: alice, IsSticker: true, Body: "cat",
			MediaMXC: "mxc://example.org/cat", MediaMime: "image/png", MediaWidth: 32, MediaHeight: 48, MediaSize: 123,
		}}
	})
	res, err := svc.ExecuteSlashCommand(context.Background(), roomID, "/fudu", Relation{})
	if err != nil || !res.Handled {
		t.Fatalf("/fudu sticker: %+v, %v", res, err)
	}
	select {
	case content := <-sent:
		if path := <-sentPath; !strings.Contains(path, "/send/m.sticker/") {
			t.Fatalf("path = %q, want m.sticker", path)
		}
		for _, key := range []string{"body", "url", "info", "com.example.extra"} {
			if string(content[key]) != string(mustFuduJSONField(t, rawContent, key)) {
				t.Fatalf("%s = %s, want raw %s", key, content[key], mustFuduJSONField(t, rawContent, key))
			}
		}
	case <-time.After(5 * time.Second):
		t.Fatal("sticker send timed out")
	}
}

func TestFuduUsesEditedContent(t *testing.T) {
	t.Parallel()
	roomID := id.RoomID("!room:example.org")
	self := id.UserID("@me:example.org")
	sent := make(chan map[string]jsontext.Value, 1)
	svc := newHicliTestService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "/send/") {
			var content map[string]jsontext.Value
			if err := json.UnmarshalRead(r.Body, &content); err != nil {
				t.Error(err)
			}
			sent <- content
			_, _ = io.WriteString(w, `{"event_id":"$fudu"}`)
			return
		}
		_, _ = io.WriteString(w, `{}`)
	}))
	if err := svc.client.DB.Room.CreateRow(context.Background(), roomID); err != nil {
		t.Fatal(err)
	}
	svc.client.EventHandler = func(any) {}
	putFuduTestEvent(svc, 1, &database.Event{
		RowID: 1, ID: "$edited", RoomID: roomID, Sender: self, Type: event.EventMessage.Type,
		Content: jsontext.Value(`{"msgtype":"m.text","body":"old"}`), LastEditRowID: 2,
	})
	putFuduTestEvent(svc, 2, &database.Event{
		RowID: 2, ID: "$edit", RoomID: roomID, Sender: self, Type: event.EventMessage.Type,
		Content: jsontext.Value(`{"msgtype":"m.text","body":"* new","m.new_content":{"msgtype":"m.text","body":"new","format":"org.matrix.custom.html","formatted_body":"<b>new</b>"},"m.relates_to":{"rel_type":"m.replace","event_id":"$edited"}}`),
	})
	svc.store.WithLock(func(st *state.Store) {
		st.Account.UserID = self
		st.Rooms[roomID] = &state.Room{ID: roomID}
		st.Timelines[roomID] = []*state.Message{
			{EventID: "$edited", RoomID: roomID, Sender: self, MsgType: string(event.MsgText), Body: "new"},
		}
	})
	if _, err := svc.ExecuteSlashCommand(context.Background(), roomID, "/fudu", Relation{}); err != nil {
		t.Fatal(err)
	}
	select {
	case content := <-sent:
		if string(content["body"]) != `"new"` || string(content["formatted_body"]) != `"<b>new</b>"` {
			t.Fatalf("content = %v", content)
		}
		if _, ok := content["m.relates_to"]; ok {
			t.Fatalf("edit relation leaked into repeated content: %v", content["m.relates_to"])
		}
	case <-time.After(5 * time.Second):
		t.Fatal("message send timed out")
	}
}
