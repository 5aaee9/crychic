// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"bytes"
	"fmt"
	"log"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/state"
)

func TestChatRowPoolTypeDistinctness(t *testing.T) {
	samples := []struct {
		name string
		row  chatRow
	}{
		{"plain-head", chatRow{Kind: chatRowMessage, Msg: &state.Message{Body: "hello"}}},
		{"plain-compact", chatRow{Kind: chatRowMessage, Compact: true, Msg: &state.Message{Body: "hello"}}},
		{"rich-head", chatRow{Kind: chatRowMessage, Msg: &state.Message{Body: "bold", FormattedBody: "<b>bold</b>"}}},
		{"rich-compact", chatRow{Kind: chatRowMessage, Compact: true, Msg: &state.Message{Body: "bold", FormattedBody: "<b>bold</b>"}}},
		{"notice-head", chatRow{Kind: chatRowMessage, Msg: &state.Message{Body: "notice", MsgType: string(event.MsgNotice)}}},
		{"notice-compact", chatRow{Kind: chatRowMessage, Compact: true, Msg: &state.Message{Body: "notice", MsgType: string(event.MsgNotice)}}},
		{"image-head", chatRow{Kind: chatRowMessage, Msg: &state.Message{MsgType: string(event.MsgImage), MediaMXC: "mxc://example.org/img"}}},
		{"image-compact", chatRow{Kind: chatRowMessage, Compact: true, Msg: &state.Message{MsgType: string(event.MsgImage), MediaMXC: "mxc://example.org/img"}}},
		{"gallery-head", chatRow{Kind: chatRowMessage, Msg: &state.Message{Gallery: []state.MediaItem{{}}}}},
		{"gallery-compact", chatRow{Kind: chatRowMessage, Compact: true, Msg: &state.Message{Gallery: []state.MediaItem{{}}}}},
		{"voice-head", chatRow{Kind: chatRowMessage, Msg: &state.Message{MsgType: string(event.MsgAudio), MediaMXC: "mxc://example.org/aud"}}},
		{"voice-compact", chatRow{Kind: chatRowMessage, Compact: true, Msg: &state.Message{MsgType: string(event.MsgAudio), MediaMXC: "mxc://example.org/aud"}}},
		{"file-head", chatRow{Kind: chatRowMessage, Msg: &state.Message{MsgType: string(event.MsgFile), MediaMXC: "mxc://example.org/file"}}},
		{"file-compact", chatRow{Kind: chatRowMessage, Compact: true, Msg: &state.Message{MsgType: string(event.MsgFile), MediaMXC: "mxc://example.org/file"}}},
		{"location-head", chatRow{Kind: chatRowMessage, Msg: &state.Message{Location: &state.Location{Latitude: 35.6, Longitude: 139.7}}}},
		{"location-compact", chatRow{Kind: chatRowMessage, Compact: true, Msg: &state.Message{Location: &state.Location{Latitude: 35.6, Longitude: 139.7}}}},
		{"poll-head", chatRow{Kind: chatRowMessage, Msg: &state.Message{Poll: &state.Poll{Question: "Q"}}}},
		{"poll-compact", chatRow{Kind: chatRowMessage, Compact: true, Msg: &state.Message{Poll: &state.Poll{Question: "Q"}}}},
		{"status", chatRow{Kind: chatRowStatus, Msg: &state.Message{IsStatus: true, StatusKind: state.StatusRoomCreated}}},
		{"call-status", chatRow{Kind: chatRowStatus, Msg: &state.Message{IsStatus: true, StatusKind: state.StatusCallStarted}}},
		{"verification-status", chatRow{Kind: chatRowStatus, Msg: &state.Message{IsStatus: true, StatusKind: state.StatusVerificationRequest}}},
		{"status-group", chatRow{Kind: chatRowStatusGroup}},
		{"ignored", chatRow{Kind: chatRowIgnored}},
		{"unread-divider", chatRow{Kind: chatRowUnreadDivider}},
		{"day-divider", chatRow{Kind: chatRowDayDivider}},
	}

	seen := make(map[chatRowPool]string, len(samples))
	for _, tc := range samples {
		pool := chatRowPoolType(tc.row)
		if prev, dup := seen[pool]; dup {
			t.Errorf("pool collision between %q and %q: both map to %+v", prev, tc.name, pool)
		}
		seen[pool] = tc.name
	}
}

func captureListRecycleWarnings(fn func()) []string {
	var buf bytes.Buffer
	prev := log.Writer()
	log.SetOutput(&buf)
	defer log.SetOutput(prev)
	fn()
	var warnings []string
	for _, line := range strings.Split(buf.String(), "\n") {
		if strings.Contains(line, "while reusing") {
			warnings = append(warnings, strings.TrimSpace(line))
		}
	}
	return warnings
}

func TestSidebarListRecyclesWithoutChurn(t *testing.T) {
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@alice:example.org"
		for i := range 80 {
			rid := id.RoomID(fmt.Sprintf("!room-%03d:example.org", i))
			r := &state.Room{
				ID:               rid,
				Name:             fmt.Sprintf("Room %03d", i),
				UnreadMessages:   i % 5,
				IsEncrypted:      i%2 == 0,
				Preview:          state.MessagePreview{Kind: state.PreviewText, SenderName: "Bob", Text: fmt.Sprintf("Message %d", i)},
				SortingTimestamp: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(i) * time.Minute),
			}
			if i%3 == 0 {
				r.DMUserID = id.UserID(fmt.Sprintf("@user%03d:example.org", i))
			}
			if i < 8 {
				r.Tags = event.Tags{event.RoomTagFavourite: {}}
			}
			s.Rooms[rid] = r
		}
		s.RebuildSpacesLocked()
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	warnings := captureListRecycleWarnings(func() {
		app := nsgotest.Start(t, a.Root, nsgotest.Size(1100, 520))
		app.Settle()
		for range 8 {
			app.Scroll("id:room-sidebar-list", 320)
			app.Settle()
		}
		for range 8 {
			app.Scroll("id:room-sidebar-list", -320)
			app.Settle()
		}
	})
	if len(warnings) > 0 {
		t.Fatalf("room-sidebar-list triggered list recycle churn:\n  %s", strings.Join(warnings, "\n  "))
	}
}

func TestThreadTimelineListRecyclesWithoutChurn(t *testing.T) {
	st := state.NewStore()
	rid := id.RoomID("!thread-room:example.org")
	rootID := id.EventID("$root")
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@alice:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Threads", HistoryStart: state.HistoryReached}
		s.Timelines[rid] = []*state.Message{{
			EventID:    rootID,
			RoomID:     rid,
			Sender:     "@bob:example.org",
			SenderName: "Bob",
			SenderAbbr: "B",
			Timestamp:  t0,
			Body:       "Thread root",
		}}
		s.OpenThreadLocked(rid, rootID)
		for i := range 60 {
			sender := id.UserID("@bob:example.org")
			name, abbr := "Bob", "B"
			if i%4 == 0 {
				sender, name, abbr = "@alice:example.org", "Alice", "A"
			}
			msg := &state.Message{
				EventID:    id.EventID(fmt.Sprintf("$tr-%03d", i)),
				RoomID:     rid,
				ThreadRoot: rootID,
				Sender:     sender,
				SenderName: name,
				SenderAbbr: abbr,
				Timestamp:  t0.Add(time.Duration(i+1) * time.Minute),
				Body:       fmt.Sprintf("Reply number %d in this thread", i),
			}
			if i%5 == 0 {
				msg.FormattedBody = fmt.Sprintf("<strong>Reply</strong> <em>%d</em>", i)
			}
			s.UpsertMessageLocked(rid, msg)
		}
		s.TimelineRev[rid] = 1
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	warnings := captureListRecycleWarnings(func() {
		app := nsgotest.Start(t, a.Root, nsgotest.Size(1280, 600))
		app.Settle()
		a.openThread(rid, rootID)
		app.Settle()
		for range 8 {
			app.Scroll("id:thread-timeline-scroll", -280)
			app.Settle()
		}
		for range 8 {
			app.Scroll("id:thread-timeline-scroll", 280)
			app.Settle()
		}
	})
	if len(warnings) > 0 {
		t.Fatalf("thread-timeline-scroll triggered list recycle churn:\n  %s", strings.Join(warnings, "\n  "))
	}
}

func TestEmojiPickerListRecyclesWithoutChurn(t *testing.T) {
	st := state.NewStore()
	rid := id.RoomID("!emoji-room:example.org")
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@alice:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Emoji"}
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	warnings := captureListRecycleWarnings(func() {
		app := nsgotest.Start(t, a.Root, nsgotest.Size(1200, 720))
		app.Settle()
		app.Press("id:composer-emoji-button")
		app.Settle()
		for range 5 {
			app.Scroll("id:emoji-picker-list", 260)
			app.Settle()
		}
		for range 5 {
			app.Scroll("id:emoji-picker-list", -260)
			app.Settle()
		}
	})
	if len(warnings) > 0 {
		t.Fatalf("emoji-picker-list triggered list recycle churn:\n  %s", strings.Join(warnings, "\n  "))
	}
}

func TestChatTimelineSteadyStateRecyclesWithoutChurn(t *testing.T) {
	st := state.NewStore()
	rid := id.RoomID("!chat-recycle:example.org")
	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@alice:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "General", HistoryStart: state.HistoryReached}
		msgs := make([]*state.Message, 0, 90)
		for i := range 90 {
			// Long runs per sender exercise both head and compact pools.
			sender := id.UserID("@bob:example.org")
			name, abbr := "Bob", "B"
			if (i/6)%2 == 1 {
				sender, name, abbr = "@alice:example.org", "Alice", "A"
			}
			msg := &state.Message{
				EventID:    id.EventID(fmt.Sprintf("$m-%03d", i)),
				RoomID:     rid,
				Sender:     sender,
				SenderName: name,
				SenderAbbr: abbr,
				Timestamp:  t0.Add(time.Duration(i) * time.Minute),
				Body:       fmt.Sprintf("Timeline message #%d with normal length body", i),
			}
			if i%7 == 0 {
				msg.FormattedBody = fmt.Sprintf("<strong>Formatted</strong> message <code>%d</code>", i)
			}
			msgs = append(msgs, msg)
		}
		s.Timelines[rid] = msgs
		s.TimelineRev[rid] = 1
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1100, 560))
	app.Settle()

	// Warm the sticky-avatar span pool across the timeline once, then verify
	// steady-state bi-directional scrolling emits zero recycle-churn warnings.
	for range 7 {
		app.Scroll("id:chat-timeline-scroll", -280)
		app.Settle()
	}
	warnings := captureListRecycleWarnings(func() {
		for range 7 {
			app.Scroll("id:chat-timeline-scroll", 280)
			app.Settle()
		}
		for range 7 {
			app.Scroll("id:chat-timeline-scroll", -280)
			app.Settle()
		}
	})
	if len(warnings) > 0 {
		t.Fatalf("chat-timeline-scroll triggered list recycle churn:\n  %s", strings.Join(warnings, "\n  "))
	}
}
