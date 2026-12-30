// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/matrix"
	"crychic/internal/state"
)

func requireRoomPreview(t *testing.T, a *App, rid id.RoomID) *matrix.RoomDetails {
	t.Helper()
	p := a.previewFor(rid)
	if p == nil || a.selectedRoom.Get() != p.key || a.detailsRoom.Get() != "" {
		t.Fatalf("expected inline preview of %s, selected=%s dialog=%s", rid, a.selectedRoom.Get(), a.detailsRoom.Get())
	}
	return p.details.Get()
}

const previewID id.RoomID = "!public:example.org"

func previewMessage(eid id.EventID, body string) *state.Message {
	return &state.Message{RoomID: previewID, EventID: eid, Body: body, Sender: "@me:example.org", SenderName: "Me", MsgType: "m.text", Timestamp: time.Now()}
}

func TestRoomPreviewTimeline(t *testing.T) {
	a, app := newMutualRoomsUITestApp(t, "en-US")
	first, last := previewMessage("$1", "older page"), previewMessage("$2", "newest page")
	var calls atomic.Int32
	a.historyPreviewFn = func(_ context.Context, rid id.RoomID, from string) (*matrix.HistoryPreview, error) {
		calls.Add(1)
		if rid != previewID {
			return nil, errors.New("wrong room")
		}
		switch from {
		case "":
			return &matrix.HistoryPreview{Messages: []*state.Message{last}, Older: "t1"}, nil
		case "t1":
			return &matrix.HistoryPreview{Older: "t2"}, nil
		case "t2":
			return &matrix.HistoryPreview{Messages: []*state.Message{first, last}}, nil
		}
		return nil, errors.New("unexpected cursor")
	}
	a.composer.text.Set("unsent")
	a.openUnjoinedRoom(a.rootCx, state.SpaceChildRoom{ID: previewID, Name: "Lobby", WorldReadable: true, WorldReadableKnown: true})
	waitUntil(t, app, "older page in chat", func() bool { return app.Exists("id:chat-timeline-scroll >> text:older page") })
	app.Find("id:chat-timeline-scroll >> text:newest page")
	app.Find("id:preview-room-banner >> text:Join")
	a.NotifyStateChanged()
	app.Advance(0)
	requireRoomPreview(t, a, previewID)
	if a.canEditMessage(last) || a.canDeleteMessage(last) || a.rightSidebarOpen() {
		t.Fatal("member actions enabled during preview")
	}
	a.chatView.markRoomReadUpTo(previewID, last, true)
	a.chatView.setScrollAnchor(previewID, first.EventID, 5, true)
	a.selection.set(map[id.EventID]bool{first.EventID: true, last.EventID: true})
	if got := a.selectedMessagesChronological(previewID); len(got) != 2 || got[0].EventID != first.EventID || got[1].EventID != last.EventID {
		t.Fatalf("selection not chronological or contains duplicates: %v", got)
	}
	a.selectRoom("!r1:example.org")
	app.Advance(0)
	if calls.Load() != 3 || a.composer.text.Get() != "unsent" {
		t.Fatalf("requests=%d, draft=%q", calls.Load(), a.composer.text.Get())
	}
	a.store.WithRLock(func(st *state.Store) {
		_, read := st.ReadPositions[previewID]
		if read || st.TimelineRoomLocked(previewID) != nil || st.Timelines[previewID] != nil {
			t.Error("preview persisted in room store")
		}
	})
}

func TestRoomPreviewDenied(t *testing.T) {
	for _, known := range []bool{false, true} {
		a, app := newMutualRoomsUITestApp(t, "en-US")
		var calls atomic.Int32
		a.historyPreviewFn = func(context.Context, id.RoomID, string) (*matrix.HistoryPreview, error) {
			calls.Add(1)
			return nil, matrix.ErrHistoryPreviewDenied
		}
		a.openUnjoinedRoom(a.rootCx, state.SpaceChildRoom{ID: previewID, WorldReadableKnown: known, JoinRule: event.JoinRuleKnock})
		waitUntil(t, app, "access notice", func() bool { return app.Exists("text:Only members can read the messages here") })
		if known && calls.Load() != 0 || !known && calls.Load() != 1 {
			t.Fatalf("known=%t requests=%d", known, calls.Load())
		}
		app.Find("id:preview-room-banner >> text:Request to Join")
		a.setUnjoinedMembership(previewID, previewID, event.MembershipKnock)
		app.Advance(0)
		app.Find("id:preview-room-banner >> text:Withdraw Request")
		app.Press("label:Room details")
		app.Advance(0)
		app.Find("role:dialog >> text:Withdraw Request")
	}
}

func TestRoomPreviewRetryAndJoin(t *testing.T) {
	a, app := newMutualRoomsUITestApp(t, "en-US")
	var calls atomic.Int32
	a.roomSummaryFn = func(context.Context, string, []string) (*state.SpaceChildRoom, error) {
		return &state.SpaceChildRoom{ID: previewID, Name: "Resolved"}, nil
	}
	a.historyPreviewFn = func(_ context.Context, rid id.RoomID, from string) (*matrix.HistoryPreview, error) {
		if calls.Add(1) == 1 || rid != previewID {
			return nil, errors.New("unavailable")
		}
		return &matrix.HistoryPreview{}, nil
	}
	a.openUnjoinedTarget(a.rootCx, "#alias:example.org", nil)
	waitUntil(t, app, "retry button", func() bool { return app.Exists("text:Retry") })
	app.Press("text:Retry")
	waitUntil(t, app, "empty history", func() bool { return app.Exists("text:No messages to show") })
	a.setUnjoinedMembership("#alias:example.org", previewID, event.MembershipJoin)
	a.NotifyStateChanged()
	app.Advance(0)
	requireRoomPreview(t, a, previewID)
	a.store.WithLock(func(st *state.Store) {
		st.Rooms[previewID] = &state.Room{ID: previewID, Name: "Joined"}
		st.UpsertMessageLocked(previewID, previewMessage("$joined", "live message"))
	})
	a.NotifyStateChanged()
	app.Advance(0)
	app.Find("id:chat-timeline-scroll >> text:live message")
	if a.selectedRoom.Get() != previewID || a.isSelectedRoomReadOnly() || app.Exists("id:preview-room-banner") {
		t.Fatal("sync did not switch to the joined room")
	}
}

func TestRoomPreviewOlderRetryKeepsMessages(t *testing.T) {
	a, app := newMutualRoomsUITestApp(t, "en-US")
	var calls atomic.Int32
	a.historyPreviewFn = func(_ context.Context, _ id.RoomID, from string) (*matrix.HistoryPreview, error) {
		switch calls.Add(1) {
		case 1:
			return &matrix.HistoryPreview{Messages: []*state.Message{previewMessage("$recent", "Recent message")}, Older: "older"}, nil
		case 2:
			return nil, errors.New("temporary error")
		case 3:
			if from == "older" {
				return &matrix.HistoryPreview{Messages: []*state.Message{previewMessage("$earlier", "Earlier message")}}, nil
			}
		}
		return nil, errors.New("wrong cursor")
	}
	a.openUnjoinedRoom(a.rootCx, state.SpaceChildRoom{ID: previewID})
	waitUntil(t, app, "retry for earlier page", func() bool { return app.Exists("text:Retry Loading Earlier Messages") })
	app.Find("id:chat-timeline-scroll >> text:Recent message")
	app.Press("text:Retry Loading Earlier Messages")
	waitUntil(t, app, "retried earlier page", func() bool { return app.Exists("id:chat-timeline-scroll >> text:Earlier message") })
	app.Find("id:chat-timeline-scroll >> text:Recent message")
}

func TestSpaceMembershipFollowsDetailsTarget(t *testing.T) {
	a, app := newMutualRoomsUITestApp(t, "en-US")
	started := make(chan context.Context, 1)
	a.roomSummaryFn = func(ctx context.Context, _ string, _ []string) (*state.SpaceChildRoom, error) {
		started <- ctx
		<-ctx.Done()
		return nil, ctx.Err()
	}
	open := func(rid id.RoomID) context.Context {
		t.Helper()
		a.openUnjoinedRoom(a.rootCx, state.SpaceChildRoom{ID: rid, IsSpace: true, JoinRule: event.JoinRuleKnock})
		waitUntil(t, app, "space membership request", func() bool { return len(started) > 0 })
		ctx := <-started
		if err := ctx.Err(); err != nil {
			t.Fatalf("request for %s ended while details were open: %v", rid, err)
		}
		return ctx
	}
	first := open("!first:example.org")
	second := open("!second:example.org")
	if !errors.Is(first.Err(), context.Canceled) {
		t.Fatal("membership request survived switching spaces")
	}
	a.detailsRoom.Set("")
	app.Advance(0)
	if !errors.Is(second.Err(), context.Canceled) {
		t.Fatal("membership request survived closing details")
	}
}

// A link to an unjoined space opens its details over the room list. A single
// pane must not stay on the chat page that showed the preview.
func TestUnjoinedSpaceTargetKeepsRoomList(t *testing.T) {
	a, app := newMutualRoomsUITestApp(t, "en-US")
	app.Resize(390, 844)
	app.Advance(0)
	if !a.isSinglePane() {
		t.Fatal("test needs a single-pane layout")
	}
	a.leaveChat()
	app.Advance(0)
	a.roomSummaryFn = func(context.Context, string, []string) (*state.SpaceChildRoom, error) {
		return &state.SpaceChildRoom{ID: previewID, Name: "Band", IsSpace: true}, nil
	}
	a.openUnjoinedTarget(a.rootCx, "#band:example.org", nil)
	waitUntil(t, app, "space details", func() bool { return a.detailsRoom.Get() != "" })
	if a.selectedRoom.Get() != "" || a.activePane.Get() != paneRooms {
		t.Fatalf("room = %q, pane = %v, want the room list", a.selectedRoom.Get(), a.activePane.Get())
	}
}

func TestRoomPreviewCancelsLookupOnNavigation(t *testing.T) {
	a, app := newMutualRoomsUITestApp(t, "en-US")
	canceled := make(chan struct{})
	a.roomSummaryFn = func(ctx context.Context, _ string, _ []string) (*state.SpaceChildRoom, error) {
		<-ctx.Done()
		close(canceled)
		return &state.SpaceChildRoom{ID: previewID, IsSpace: true}, nil
	}
	a.openUnjoinedTarget(a.rootCx, "#room:example.org", nil)
	a.selectRoom("!r2:example.org")
	waitUntil(t, app, "canceled preview", func() bool {
		select {
		case <-canceled:
			return true
		default:
			return false
		}
	})
	app.Advance(0)
	if a.detailsRoom.Get() != "" || a.selectedRoom.Get() != "!r2:example.org" {
		t.Fatal("late summary changed the selection")
	}
}
