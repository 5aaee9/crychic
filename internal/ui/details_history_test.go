// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/matrix"
	"crychic/internal/state"
)

func historyTestMessage(eventID, sender, name, body string, at time.Time) *state.Message {
	return &state.Message{
		EventID:    id.EventID(eventID),
		Sender:     id.UserID(sender),
		SenderName: name,
		SenderAbbr: state.AbbrFor(name),
		Timestamp:  at,
		Body:       body,
		MsgType:    "m.text",
	}
}

// historyFetches records the history requests a test answers.
type historyFetches struct {
	mu    sync.Mutex
	calls []string
	reply func(room id.RoomID, from string) (*matrix.HistoryPreview, error)
}

func (f *historyFetches) fetch(_ context.Context, room id.RoomID, from string) (*matrix.HistoryPreview, error) {
	f.mu.Lock()
	f.calls = append(f.calls, fmt.Sprintf("%s@%s", room, from))
	reply := f.reply
	f.mu.Unlock()
	return reply(room, from)
}

func (f *historyFetches) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

func openUnjoinedHistoryDetails(a *App, app *nsgotest.App, d *matrix.RoomDetails) {
	a.detailsData.Set(d)
	a.detailsPage.Set(detailsPageMain)
	a.detailsRoom.Set(d.ID)
	app.Advance(0)
}

func publicRoomDetails() *matrix.RoomDetails {
	return &matrix.RoomDetails{
		ID:                 "!public:example.org",
		Name:               "Lobby",
		Abbr:               "L",
		Unjoined:           true,
		JoinTarget:         "!public:example.org",
		WorldReadable:      true,
		WorldReadableKnown: true,
	}
}

func TestUnjoinedRoomPreviewsWorldReadableHistory(t *testing.T) {
	a, app := newMutualRoomsUITestApp(t, "en-US")
	now := time.Now()
	f := &historyFetches{reply: func(room id.RoomID, from string) (*matrix.HistoryPreview, error) {
		switch from {
		case "":
			return &matrix.HistoryPreview{
				Messages: []*state.Message{
					historyTestMessage("$2", "@alice:example.org", "Alice", "first visible", now.Add(-2*time.Minute)),
					historyTestMessage("$3", "@bob:example.org", "Bob", "welcome in", now.Add(-time.Minute)),
				},
				Older: "t1",
			}, nil
		case "t1":
			return &matrix.HistoryPreview{
				Messages: []*state.Message{
					historyTestMessage("$1", "@alice:example.org", "Alice", "very first", now.Add(-time.Hour)),
					// Overlaps the newest page; listed once.
					historyTestMessage("$2", "@alice:example.org", "Alice", "first visible", now.Add(-2*time.Minute)),
				},
			}, nil
		}
		return nil, errors.New("unexpected token")
	}}
	a.historyPreviewFn = f.fetch
	openUnjoinedHistoryDetails(a, app, publicRoomDetails())

	waitUntil(t, app, "the newest message on the messages row", func() bool {
		return slices.Contains(app.Texts(), "Bob: welcome in")
	})
	if got := f.calls; !slices.Equal(got, []string{"!public:example.org@"}) {
		t.Fatalf("fetches = %v, want one newest-page read", got)
	}

	// A refreshed summary of the same room keeps what was read.
	refreshed := publicRoomDetails()
	refreshed.Topic = "updated"
	a.detailsData.Set(refreshed)
	app.Advance(0)
	if f.count() != 1 {
		t.Fatalf("fetches = %v, want no new read for the same room", f.calls)
	}

	app.Press("text:Messages")
	app.Advance(0)
	if a.detailsPage.Get() != detailsPageHistory {
		t.Fatalf("page = %q, want the messages page", a.detailsPage.Get())
	}
	app.Find("id:details-history-message-$3")
	app.Find("id:details-history-message-$2")
	app.Find("text:welcome in")
	app.Find("id:details-history-footer")
	app.Find("text:Join")

	app.Press("text:Show Earlier Messages")
	waitUntil(t, app, "the earlier page", func() bool {
		return app.Exists("id:details-history-message-$1")
	})
	if got := len(app.Query("id:details-history-message-$2")); got != 1 {
		t.Fatalf("message $2 shown %d times, want once", got)
	}
	if app.Exists("text:Show Earlier Messages") {
		t.Fatal("no earlier messages remain, so the button should go")
	}
	texts := app.Texts()
	pos := func(text string) int {
		i := slices.Index(texts, text)
		if i < 0 {
			t.Fatalf("%q not shown in %v", text, texts)
		}
		return i
	}
	if !(pos("welcome in") < pos("first visible") && pos("first visible") < pos("very first")) {
		t.Fatalf("messages not newest first: %v", texts)
	}
}

func TestUnjoinedRoomHistoryMembersOnlyWithoutRequest(t *testing.T) {
	a, app := newMutualRoomsUITestApp(t, "en-US")
	f := &historyFetches{reply: func(id.RoomID, string) (*matrix.HistoryPreview, error) {
		return &matrix.HistoryPreview{}, nil
	}}
	a.historyPreviewFn = f.fetch
	d := publicRoomDetails()
	d.WorldReadable = false
	openUnjoinedHistoryDetails(a, app, d)

	app.Find("text:Only members can read the messages here")
	if f.count() != 0 {
		t.Fatalf("fetches = %v, want none for a room that is not world readable", f.calls)
	}
	app.Press("text:Messages")
	app.Advance(0)
	if a.detailsPage.Get() == detailsPageHistory && app.Exists("id:details-history-footer") {
		t.Fatal("a members-only room has no messages page")
	}
}

func TestUnjoinedRoomHistoryDeniedByServer(t *testing.T) {
	a, app := newMutualRoomsUITestApp(t, "en-US")
	f := &historyFetches{reply: func(id.RoomID, string) (*matrix.HistoryPreview, error) {
		return nil, fmt.Errorf("%w: M_FORBIDDEN", matrix.ErrHistoryPreviewDenied)
	}}
	a.historyPreviewFn = f.fetch
	d := publicRoomDetails()
	// No summary said either way, so the server decides.
	d.WorldReadable, d.WorldReadableKnown = false, false
	openUnjoinedHistoryDetails(a, app, d)

	waitUntil(t, app, "the members-only notice", func() bool {
		return slices.Contains(app.Texts(), "Only members can read the messages here")
	})
	if f.count() != 1 {
		t.Fatalf("fetches = %v, want one try", f.calls)
	}
}

func TestUnjoinedRoomHistoryRetriesAfterFailure(t *testing.T) {
	a, app := newMutualRoomsUITestApp(t, "en-US")
	fail := true
	var mu sync.Mutex
	f := &historyFetches{reply: func(id.RoomID, string) (*matrix.HistoryPreview, error) {
		mu.Lock()
		defer mu.Unlock()
		if fail {
			return nil, errors.New("network down")
		}
		return &matrix.HistoryPreview{Messages: []*state.Message{
			historyTestMessage("$1", "@alice:example.org", "Alice", "back again", time.Now()),
		}}, nil
	}}
	a.historyPreviewFn = f.fetch
	openUnjoinedHistoryDetails(a, app, publicRoomDetails())

	waitUntil(t, app, "the failure row", func() bool {
		return slices.Contains(app.Texts(), "Could not load messages")
	})
	mu.Lock()
	fail = false
	mu.Unlock()
	app.Press("text:Retry")
	waitUntil(t, app, "the message after retrying", func() bool {
		return slices.Contains(app.Texts(), "Alice: back again")
	})
	if f.count() != 2 {
		t.Fatalf("fetches = %v, want two", f.calls)
	}
}

func TestHistoryPreviewNotShownForSpacesOrJoinedRooms(t *testing.T) {
	for _, d := range []*matrix.RoomDetails{
		{ID: "!space:example.org", Name: "Space", Unjoined: true, IsSpace: true, WorldReadable: true, WorldReadableKnown: true},
		{ID: "!r1:example.org", Name: "Alpha"},
	} {
		next, load := historyPreviewStart(nil, d)
		if next != nil || load {
			t.Fatalf("%s: preview = %+v load=%v, want none", d.ID, next, load)
		}
	}
}

func TestHistoryPreviewStartTransitions(t *testing.T) {
	d := publicRoomDetails()
	next, load := historyPreviewStart(nil, d)
	if !load || next.Phase != historyPreviewLoading || next.Room != d.ID {
		t.Fatalf("first open = %+v load=%v", next, load)
	}

	// The room ID arrives with the summary of an alias.
	noID := publicRoomDetails()
	noID.ID = ""
	if next, load := historyPreviewStart(nil, noID); next != nil || load {
		t.Fatalf("no room ID yet = %+v load=%v, want to wait", next, load)
	}

	// Summary says members only; a later summary of the same room that says
	// world readable reads the history after all.
	closed := publicRoomDetails()
	closed.WorldReadable = false
	denied, load := historyPreviewStart(nil, closed)
	if load || denied.Phase != historyPreviewDenied {
		t.Fatalf("members only = %+v load=%v", denied, load)
	}
	if next, load := historyPreviewStart(denied, d); !load || next.Phase != historyPreviewLoading {
		t.Fatalf("now world readable = %+v load=%v", next, load)
	}

	// Once the server refused, a refresh does not ask again.
	refused := historyPreviewLoaded(next, nil, matrix.ErrHistoryPreviewDenied)
	if again, load := historyPreviewStart(refused, d); load || again != refused {
		t.Fatalf("after refusal = %+v load=%v", again, load)
	}

	// Another room starts over, and late answers for the old one are
	// ignored by generation.
	other := publicRoomDetails()
	other.ID = "!other:example.org"
	moved, load := historyPreviewStart(refused, other)
	if !load || moved.Room != other.ID || moved.gen == refused.gen {
		t.Fatalf("other room = %+v load=%v", moved, load)
	}
}

func TestHistoryPreviewOlderPageErrorsKeepMessages(t *testing.T) {
	cur := &historyPreview{
		Room:         "!r:example.org",
		Phase:        historyPreviewReady,
		Messages:     []*state.Message{{EventID: "$2"}},
		Older:        "t1",
		LoadingOlder: true,
	}
	failed := historyPreviewOlderLoaded(cur, nil, errors.New("boom"))
	if !failed.OlderFailed || failed.LoadingOlder || failed.Older != "t1" || len(failed.Messages) != 1 {
		t.Fatalf("after failure = %+v", failed)
	}
}
