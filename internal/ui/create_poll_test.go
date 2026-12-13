// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"slices"
	"testing"

	"maunium.net/go/mautrix/id"

	"crychic/internal/matrix"
	"crychic/internal/state"
)

type pollCall struct {
	room  id.RoomID
	draft matrix.PollDraft
	rel   matrix.Relation
}

func TestCreatePollSendsDraft(t *testing.T) {
	a, app := newMutualRoomsUITestApp(t, "en-US")
	allowed := false
	a.canCreatePollFn = func(id.RoomID) bool { return allowed }
	calls := make(chan pollCall, 2)
	results := make(chan error, 2)
	a.sendPollFn = func(_ context.Context, roomID id.RoomID, draft matrix.PollDraft, rel matrix.Relation) error {
		calls <- pollCall{roomID, draft, rel}
		return <-results
	}
	app.Advance(0)

	// Without permission, the add menu shows Create Poll as disabled.
	app.Press("id:composer-add")
	app.Advance(0)
	if !app.Find("label:Create Poll").Props.Disabled {
		t.Fatal("poll menu item enabled without permission")
	}
	app.Press("id:composer-add")
	app.Advance(0)

	allowed = true
	a.rev.Update(func(n uint64) uint64 { return n + 1 })
	app.Advance(0)
	reply := &state.ReplyRef{EventID: "$m", Sender: "@alice:example.org"}
	a.composer.replyTo.Set(reply)
	app.Press("id:composer-add")
	app.Advance(0)
	app.Press("label:Create Poll")
	app.Advance(0)
	app.Find("id:create-poll")

	createButton := "id:create-poll-confirm"
	if !app.Find(createButton).Props.Disabled {
		t.Fatal("an empty poll can be created")
	}
	if got := len(app.Query("id:poll-remove-answer")); got != 0 {
		t.Fatalf("remove buttons with two answers = %d, want 0", got)
	}
	app.Type("id:create-poll >> role:textbox >> nth=0", "Lunch?")
	app.Type("id:create-poll >> role:textbox >> nth=1", "Sushi")
	app.Type("id:create-poll >> role:textbox >> nth=2", "Pizza")
	app.Press("text:Add Answer")
	app.Advance(0)
	app.Type("id:create-poll >> role:textbox >> nth=3", "Ramen")
	if got := len(app.Query("id:poll-remove-answer")); got != 3 {
		t.Fatalf("remove buttons with three answers = %d, want 3", got)
	}
	app.Press("label:Remove Answer 1")
	app.Advance(0)
	app.Press("role:switch Allow Several Answers")
	app.Advance(0)

	// A refused poll keeps the dialog.
	app.Press(createButton)
	c := <-calls
	want := matrix.PollDraft{Question: "Lunch?", Answers: []string{"Pizza", "Ramen"}, MaxSelections: 2, Disclosed: true}
	if c.room != "!r1:example.org" || c.draft.Question != want.Question || !slices.Equal(c.draft.Answers, want.Answers) ||
		c.draft.MaxSelections != want.MaxSelections || !c.draft.Disclosed || c.rel.ReplyTo != reply {
		t.Fatalf("poll call = %+v, want %+v in !r1 replying to $m", c, want)
	}
	results <- matrix.ErrInvalidPoll
	waitUntil(t, app, "error", func() bool {
		return app.Exists("text:Failed to create the poll: A poll needs a question and at least two answers")
	})
	if a.createPollTarget.Get() == nil {
		t.Fatal("a failed poll closed the dialog")
	}

	app.Press(createButton)
	<-calls
	results <- nil
	waitUntil(t, app, "dialog closed", func() bool { return a.createPollTarget.Get() == nil })
	if a.composer.replyTo.Get() != nil {
		t.Fatal("the reply stayed after the poll went out")
	}

	// Opening again starts from an empty poll.
	a.openCreatePoll(a.composer)
	app.Advance(0)
	if got := len(app.Query("id:create-poll >> role:textbox")); got != 3 {
		t.Fatalf("fields after reopening = %d, want question and two answers", got)
	}
}
