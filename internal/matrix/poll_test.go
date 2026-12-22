// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"crychic/internal/hicli/database"
	"github.com/tidwall/gjson"
	"go.mau.fi/util/jsontime"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/msc"
	"crychic/internal/state"
)

func TestDecryptedPollContent(t *testing.T) {
	t.Parallel()
	for _, name := range []msc.Name{msc.PollStart, msc.PollResponse, msc.PollEnd} {
		for _, form := range name.Reads() {
			t.Run(form, func(t *testing.T) {
				raw := `{}`
				related := isPollResponseType(form) || isPollEndType(form)
				if related {
					raw = `{"m.relates_to":{"rel_type":"m.reference","event_id":"$poll"}}`
				}
				content := event.Content{VeryRaw: []byte(raw)}
				if err := content.ParseRaw(event.Type{Type: form, Class: event.MessageEventType}); err != nil {
					t.Fatal(err)
				}
				ev := &database.Event{Type: event.EventEncrypted.Type, DecryptedType: form, Decrypted: content.VeryRaw}
				if related && pollTargetOf(ev) != "$poll" {
					t.Fatal("lost poll reference")
				}
			})
		}
	}
}

const unstablePollContent = `{
	"org.matrix.msc3381.poll.start": {
		"kind": "org.matrix.msc3381.poll.disclosed",
		"max_selections": 1,
		"question": {"org.matrix.msc1767.text": " Lunch? ", "body": "Lunch?", "msgtype": "m.text"},
		"answers": [
			{"id": "pizza", "org.matrix.msc1767.text": "Pizza"},
			{"id": "sushi", "org.matrix.msc1767.text": "Sushi"},
			{"id": "pizza", "org.matrix.msc1767.text": "Pizza again"},
			{"org.matrix.msc1767.text": "No ID"}
		]
	},
	"org.matrix.msc1767.text": "Lunch?\n1. Pizza\n2. Sushi"
}`

func TestParsePollStart(t *testing.T) {
	t.Parallel()
	poll := parsePollStart(event.EventUnstablePollStart.Type, []byte(unstablePollContent))
	if poll == nil {
		t.Fatal("unstable poll not parsed")
	}
	want := []state.PollAnswer{{ID: "pizza", Text: "Pizza"}, {ID: "sushi", Text: "Sushi"}}
	if poll.Question != "Lunch?" || !slices.Equal(poll.Answers, want) || !poll.Disclosed || poll.Stable || poll.MaxSelections != 1 {
		t.Fatalf("unstable poll = %+v", poll)
	}

	stable := parsePollStart(msc.PollStart.Stable, []byte(`{
		"m.poll": {
			"kind": "m.undisclosed",
			"max_selections": 5,
			"question": {"m.text": [{"mimetype": "text/html", "body": "<b>Q</b>"}, {"body": "Q"}]},
			"answers": [{"m.id": "a", "m.text": [{"body": "A"}]}, {"m.id": "b", "m.text": [{"body": "B"}]}]
		},
		"m.text": [{"body": "Q\n1. A\n2. B"}]
	}`))
	if stable == nil || stable.Question != "Q" || len(stable.Answers) != 2 || stable.Answers[1].Text != "B" ||
		stable.Disclosed || !stable.Stable || stable.MaxSelections != 2 {
		t.Fatalf("stable poll = %+v, want 2 answers, undisclosed, max 2", stable)
	}

	if p := parsePollStart(event.EventUnstablePollStart.Type, []byte(`{"org.matrix.msc3381.poll.start":{"kind":"org.example.kind","question":{"org.matrix.msc1767.text":"Q"},"answers":[{"id":"a","org.matrix.msc1767.text":"A"}]}}`)); p == nil || p.Disclosed {
		t.Fatalf("unknown kind = %+v, want undisclosed", p)
	}

	var many []string
	for i := range 25 {
		many = append(many, fmt.Sprintf(`{"id":"%d","org.matrix.msc1767.text":"%d"}`, i, i))
	}
	big := parsePollStart(event.EventUnstablePollStart.Type, []byte(`{"org.matrix.msc3381.poll.start":{"question":{"org.matrix.msc1767.text":"Q"},"max_selections":0,"answers":[`+strings.Join(many, ",")+`]}}`))
	if big == nil || len(big.Answers) != maxPollAnswers || big.MaxSelections != 1 {
		t.Fatalf("25-answer poll = %d answers, max %d; want %d, 1", len(big.Answers), big.MaxSelections, maxPollAnswers)
	}

	for name, tc := range map[string]struct{ evtType, content string }{
		"no answers":       {event.EventUnstablePollStart.Type, `{"org.matrix.msc3381.poll.start":{"question":{"body":"Lunch?"}}}`},
		"empty":            {msc.PollStart.Stable, `{}`},
		"fallback only":    {event.EventUnstablePollStart.Type, `{"org.matrix.msc1767.text":"Vote now"}`},
		"not a poll start": {event.EventMessage.Type, unstablePollContent},
	} {
		if p := parsePollStart(tc.evtType, []byte(tc.content)); p != nil {
			t.Errorf("%s: parsed %+v, want nil", name, p)
		}
	}
}

func pollVote(rowID database.EventRowID, sender id.UserID, at int64, answers ...string) *database.Event {
	quoted := make([]string, len(answers))
	for i, a := range answers {
		quoted[i] = `"` + a + `"`
	}
	return &database.Event{
		RowID:        rowID,
		ID:           id.EventID(fmt.Sprintf("$vote%d", rowID)),
		Sender:       sender,
		Type:         event.EventUnstablePollResponse.Type,
		Timestamp:    jsontime.UM(time.UnixMilli(at)),
		RelatesTo:    "$poll",
		RelationType: event.RelReference,
		Content: []byte(`{"m.relates_to":{"rel_type":"m.reference","event_id":"$poll"},` +
			`"org.matrix.msc3381.poll.response":{"answers":[` + strings.Join(quoted, ",") + `]}}`),
	}
}

func pollEnd(rowID database.EventRowID, sender id.UserID, at int64) *database.Event {
	return &database.Event{
		RowID:        rowID,
		ID:           id.EventID(fmt.Sprintf("$end%d", rowID)),
		Sender:       sender,
		Type:         event.EventUnstablePollEnd.Type,
		Timestamp:    jsontime.UM(time.UnixMilli(at)),
		RelatesTo:    "$poll",
		RelationType: event.RelReference,
		Content:      []byte(`{"m.relates_to":{"rel_type":"m.reference","event_id":"$poll"},"org.matrix.msc3381.poll.end":{}}`),
	}
}

func votesOf(p *state.Poll) map[string]int {
	out := make(map[string]int)
	for _, a := range p.Answers {
		out[a.ID] = a.Votes
	}
	return out
}

func TestCountPollVotes(t *testing.T) {
	t.Parallel()
	const (
		creator = id.UserID("@alice:example.org")
		bob     = id.UserID("@bob:example.org")
		carol   = id.UserID("@carol:example.org")
		dave    = id.UserID("@dave:example.org")
		mod     = id.UserID("@mod:example.org")
	)
	poll := &state.Poll{
		Question:      "Lunch?",
		MaxSelections: 2,
		Answers:       []state.PollAnswer{{ID: "pizza"}, {ID: "sushi"}, {ID: "tacos"}},
	}
	canEnd := func(u id.UserID) bool { return u == mod }

	t.Run("newest vote per user", func(t *testing.T) {
		redacted := pollVote(5, dave, 50, "tacos")
		redacted.RedactedBy = "$redaction"
		failed := pollVote(6, bob, 60, "tacos")
		failed.ID, failed.SendError = "~vote6", "M_FORBIDDEN"
		related := []*database.Event{
			pollVote(3, bob, 30, "sushi", "pizza", "tacos"), // cut to two answers
			pollVote(1, bob, 10, "tacos"),
			pollVote(2, carol, 20, "pizza"),
			pollVote(4, carol, 40, "unknown"), // spoils carol's vote
			pollVote(7, dave, 5, "tacos"),
			redacted, // reverts dave to his earlier vote
			failed,
			pollVote(8, creator, 15, "sushi", "sushi"),
		}
		got := countPollVotes(poll, creator, related, bob, canEnd)
		if want := map[string]int{"pizza": 1, "sushi": 2, "tacos": 1}; !mapsEqual(votesOf(got), want) {
			t.Fatalf("votes = %v, want %v", votesOf(got), want)
		}
		if got.Voters != 3 || got.Ended || !slices.Equal(got.Own, []string{"sushi", "pizza"}) {
			t.Fatalf("poll = %+v, want 3 voters, open, own sushi+pizza", got)
		}
		if poll.Answers[0].Votes != 0 {
			t.Fatal("countPollVotes changed its input")
		}
	})

	t.Run("an empty vote clears", func(t *testing.T) {
		got := countPollVotes(poll, creator, []*database.Event{pollVote(1, bob, 10, "pizza"), pollVote(2, bob, 20)}, bob, canEnd)
		if got.Voters != 0 || got.Own != nil {
			t.Fatalf("poll = %+v, want no voters", got)
		}
	})

	t.Run("votes after the end do not count", func(t *testing.T) {
		related := []*database.Event{
			pollVote(1, bob, 10, "pizza"),
			pollEnd(2, carol, 15), // carol may not end it
			pollEnd(3, creator, 20),
			pollVote(4, carol, 20, "sushi"),
			pollVote(5, bob, 30, "tacos"),
		}
		got := countPollVotes(poll, creator, related, "", canEnd)
		if !got.Ended || !mapsEqual(votesOf(got), map[string]int{"pizza": 1, "sushi": 1, "tacos": 0}) {
			t.Fatalf("poll = %+v, want ended with pizza 1, sushi 1", got)
		}
	})

	t.Run("who may end", func(t *testing.T) {
		if got := countPollVotes(poll, creator, []*database.Event{pollEnd(1, carol, 10)}, "", canEnd); got.Ended {
			t.Fatal("an end from a user without permission closed the poll")
		}
		if got := countPollVotes(poll, creator, []*database.Event{pollEnd(1, mod, 10)}, "", canEnd); !got.Ended {
			t.Fatal("an end from a moderator did not close the poll")
		}
		redacted := pollEnd(1, creator, 10)
		redacted.RedactedBy = "$r"
		if got := countPollVotes(poll, creator, []*database.Event{redacted}, "", canEnd); got.Ended {
			t.Fatal("a redacted end closed the poll")
		}
	})

	t.Run("stable votes", func(t *testing.T) {
		stable := &database.Event{
			RowID: 1, ID: "$s", Sender: bob, Type: msc.PollResponse.Stable,
			Timestamp: jsontime.UM(time.UnixMilli(10)), RelatesTo: "$poll", RelationType: event.RelReference,
			Content: []byte(`{"m.relates_to":{"rel_type":"m.reference","event_id":"$poll"},"m.selections":["tacos"]}`),
		}
		if got := countPollVotes(poll, creator, []*database.Event{stable}, "", canEnd); votesOf(got)["tacos"] != 1 {
			t.Fatalf("stable vote not counted: %+v", got)
		}
	})
}

func mapsEqual(a, b map[string]int) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

func TestPollWinning(t *testing.T) {
	t.Parallel()
	p := &state.Poll{Answers: []state.PollAnswer{{ID: "a", Votes: 2}, {ID: "b", Votes: 2}, {ID: "c"}}, Voters: 3}
	if p.Winning("a") {
		t.Fatal("an open poll has a winner")
	}
	p.Ended = true
	if !p.Winning("a") || !p.Winning("b") || p.Winning("c") {
		t.Fatal("tied answers should both win, and an answer without votes never")
	}
}

func TestConvertEventCountsPollVotes(t *testing.T) {
	t.Parallel()
	svc := newHicliTestService(t, &fakeHomeserver{})
	svc.store.WithLock(func(st *state.Store) { st.Account.UserID = inviteSelf })
	ctx := context.Background()
	rid := id.RoomID("!poll:example.org")
	if err := svc.client.DB.Room.CreateRow(ctx, rid); err != nil {
		t.Fatal(err)
	}
	start := &database.Event{
		ID: "$poll", RoomID: rid, Sender: "@alice:example.org",
		Type:      event.EventUnstablePollStart.Type,
		Content:   []byte(unstablePollContent),
		Unsigned:  []byte(`{}`),
		Timestamp: jsontime.UM(time.UnixMilli(1)),
	}
	var err error
	if start.RowID, err = svc.client.DB.Event.Upsert(ctx, start); err != nil {
		t.Fatalf("store poll: %v", err)
	}
	for _, ev := range []*database.Event{pollVote(0, inviteSelf, 10, "sushi"), pollVote(0, "@bob:example.org", 20, "sushi")} {
		ev.ID = id.EventID("$v" + string(ev.Sender))
		ev.RoomID, ev.Unsigned = rid, []byte(`{}`)
		if _, err := svc.client.DB.Event.Upsert(ctx, ev); err != nil {
			t.Fatalf("store vote: %v", err)
		}
	}

	// convertEvent is also called while holding store's write lock (e.g.
	// during LoadLocal / applySyncComplete), so pollWithVotes must not re-lock
	// s.store.
	var msg *state.Message
	svc.store.WithLock(func(*state.Store) {
		msg = svc.convertEvent(start)
	})
	if msg == nil || msg.Poll == nil || msg.UnsupportedType != "" || msg.Body != "Lunch?" {
		t.Fatalf("convertEvent = %+v, want a poll", msg)
	}
	if msg.Poll.Voters != 2 || votesOf(msg.Poll)["sushi"] != 2 || !slices.Equal(msg.Poll.Own, []string{"sushi"}) {
		t.Fatalf("poll = %+v, want 2 votes for sushi including own", msg.Poll)
	}
	if msg.AcceptsEdits() {
		t.Fatal("a poll must not accept edits")
	}
	if prev := BuildMessagePreview(msg, inviteSelf, false); prev.Kind != state.PreviewPoll || prev.Text != "Lunch?" {
		t.Fatalf("preview = %+v, want PreviewPoll Lunch?", prev)
	}

	// A new vote recounts the poll in place.
	svc.store.WithLock(func(st *state.Store) {
		st.Timelines[rid] = []*state.Message{msg}
	})
	change := pollVote(0, "@bob:example.org", 30, "pizza")
	change.ID, change.RoomID, change.Unsigned = "$change", rid, []byte(`{}`)
	if _, err := svc.client.DB.Event.Upsert(ctx, change); err != nil {
		t.Fatalf("store vote: %v", err)
	}
	targets := make(map[id.RoomID]map[id.EventID]struct{})
	addPollTarget(targets, rid, change)
	svc.refreshPollTargets(ctx, targets)
	svc.store.WithRLock(func(st *state.Store) {
		got := st.Timelines[rid][0].Poll
		if want := map[string]int{"pizza": 1, "sushi": 1}; !mapsEqual(votesOf(got), want) {
			t.Fatalf("votes after refresh = %v, want %v", votesOf(got), want)
		}
		if st.TimelineRev[rid] == 0 {
			t.Fatal("refresh did not bump the timeline revision")
		}
	})

	reply := svc.buildReplyRefFromEvent(start)
	if reply == nil || reply.UnsupportedType != "" || reply.Snippet != "Lunch?" {
		t.Fatalf("reply ref = %+v, want snippet Lunch?", reply)
	}
}

func TestPollTargetOf(t *testing.T) {
	t.Parallel()
	enc := &database.Event{
		Type: event.EventEncrypted.Type, DecryptedType: event.EventUnstablePollEnd.Type,
		Decrypted: []byte(`{"m.relates_to":{"rel_type":"m.reference","event_id":"$p"}}`),
	}
	if got := pollTargetOf(enc); got != "$p" {
		t.Fatalf("pollTargetOf(decrypted end) = %q, want $p", got)
	}
	if got := pollTargetOf(&database.Event{Type: event.EventReaction.Type, RelatesTo: "$p"}); got != "" {
		t.Fatalf("pollTargetOf(reaction) = %q, want empty", got)
	}
}

func TestVoteAndEndPoll(t *testing.T) {
	t.Parallel()
	sends := make(chan [2]string, 8)
	svc := newHicliTestService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "/send/") {
			body, _ := io.ReadAll(r.Body)
			parts := strings.Split(r.URL.Path, "/")
			sends <- [2]string{parts[len(parts)-2], string(body)}
			_, _ = io.WriteString(w, `{"event_id":"$sent`+parts[len(parts)-1]+`"}`)
			return
		}
		_, _ = io.WriteString(w, "{}")
	}))
	ctx := context.Background()
	rid := id.RoomID("!poll:example.org")
	if err := svc.client.DB.Room.CreateRow(ctx, rid); err != nil {
		t.Fatal(err)
	}
	svc.store.WithLock(func(st *state.Store) { st.Account.UserID = inviteSelf; st.Rooms[rid] = &state.Room{ID: rid} })
	storePoll := func(evtID id.EventID, sender id.UserID, evtType, content string) *state.Message {
		t.Helper()
		ev := &database.Event{ID: evtID, RoomID: rid, Sender: sender, Type: evtType, Content: []byte(content), Unsigned: []byte(`{}`), Timestamp: jsontime.UM(time.UnixMilli(1))}
		var err error
		if ev.RowID, err = svc.client.DB.Event.Upsert(ctx, ev); err != nil {
			t.Fatal(err)
		}
		msg := svc.convertEvent(ev)
		svc.store.WithLock(func(st *state.Store) { st.Timelines[rid] = append(st.Timelines[rid], msg) })
		return msg
	}
	sent := func() (string, gjson.Result) {
		t.Helper()
		select {
		case s := <-sends:
			return s[0], gjson.Parse(s[1])
		case <-time.After(3 * time.Second):
			t.Fatal("nothing sent")
			return "", gjson.Result{}
		}
	}
	pollOf := func(evtID id.EventID) *state.Poll {
		var p *state.Poll
		svc.store.WithRLock(func(st *state.Store) {
			if i := st.MessageIndexLocked(rid, evtID); i >= 0 {
				p = st.Timelines[rid][i].Poll
			}
		})
		return p
	}

	storePoll("$theirs", "@alice:example.org", event.EventUnstablePollStart.Type, unstablePollContent)
	if err := svc.VotePoll(ctx, rid, "$theirs", []string{"bogus", "sushi", "pizza"}); err != nil {
		t.Fatal(err)
	}
	if typ, body := sent(); typ != event.EventUnstablePollResponse.Type ||
		body.Get(`m\.relates_to.event_id`).Str != "$theirs" || body.Get(`org\.matrix\.msc3381\.poll\.response.answers`).Raw != `["sushi"]` {
		t.Fatalf("vote sent as %s %s", typ, body.Raw)
	}
	if p := pollOf("$theirs"); p == nil || !p.Voted("sushi") || p.Voters != 1 {
		t.Fatalf("poll after voting = %+v, want own vote for sushi", p)
	}
	if err := svc.VotePoll(ctx, rid, "$theirs", nil); err != nil {
		t.Fatal(err)
	}
	if _, body := sent(); body.Get(`org\.matrix\.msc3381\.poll\.response.answers`).Raw != `[]` {
		t.Fatalf("cleared vote sent as %s", body.Raw)
	}
	if err := svc.EndPoll(ctx, rid, "$theirs"); !errors.Is(err, ErrCannotEndPoll) {
		t.Fatalf("EndPoll(someone else's poll) = %v, want ErrCannotEndPoll", err)
	}
	if err := svc.VotePoll(ctx, rid, "$nothing", []string{"a"}); !errors.Is(err, ErrPollNotFound) {
		t.Fatalf("VotePoll(no poll) = %v, want ErrPollNotFound", err)
	}

	storePoll("$mine", inviteSelf, msc.PollStart.Stable, `{"m.poll":{"kind":"m.disclosed","max_selections":2,"question":{"m.text":[{"body":"Q"}]},"answers":[{"m.id":"a","m.text":[{"body":"A"}]},{"m.id":"b","m.text":[{"body":"B"}]}]}}`)
	if err := svc.VotePoll(ctx, rid, "$mine", []string{"b", "a"}); err != nil {
		t.Fatal(err)
	}
	if typ, body := sent(); typ != msc.PollResponse.Stable || body.Get(`m\.selections`).Raw != `["b","a"]` {
		t.Fatalf("stable vote sent as %s %s", typ, body.Raw)
	}
	if err := svc.EndPoll(ctx, rid, "$mine"); err != nil {
		t.Fatal(err)
	}
	typ, body := sent()
	if typ != msc.PollEnd.Stable || body.Get(`m\.relates_to.rel_type`).Str != "m.reference" ||
		body.Get(`m\.text.0.body`).Str != "The poll has ended. Top answers: A, B" || body.Get(`m\.poll\.results.a`).Int() != 1 {
		t.Fatalf("end sent as %s %s", typ, body.Raw)
	}
	if p := pollOf("$mine"); p == nil || !p.Ended {
		t.Fatalf("poll after ending = %+v, want ended", p)
	}
	if err := svc.VotePoll(ctx, rid, "$mine", []string{"a"}); !errors.Is(err, ErrPollEnded) {
		t.Fatalf("VotePoll(ended) = %v, want ErrPollEnded", err)
	}
}

func TestConcurrentPollRefreshKeepsNewestState(t *testing.T) {
	t.Parallel()
	svc := newHicliTestService(t, http.NotFoundHandler())
	ctx := t.Context()
	rid := id.RoomID("!poll:example.org")
	if err := svc.client.DB.Room.CreateRow(ctx, rid); err != nil {
		t.Fatal(err)
	}
	store := func(ev *database.Event) *database.Event {
		t.Helper()
		ev.RoomID, ev.Sender, ev.Unsigned = rid, inviteSelf, []byte(`{}`)
		var err error
		if ev.RowID, err = svc.client.DB.Event.Upsert(ctx, ev); err != nil {
			t.Fatal(err)
		}
		return ev
	}
	// Looking these up keeps the older refresh busy after it read the poll.
	missing := make([]id.EventID, 500)
	for i := range missing {
		missing[i] = id.EventID(fmt.Sprintf("$missing%d", i))
	}
	for i := range 10 {
		pollID := id.EventID(fmt.Sprintf("$poll%d", i))
		msg := svc.convertEvent(store(&database.Event{ID: pollID, Type: event.EventUnstablePollStart.Type, Content: []byte(unstablePollContent), Timestamp: jsontime.UM(time.UnixMilli(1))}))
		svc.store.WithLock(func(st *state.Store) { st.Timelines[rid] = []*state.Message{msg} })
		var older sync.WaitGroup
		older.Go(func() { svc.refreshPolls(ctx, rid, append([]id.EventID{pollID}, missing...)) })
		svc.refreshPolls(ctx, rid, []id.EventID{pollID})
		store(&database.Event{
			ID: "$end" + pollID[1:], Type: event.EventUnstablePollEnd.Type, Content: []byte(`{}`), Timestamp: jsontime.UM(time.UnixMilli(2)),
			RelatesTo: pollID, RelationType: event.RelReference,
		})
		svc.refreshPolls(ctx, rid, []id.EventID{pollID})
		older.Wait()
		svc.store.WithRLock(func(st *state.Store) {
			if p := st.Timelines[rid][0].Poll; p == nil || !p.Ended {
				t.Fatalf("poll %d after ending = %+v, want ended", i, p)
			}
		})
	}
}

func TestPollEndFallback(t *testing.T) {
	t.Parallel()
	p := &state.Poll{Answers: []state.PollAnswer{{ID: "a", Text: "A", Votes: 1}, {ID: "b", Text: "B"}}, Voters: 1}
	if got := pollEndFallback(p); got != "The poll has ended. Top answer: A" {
		t.Fatalf("fallback = %q", got)
	}
	if got := pollEndFallback(&state.Poll{Answers: p.Answers[1:]}); got != "The poll has ended. No votes were cast." {
		t.Fatalf("fallback without votes = %q", got)
	}
}

func TestPollDraftClean(t *testing.T) {
	t.Parallel()
	d, ok := PollDraft{Question: " Lunch? ", Answers: []string{" Sushi ", "", "  ", "Pizza"}, MaxSelections: 5}.Clean()
	if !ok || d.Question != "Lunch?" || !slices.Equal(d.Answers, []string{"Sushi", "Pizza"}) || d.MaxSelections != 2 {
		t.Fatalf("Clean() = %+v, %v", d, ok)
	}
	if d, _ := (PollDraft{Question: "Q", Answers: []string{"a", "b"}}).Clean(); d.MaxSelections != 1 {
		t.Fatalf("MaxSelections = %d, want 1", d.MaxSelections)
	}
	for _, bad := range []PollDraft{
		{Question: " ", Answers: []string{"a", "b"}},
		{Question: "Q", Answers: []string{"a", " "}},
		{Question: "Q", Answers: make([]string, 21)},
	} {
		if bad.Question == "Q" && len(bad.Answers) == 21 {
			for i := range bad.Answers {
				bad.Answers[i] = fmt.Sprint(i)
			}
		}
		if _, ok := bad.Clean(); ok {
			t.Fatalf("Clean(%+v) ok, want refused", bad)
		}
	}
}

func TestSendPoll(t *testing.T) {
	t.Parallel()
	sends := make(chan [2]string, 2)
	svc := newHicliTestService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "/send/") {
			body, _ := io.ReadAll(r.Body)
			parts := strings.Split(r.URL.Path, "/")
			sends <- [2]string{parts[len(parts)-2], string(body)}
			_, _ = io.WriteString(w, `{"event_id":"$newpoll"}`)
			return
		}
		_, _ = io.WriteString(w, "{}")
	}))
	ctx := context.Background()
	rid := id.RoomID("!poll:example.org")
	if err := svc.client.DB.Room.CreateRow(ctx, rid); err != nil {
		t.Fatal(err)
	}
	svc.store.WithLock(func(st *state.Store) { st.Account.UserID = inviteSelf; st.Rooms[rid] = &state.Room{ID: rid} })

	if err := svc.SendPoll(ctx, rid, PollDraft{Question: "Q", Answers: []string{"only"}}, Relation{}); !errors.Is(err, ErrInvalidPoll) {
		t.Fatalf("SendPoll(one answer) = %v, want ErrInvalidPoll", err)
	}
	draft := PollDraft{Question: "Lunch?", Answers: []string{"Sushi", " ", "Pizza"}, MaxSelections: 2, Disclosed: true}
	if err := svc.SendPoll(ctx, rid, draft, Relation{Thread: "$root"}); err != nil {
		t.Fatal(err)
	}
	var typ, raw string
	select {
	case s := <-sends:
		typ, raw = s[0], s[1]
	case <-time.After(3 * time.Second):
		t.Fatal("nothing sent")
	}
	body := gjson.Parse(raw)
	if typ != event.EventUnstablePollStart.Type || body.Get(`m\.relates_to.rel_type`).Str != "m.thread" ||
		body.Get(`org\.matrix\.msc1767\.text`).Str != "Lunch?\n1. Sushi\n2. Pizza" {
		t.Fatalf("poll sent as %s %s", typ, raw)
	}
	poll := parsePollStart(typ, []byte(raw))
	if poll == nil || poll.Question != "Lunch?" || len(poll.Answers) != 2 || poll.Answers[1].Text != "Pizza" ||
		poll.MaxSelections != 2 || !poll.Disclosed || poll.Stable || poll.Answers[0].ID == poll.Answers[1].ID {
		t.Fatalf("sent poll reads back as %+v", poll)
	}
}
