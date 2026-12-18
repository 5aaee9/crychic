// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"testing"
	"time"

	"crychic/internal/state"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

func TestParseSlashCommand(t *testing.T) {
	t.Parallel()
	if name, args, ok := ParseSlashCommand("/me waves hello"); !ok || name != "me" || args != "waves hello" {
		t.Fatalf("got (%q, %q, %v)", name, args, ok)
	}
	if name, args, ok := ParseSlashCommand("/LEAVE"); !ok || name != "leave" || args != "" {
		t.Fatalf("got (%q, %q, %v)", name, args, ok)
	}
	if _, _, ok := ParseSlashCommand("//escaped slash"); ok {
		t.Fatalf("expected double-slash to not be parsed as command")
	}
	if _, _, ok := ParseSlashCommand("hello /me"); ok {
		t.Fatalf("expected mid-message slash to not be parsed as command")
	}
}

func TestRelatesTo(t *testing.T) {
	t.Parallel()
	s := &Service{store: state.NewStore()}
	rid := id.RoomID("!r:example.org")
	bob := &state.ReplyRef{EventID: "$orig", Sender: "@bob:example.org"}

	if rel, m := s.relatesTo(rid, Relation{}); rel != nil || m != nil {
		t.Fatalf("expected no relation without a target, got %+v %+v", rel, m)
	}
	rel, m := s.relatesTo(rid, Relation{ReplyTo: bob})
	if rel == nil || rel.Type != "" || rel.InReplyTo == nil || rel.InReplyTo.EventID != "$orig" {
		t.Fatalf("expected m.in_reply_to $orig, got %+v", rel)
	}
	if m == nil || len(m.UserIDs) != 1 || m.UserIDs[0] != "@bob:example.org" || m.Room {
		t.Fatalf("expected mention of replied-to sender only, got %+v", m)
	}
	if _, m := s.relatesTo(rid, Relation{ReplyTo: &state.ReplyRef{EventID: "$orig"}}); m != nil {
		t.Fatalf("expected no mentions without a known sender, got %+v", m)
	}

	// A plain thread message falls back to a reply to the thread's latest event.
	s.store.WithLock(func(st *state.Store) {
		st.OpenThreadLocked(rid, "$root")
		st.UpsertMessageLocked(rid, &state.Message{EventID: "$a", RoomID: rid, ThreadRoot: "$root", Timestamp: time.Unix(1, 0)})
		st.UpsertMessageLocked(rid, &state.Message{EventID: "~pending", RoomID: rid, ThreadRoot: "$root", Timestamp: time.Unix(2, 0), IsPending: true})
	})
	rel, m = s.relatesTo(rid, Relation{Thread: "$root"})
	if rel == nil || rel.Type != event.RelThread || rel.EventID != "$root" || !rel.IsFallingBack || rel.InReplyTo == nil || rel.InReplyTo.EventID != "$a" || m != nil {
		t.Fatalf("thread fallback = %+v %+v, want m.thread $root falling back to $a", rel, m)
	}
	// A reply inside a thread is a real reply.
	rel, m = s.relatesTo(rid, Relation{Thread: "$root", ReplyTo: bob})
	if rel == nil || rel.Type != event.RelThread || rel.IsFallingBack || rel.InReplyTo == nil || rel.InReplyTo.EventID != "$orig" || m == nil {
		t.Fatalf("thread reply = %+v %+v, want m.thread $root replying to $orig", rel, m)
	}
}

func TestBuildHTMLContent(t *testing.T) {
	t.Parallel()
	html := "<b>bold</b>\n<a href=\"https://matrix.to/#/@alice:example.org\">Alice</a> *not md*"
	c := BuildHTMLContent(html)
	if c.MsgType != event.MsgText || c.Format != event.FormatHTML {
		t.Fatalf("got msgtype %q format %q", c.MsgType, c.Format)
	}
	if c.FormattedBody != html {
		t.Fatalf("formatted body changed: %q", c.FormattedBody)
	}
	if c.Body == "" || c.Body == html {
		t.Fatalf("expected plain-text body derived from HTML, got %q", c.Body)
	}
	if c.Mentions == nil || len(c.Mentions.UserIDs) != 1 || c.Mentions.UserIDs[0] != id.UserID("@alice:example.org") {
		t.Fatalf("expected mention of @alice:example.org, got %+v", c.Mentions)
	}

	img := `<img data-mx-emoticon src="mxc://example.org/abc" alt="">`
	if got := BuildHTMLContent(img).Body; got != img {
		t.Fatalf("expected raw HTML body fallback when text is empty, got %q", got)
	}
}

func TestParseRawMessageContent(t *testing.T) {
	t.Parallel()
	raw := "{\n  \"body\": \"测试\",\n  \"m.mentions\": {},\n  \"msgtype\": \"m.notice\"\n}"
	got, err := ParseRawMessageContent(raw)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if string(got) != raw {
		t.Fatalf("content changed: %s", got)
	}
	for _, bad := range []string{"", "   ", "null", "[1]", "\"text\"", "{\"body\":", "not json"} {
		if _, err := ParseRawMessageContent(bad); err == nil {
			t.Fatalf("expected error for %q", bad)
		}
	}
}
func TestSlashCommandsPowerLevelsAndMute(t *testing.T) {
	t.Parallel()
	admin := id.UserID("@admin:example.org")
	bob := id.UserID("@bob:example.org")
	initial := `{"users":{"@admin:example.org":100},"users_default":0,"events_default":0,"events":{"m.room.power_levels":100}}`
	svc, rid, _, _, _, _ := newPowerLevelTestHarness(t, initial, false, nil, admin)

	// Missing arg returns CmdErrUsage.
	for _, bad := range []string{"/mute", "/unmute", "/op", "/deop", "/op @bob:example.org abc"} {
		if _, err := svc.PrepareSlashCommand(rid, bad, Relation{}); err == nil {
			t.Fatalf("expected usage error for %q", bad)
		}
	}

	// /mute @bob:example.org -> level -1.
	res, err := svc.ExecuteSlashCommand(context.Background(), rid, "/mute "+string(bob), Relation{})
	if err != nil {
		t.Fatalf("/mute: %v", err)
	}
	if !res.Handled || res.FeedbackKind != CmdFeedbackMuted || res.FeedbackTarget != string(bob) {
		t.Fatalf("/mute result = %+v", res)
	}
	if got := svc.GetMemberPowerLevel(context.Background(), rid, bob); got != -1 {
		t.Fatalf("bob after /mute = %d, want -1", got)
	}

	// /unmute @bob:example.org -> level 0.
	res, err = svc.ExecuteSlashCommand(context.Background(), rid, "/unmute "+string(bob), Relation{})
	if err != nil {
		t.Fatalf("/unmute: %v", err)
	}
	if res.FeedbackKind != CmdFeedbackUnmuted || svc.GetMemberPowerLevel(context.Background(), rid, bob) != 0 {
		t.Fatalf("/unmute result=%+v level=%d", res, svc.GetMemberPowerLevel(context.Background(), rid, bob))
	}

	// /op @bob:example.org -> defaults to 50.
	res, err = svc.ExecuteSlashCommand(context.Background(), rid, "/op "+string(bob), Relation{})
	if err != nil {
		t.Fatalf("/op default: %v", err)
	}
	if res.FeedbackKind != CmdFeedbackPowerLevelSet || res.FeedbackValue != "50" || svc.GetMemberPowerLevel(context.Background(), rid, bob) != 50 {
		t.Fatalf("/op default result=%+v level=%d", res, svc.GetMemberPowerLevel(context.Background(), rid, bob))
	}

	// /op @bob:example.org 75 -> explicit 75.
	res, err = svc.ExecuteSlashCommand(context.Background(), rid, "/op "+string(bob)+" 75", Relation{})
	if err != nil {
		t.Fatalf("/op 75: %v", err)
	}
	if res.FeedbackValue != "75" || svc.GetMemberPowerLevel(context.Background(), rid, bob) != 75 {
		t.Fatalf("/op 75 result=%+v level=%d", res, svc.GetMemberPowerLevel(context.Background(), rid, bob))
	}

	// /deop @bob:example.org -> resets to users_default (0).
	res, err = svc.ExecuteSlashCommand(context.Background(), rid, "/deop "+string(bob), Relation{})
	if err != nil {
		t.Fatalf("/deop: %v", err)
	}
	if res.FeedbackKind != CmdFeedbackPowerLevelReset || svc.GetMemberPowerLevel(context.Background(), rid, bob) != 0 {
		t.Fatalf("/deop result=%+v level=%d", res, svc.GetMemberPowerLevel(context.Background(), rid, bob))
	}
}

func TestSlashMembershipTargets(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		action, target string
		body           map[string]string
	}{
		{"invite", "@bob:example.org", map[string]string{"user_id": "@bob:example.org"}},
		{"invite", "bob@Example.org", emailInviteBody()},
		{"kick", "bob@Example.org", map[string]string{"user_id": "bob@Example.org"}},
		{"ban", "bob@Example.org", map[string]string{"user_id": "bob@Example.org"}},
		{"unban", "bob@Example.org", map[string]string{"user_id": "bob@Example.org"}},
	} {
		cmd := "/" + tc.action + " " + tc.target
		t.Run(cmd, func(t *testing.T) {
			s := membershipTestService(t, tc.action, tc.body, 200, "{}")
			res, err := s.ExecuteSlashCommand(t.Context(), thirdPartyRoom, cmd, Relation{})
			if err != nil {
				t.Fatal(err)
			}
			if tc.action == "invite" && (res.FeedbackKind != CmdFeedbackInvited || res.FeedbackTarget != tc.target) {
				t.Errorf("feedback: %+v", res)
			}
		})
	}
}
