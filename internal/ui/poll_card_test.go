// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"math"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

func pollMessage(evtID string, poll *state.Poll) *state.Message {
	return &state.Message{
		EventID:    id.EventID("$" + evtID),
		Sender:     "@alice:example.org",
		SenderName: "Alice",
		Body:       poll.Question,
		Timestamp:  time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC),
		Poll:       poll,
	}
}

func lunchPoll() *state.Poll {
	return &state.Poll{
		Question:      "Where should we go for lunch?",
		Answers:       []state.PollAnswer{{ID: "s", Text: "Sushi", Votes: 2}, {ID: "p", Text: "Pizza", Votes: 1}},
		MaxSelections: 1,
		Voters:        3,
	}
}

func TestPollCardShowsResultsOnlyWhenAllowed(t *testing.T) {
	hidden := lunchPoll()
	disclosed := lunchPoll()
	disclosed.Disclosed = true
	disclosed.Own = []string{"p"}
	ended := lunchPoll()
	ended.Ended = true
	multi := lunchPoll()
	multi.MaxSelections = 2
	multi.Question = "Which days work?"

	_, app := newUserPillTimelineApp(t,
		pollMessage("hidden", hidden),
		pollMessage("disclosed", disclosed),
		pollMessage("ended", ended),
		pollMessage("multi", multi),
	)
	texts := app.Texts()
	for _, want := range []string{
		"Where should we go for lunch?", "Poll", "Poll Ended",
		"3 people voted · Results show when the poll ends",
		"Final results · 3 people voted",
		"Choose up to 2 answers",
		"2 votes", "1 vote",
	} {
		if !slices.Contains(texts, want) {
			t.Fatalf("%q missing from %q", want, texts)
		}
	}
	// The open undisclosed poll and the multi-answer one show no counts;
	// the disclosed poll the user voted in and the ended one do.
	if n := countOf(texts, "2 votes"); n != 2 {
		t.Fatalf("answer counts shown %d times, want 2 (disclosed and ended)", n)
	}
	if n := countOf(texts, "Where should we go for lunch?"); n != 3 {
		t.Fatalf("question shown %d times, want once per poll card", n)
	}
	if got := len(app.Query("id:poll-answer")); got != 8 {
		t.Fatalf("answer rows = %d, want 8", got)
	}
	// Without a connection nobody can vote or end a poll.
	if len(app.Query(`text:"End Poll"`)) != 0 {
		t.Fatal("End Poll offered without a connection")
	}
}

func TestPollCardFollowsPollEnd(t *testing.T) {
	a, app := newUserPillTimelineApp(t, pollMessage("poll", lunchPoll()))
	if !slices.Contains(app.Texts(), "3 people voted · Results show when the poll ends") {
		t.Fatalf("open poll footer missing from %q", app.Texts())
	}
	ended := lunchPoll()
	ended.Ended = true
	a.store.WithLock(func(st *state.Store) {
		st.ForEachRoomTimelineLocked("!pills:example.org", func(msgs []*state.Message) bool {
			msgs[0].Poll = ended
			return true
		})
	})
	a.NotifyStateChanged()
	app.Advance(0)
	if !slices.Contains(app.Texts(), "Final results · 3 people voted") {
		t.Fatalf("ended poll still shows %q", app.Texts())
	}
}

func countOf(texts []string, want string) int {
	n := 0
	for _, s := range texts {
		if s == want {
			n++
		}
	}
	return n
}

func TestPollCardReservesItsHeight(t *testing.T) {
	poll := lunchPoll()
	poll.MaxSelections = 2
	poll.Answers = append(poll.Answers, state.PollAnswer{ID: "l", Text: "A long answer that should wrap onto a second line in the card for sure"})
	msg := pollMessage("poll", poll)
	_, app := newUserPillTimelineApp(t, msg)
	cards := app.Query("id:poll-card")
	if len(cards) != 1 {
		t.Fatalf("poll cards = %d, want 1", len(cards))
	}
	measured := cards[0].Bounds().Size.Height
	width := core.Points(600)
	estimate := pollCardHeight(poll, width, 1) - 6 // minus the card's margins
	if math.Abs(float64(estimate-core.Points(measured))) > 12 {
		t.Fatalf("estimated card height %v, measured %v", estimate, measured)
	}
	noBody := *msg
	noBody.Body = ""
	with := estimateChatRowHeight(chatRow{Kind: chatRowMessage, Msg: msg}, width)
	if with < pollCardHeight(poll, width, 1) {
		t.Fatalf("row estimate %v leaves out the card", with)
	}
	if again := estimateChatRowHeight(chatRow{Kind: chatRowMessage, Msg: &noBody}, width); again != with {
		t.Fatalf("question counted twice: row estimate %v, %v without the body", with, again)
	}
	t.Logf("card estimated %v, measured %v", estimate, measured)
}

func TestNextPollSelection(t *testing.T) {
	single := &state.Poll{MaxSelections: 1}
	multi := &state.Poll{MaxSelections: 2}
	for _, tc := range []struct {
		name    string
		poll    *state.Poll
		own     []string
		press   string
		want    []string
		changed bool
	}{
		{"single picks", single, nil, "a", []string{"a"}, true},
		{"single switches", single, []string{"a"}, "b", []string{"b"}, true},
		{"single keeps", single, []string{"a"}, "a", nil, false},
		{"multi adds", multi, []string{"a"}, "b", []string{"a", "b"}, true},
		{"multi removes", multi, []string{"a", "b"}, "a", []string{"b"}, true},
		{"multi full", multi, []string{"a", "b"}, "c", nil, false},
	} {
		got, changed := nextPollSelection(tc.poll, tc.own, tc.press)
		if changed != tc.changed || !slices.Equal(got, tc.want) {
			t.Errorf("%s: got %v, %v; want %v, %v", tc.name, got, changed, tc.want, tc.changed)
		}
	}
	own := []string{"a", "b"}
	nextPollSelection(multi, own, "a")
	if !slices.Equal(own, []string{"a", "b"}) {
		t.Fatalf("nextPollSelection changed its input to %v", own)
	}
}

func TestPollResultsShown(t *testing.T) {
	if pollResultsShown(&state.Poll{}, []string{"a"}) {
		t.Fatal("undisclosed open poll shows results")
	}
	if pollResultsShown(&state.Poll{Disclosed: true}, nil) {
		t.Fatal("disclosed poll shows results before voting")
	}
	if !pollResultsShown(&state.Poll{Disclosed: true}, []string{"a"}) || !pollResultsShown(&state.Poll{Ended: true}, nil) {
		t.Fatal("results hidden after voting in a disclosed poll or after the end")
	}
}
