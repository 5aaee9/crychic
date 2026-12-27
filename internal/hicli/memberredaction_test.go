// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package hicli

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli/database"
	"crychic/internal/hicli/jsoncmd"
)

const (
	redactFlag    = `,"org.matrix.msc4293.redact_events":true`
	modPowerLevel = `{"type":"m.room.power_levels","state_key":"","event_id":"$pl","origin_server_ts":1,"sender":"@mod:x","content":{"users":{"@mod:x":50}}}`
)

func bobText(id string, ts int) string {
	return fmt.Sprintf(`{"type":"m.room.message","room_id":"!room:example.org","event_id":%q,"origin_server_ts":%d,"sender":"@bob:x","content":{"msgtype":"m.text","body":"hi"}}`, id, ts)
}

func bobMembership(id string, ts int, sender, membership, extra string) string {
	return fmt.Sprintf(`{"type":"m.room.member","room_id":"!room:example.org","state_key":"@bob:x","event_id":%q,"origin_server_ts":%d,"sender":%q,"content":{"membership":%q,"reason":"spam"%s}}`, id, ts, sender, membership, extra)
}

func timelineOf(events ...string) string {
	return `{"timeline":{"events":[` + strings.Join(events, ",") + `]}}`
}

func redactedBy(t *testing.T, h *HiClient, ctx context.Context, evtID id.EventID) id.EventID {
	t.Helper()
	evt, err := h.DB.Event.GetByID(ctx, sendTestRoom, evtID)
	if err != nil || evt == nil {
		t.Fatalf("event %s: %v %v", evtID, evt, err)
	}
	return evt.RedactedBy
}

func wantRedactions(t *testing.T, h *HiClient, ctx context.Context, want map[id.EventID]id.EventID) {
	t.Helper()
	for evtID, by := range want {
		if got := redactedBy(t, h, ctx, evtID); got != by {
			t.Errorf("%s redacted by %q, want %q", evtID, got, by)
		}
	}
}

// The example scenario of MSC4293, with a profile change during the last stay.
func TestBanRedactsLastStay(t *testing.T) {
	h, ctx, sc := leftClient(t)
	syncJoined(t, h, ctx, timelineOf(modPowerLevel,
		bobMembership("$join1", 10, "@bob:x", "join", ""), bobText("$a", 11), bobText("$b", 12),
		bobMembership("$leave", 20, "@bob:x", "leave", ""),
		bobMembership("$join2", 30, "@bob:x", "join", ""), bobText("$d", 31),
		bobMembership("$rename", 32, "@bob:x", "join", `,"displayname":"Bobby"`), bobText("$e", 33),
	))
	syncJoined(t, h, ctx, timelineOf(bobMembership("$ban", 40, "@mod:x", "ban", redactFlag)))
	wantRedactions(t, h, ctx, map[id.EventID]id.EventID{
		"$a": "", "$b": "", "$d": "$ban", "$e": "$ban", "$join2": "", "$rename": "", "$ban": "",
	})
	var sent []id.EventID
	for _, evt := range sc.Rooms[sendTestRoom].Events {
		if evt.RedactedBy == "$ban" {
			sent = append(sent, evt.ID)
		}
	}
	slices.Sort(sent)
	if !slices.Equal(sent, []id.EventID{"$d", "$e"}) {
		t.Errorf("sync passed on redacted events %v, want $d and $e", sent)
	}

	// A late event is redacted even with a clock ahead of the ban's.
	syncJoined(t, h, ctx, timelineOf(bobText("$f", 99)))
	wantRedactions(t, h, ctx, map[id.EventID]id.EventID{"$f": "$ban"})
	room, err := h.DB.Room.Get(ctx, sendTestRoom)
	if err != nil {
		t.Fatal(err)
	}
	preview, err := h.DB.Event.GetByRowID(ctx, room.PreviewEventRowID)
	if err != nil || preview == nil || preview.ID != "$b" {
		t.Errorf("room preview = %+v %v, want $b", preview, err)
	}
}

func TestMemberRedactionConditions(t *testing.T) {
	for _, tc := range []struct {
		name, state, removal string
		want                 id.EventID
	}{
		{"kick", modPowerLevel, bobMembership("$out", 40, "@mod:x", "leave", redactFlag), "$out"},
		{"stable flag", modPowerLevel, bobMembership("$out", 40, "@mod:x", "ban", `,"redact_events":true`), "$out"},
		{"no flag", modPowerLevel, bobMembership("$out", 40, "@mod:x", "ban", ""), ""},
		{"false flag", modPowerLevel, bobMembership("$out", 40, "@mod:x", "ban", `,"redact_events":false`), ""},
		{"voluntary leave", modPowerLevel, bobMembership("$out", 40, "@bob:x", "leave", redactFlag), ""},
		{"join", modPowerLevel, bobMembership("$out", 40, "@mod:x", "join", redactFlag), ""},
		{"below redact level", strings.Replace(modPowerLevel, `"users":`, `"redact":60,"users":`, 1), bobMembership("$out", 40, "@mod:x", "ban", redactFlag), ""},
		{"below m.room.redaction level", strings.Replace(modPowerLevel, `"users":`, `"events":{"m.room.redaction":60},"users":`, 1), bobMembership("$out", 40, "@mod:x", "ban", redactFlag), ""},
		{"creator without power levels", `{"type":"m.room.create","state_key":"","event_id":"$create","origin_server_ts":1,"sender":"@mod:x","content":{"room_version":"10"}}`, bobMembership("$out", 40, "@mod:x", "ban", redactFlag), "$out"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, ctx, _ := leftClient(t)
			syncJoined(t, h, ctx, timelineOf(tc.state, bobMembership("$join", 10, "@bob:x", "join", ""), bobText("$a", 11)))
			syncJoined(t, h, ctx, timelineOf(tc.removal))
			wantRedactions(t, h, ctx, map[id.EventID]id.EventID{"$a": tc.want})
		})
	}
}

// state_after lists the ban before the timeline that holds the spam.
func TestBanInStateAfterRedactsItsTimeline(t *testing.T) {
	h, ctx, sc := leftClient(t)
	h.firstSyncReceived = true
	syncJoined(t, h, ctx, timelineOf(modPowerLevel, bobMembership("$join", 10, "@bob:x", "join", "")))
	ban := bobMembership("$ban", 40, "@mod:x", "ban", redactFlag)
	syncJoined(t, h, ctx, `{"state_after":{"events":[`+ban+`]},"timeline":{"events":[`+bobText("$a", 11)+","+ban+`]}}`)
	wantRedactions(t, h, ctx, map[id.EventID]id.EventID{"$a": "$ban"})
	for _, notification := range sc.Rooms[sendTestRoom].Notifications {
		if notification.Event.ID == "$a" {
			t.Error("notified about a message redacted in the same sync")
		}
	}
	room, err := h.DB.Room.Get(ctx, sendTestRoom)
	if err != nil || !room.UnreadCounts.IsZero() {
		t.Errorf("unread counts = %+v %v, want none", room.UnreadCounts, err)
	}
}

func TestRejoinAfterBanIsNotRedacted(t *testing.T) {
	h, ctx, _ := leftClient(t)
	syncJoined(t, h, ctx, timelineOf(modPowerLevel,
		bobMembership("$join1", 10, "@bob:x", "join", ""), bobText("$a", 11),
		bobMembership("$ban", 20, "@mod:x", "ban", redactFlag),
		bobMembership("$unban", 30, "@mod:x", "leave", ""),
		bobMembership("$join2", 40, "@bob:x", "join", ""), bobText("$b", 41),
	))
	syncJoined(t, h, ctx, timelineOf(bobText("$c", 42)))
	wantRedactions(t, h, ctx, map[id.EventID]id.EventID{"$a": "$ban", "$b": "", "$c": ""})
}

func TestServerRedactionByBan(t *testing.T) {
	h, ctx, _ := leftClient(t)
	ban := bobMembership("$ban", 40, "@mod:x", "ban", redactFlag)
	syncJoined(t, h, ctx, timelineOf(
		`{"type":"m.room.message","event_id":"$a","origin_server_ts":11,"sender":"@bob:x","content":{},"unsigned":{"redacted_because":`+ban+`}}`,
	))
	wantRedactions(t, h, ctx, map[id.EventID]id.EventID{"$a": "$ban"})
}

// redactionServer answers /messages and /members, and records /kick bodies.
func redactionServer(t *testing.T, h *HiClient, messages, members string) *[]map[string]any {
	t.Helper()
	var kicks []map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		body := "{}"
		switch {
		case strings.HasSuffix(req.URL.Path, "/messages"):
			body = messages
		case strings.HasSuffix(req.URL.Path, "/members"):
			body = members
		case strings.HasSuffix(req.URL.Path, "/kick"):
			var kick map[string]any
			if err := json.UnmarshalRead(req.Body, &kick); err != nil {
				t.Error(err)
			}
			kicks = append(kicks, kick)
		}
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(server.Close)
	client, err := mautrix.NewClient(server.URL, "@test:example.org", "token")
	if err != nil {
		t.Fatal(err)
	}
	client.StateStore = h.ClientStore
	h.Client = client
	return &kicks
}

func TestPaginationRedactsBannedSender(t *testing.T) {
	h, ctx, _ := leftClient(t)
	syncJoined(t, h, ctx, timelineOf(modPowerLevel, bobMembership("$ban", 40, "@mod:x", "ban", redactFlag)))
	redactionServer(t, h, `{"start":"s","end":"e","chunk":[`+strings.Join([]string{
		bobText("$b", 31), bobMembership("$join2", 30, "@bob:x", "join", ""),
		bobMembership("$leave", 20, "@bob:x", "leave", ""), bobText("$a", 11),
	}, ",")+`]}`, "")
	page, err := h.PaginateServer(ctx, sendTestRoom, database.TimelinePos{}, 10, false)
	if err != nil {
		t.Fatal(err)
	}
	got := make(map[id.EventID]id.EventID)
	for _, evt := range page.Events {
		got[evt.ID] = evt.RedactedBy
	}
	if got["$b"] != "$ban" || got["$a"] != "" {
		t.Errorf("page redactions = %v, want only $b by $ban", got)
	}
	wantRedactions(t, h, ctx, map[id.EventID]id.EventID{"$b": "$ban", "$a": ""})
}

// A page boundary between a past ban and the messages it redacted, and a rejoin
// since, make no difference.
func TestPaginationRedactsStayBeforeRejoin(t *testing.T) {
	h, ctx, _ := leftClient(t)
	syncJoined(t, h, ctx, timelineOf(modPowerLevel, bobMembership("$join2", 40, "@bob:x", "join", ""), bobText("$b", 41)))
	for _, page := range []string{
		bobMembership("$unban", 30, "@mod:x", "leave", "") + "," + bobMembership("$ban", 20, "@mod:x", "ban", redactFlag),
		bobText("$a", 11),
	} {
		redactionServer(t, h, `{"start":"s","end":"e","chunk":[`+page+`]}`, "")
		if _, err := h.PaginateServer(ctx, sendTestRoom, database.TimelinePos{}, 10, false); err != nil {
			t.Fatal(err)
		}
	}
	wantRedactions(t, h, ctx, map[id.EventID]id.EventID{"$a": "$ban", "$b": ""})
}

// The ban comes before the power levels that allow its sender to redact.
func TestBanBeforePowerLevelsInState(t *testing.T) {
	h, ctx, _ := leftClient(t)
	syncJoined(t, h, ctx, timelineOf(bobMembership("$join", 10, "@bob:x", "join", ""), bobText("$a", 11)))
	syncJoined(t, h, ctx, `{"state_after":{"events":[`+bobMembership("$ban", 40, "@mod:x", "ban", redactFlag)+","+modPowerLevel+`]},"timeline":{"events":[]}}`)
	wantRedactions(t, h, ctx, map[id.EventID]id.EventID{"$a": "$ban"})
}

func TestNoNotificationForSpamBannedInSameTimeline(t *testing.T) {
	h, ctx, sc := leftClient(t)
	h.firstSyncReceived = true
	syncJoined(t, h, ctx, timelineOf(modPowerLevel, bobMembership("$join", 10, "@bob:x", "join", "")))
	syncJoined(t, h, ctx, timelineOf(bobText("$a", 11), bobMembership("$ban", 40, "@mod:x", "ban", redactFlag)))
	wantRedactions(t, h, ctx, map[id.EventID]id.EventID{"$a": "$ban"})
	for _, notification := range sc.Rooms[sendTestRoom].Notifications {
		if notification.Event.ID == "$a" {
			t.Error("notified about a message redacted in the same sync")
		}
	}
	room, err := h.DB.Room.Get(ctx, sendTestRoom)
	if err != nil || !room.UnreadCounts.IsZero() {
		t.Errorf("unread counts = %+v %v, want none", room.UnreadCounts, err)
	}
}

// With lazy loading, a ban in a sync gap only shows up in the member list.
func TestMemberListRedactsStoredEvents(t *testing.T) {
	for name, load := range map[string]func(*HiClient, context.Context, *database.Room) error{
		"before sending": (*HiClient).loadMembers,
		"room state": func(h *HiClient, ctx context.Context, room *database.Room) error {
			return h.processGetRoomState(ctx, room.ID, true, false, false)
		},
	} {
		t.Run(name, func(t *testing.T) {
			h, ctx, _ := leftClient(t)
			syncJoined(t, h, ctx, timelineOf(modPowerLevel, bobText("$a", 11)))
			redactionServer(t, h, "", membersChunk(meJoined, bobMembership("$ban", 40, "@mod:x", "ban", redactFlag)))
			room, err := h.DB.Room.Get(ctx, sendTestRoom)
			if err != nil {
				t.Fatal(err)
			}
			if err = load(h, ctx, room); err != nil {
				t.Fatal(err)
			}
			wantRedactions(t, h, ctx, map[id.EventID]id.EventID{"$a": "$ban"})
		})
	}
}

// Redacting an edit and a reaction undoes them on their targets.
func TestBanRedactsRelations(t *testing.T) {
	h, ctx, _ := leftClient(t)
	syncJoined(t, h, ctx, timelineOf(modPowerLevel,
		`{"type":"m.room.message","event_id":"$mod","origin_server_ts":5,"sender":"@mod:x","content":{"msgtype":"m.text","body":"hi"}}`,
		bobMembership("$join", 10, "@bob:x", "join", ""),
		`{"type":"m.reaction","event_id":"$react","origin_server_ts":11,"sender":"@bob:x","content":{"m.relates_to":{"rel_type":"m.annotation","event_id":"$mod","key":"x"}}}`,
	))
	reactions := func() int {
		evt, err := h.DB.Event.GetByID(ctx, sendTestRoom, "$mod")
		if err != nil {
			t.Fatal(err)
		}
		if err = h.DB.Event.FillReactionCounts(ctx, sendTestRoom, []*database.Event{evt}); err != nil {
			t.Fatal(err)
		}
		return evt.Reactions["x"]
	}
	if got := reactions(); got != 1 {
		t.Fatalf("reactions before the ban = %d, want 1", got)
	}
	syncJoined(t, h, ctx, timelineOf(bobMembership("$ban", 40, "@mod:x", "ban", redactFlag)))
	wantRedactions(t, h, ctx, map[id.EventID]id.EventID{"$react": "$ban", "$mod": ""})
	if got := reactions(); got != 0 {
		t.Errorf("reactions after the ban = %d, want 0", got)
	}
}

func TestKickRedactFlag(t *testing.T) {
	h, ctx, _ := leftClient(t)
	kicks := redactionServer(t, h, "", "")
	for _, redact := range []bool{true, false} {
		_, err := h.API.SetMembership(ctx, &jsoncmd.SetMembershipParams{
			Action: "kick", RoomID: sendTestRoom, UserID: "@bob:x", Reason: "spam", MSC4293RedactEvents: redact,
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(*kicks) != 2 {
		t.Fatalf("got %d kicks, want 2", len(*kicks))
	}
	const field = "org.matrix.msc4293.redact_events"
	flagged, plain := (*kicks)[0], (*kicks)[1]
	if flagged[field] != true || flagged["user_id"] != "@bob:x" || flagged["reason"] != "spam" {
		t.Errorf("kick with redaction = %v", flagged)
	}
	if _, ok := plain[field]; ok || plain["user_id"] != "@bob:x" {
		t.Errorf("ordinary kick = %v", plain)
	}
	if member, err := h.ClientStore.TryGetMember(ctx, sendTestRoom, "@bob:x"); err != nil || (member != nil && member.Membership != event.MembershipLeave) {
		t.Errorf("membership after kick = %v %v", member, err)
	}
}
