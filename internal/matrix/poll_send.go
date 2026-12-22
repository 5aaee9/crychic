// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"crychic/internal/hicli/database"
	"crychic/internal/matrix/mxerr"
	"go.mau.fi/util/random"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/msc"
	"crychic/internal/state"
)

// openPoll returns the poll pollID of roomID that can still take votes.
func (s *Service) openPoll(ctx context.Context, roomID id.RoomID, pollID id.EventID) (*database.Event, *state.Poll, error) {
	if s == nil || s.client == nil {
		return nil, nil, mxerr.ErrClientUnavailable
	}
	if strings.HasPrefix(string(pollID), "~") {
		return nil, nil, ErrPollSending
	}
	start, poll := s.loadPoll(ctx, roomID, pollID)
	if start == nil || poll == nil {
		return nil, nil, ErrPollNotFound
	}
	if poll.Ended {
		return nil, nil, ErrPollEnded
	}
	return start, poll, nil
}

func pollReference(pollID id.EventID) map[string]any {
	return map[string]any{"rel_type": string(event.RelReference), "event_id": string(pollID)}
}

// VotePoll sends the logged-in user's vote in the poll pollID of roomID,
// picking answers by ID; picking none takes the vote back. Unknown answers
// are dropped and the rest cut to the poll's selection limit.
func (s *Service) VotePoll(ctx context.Context, roomID id.RoomID, pollID id.EventID, answers []string) error {
	_, poll, err := s.openPoll(ctx, roomID, pollID)
	if err != nil {
		return err
	}
	picked := make([]string, 0, len(answers))
	for _, answerID := range answers {
		known := slices.ContainsFunc(poll.Answers, func(a state.PollAnswer) bool { return a.ID == answerID })
		if known && !slices.Contains(picked, answerID) && len(picked) < poll.MaxSelections {
			picked = append(picked, answerID)
		}
	}
	content := map[string]any{"m.relates_to": pollReference(pollID)}
	evtType := event.EventUnstablePollResponse
	if poll.Stable {
		evtType = event.Type{Type: msc.PollResponse.Stable, Class: event.MessageEventType}
		content[msc.PollSelections.Stable] = picked
	} else {
		content[event.EventUnstablePollResponse.Type] = map[string]any{"answers": picked}
	}
	if _, err := s.client.Send(ctx, roomID, evtType, content, false, false); err != nil {
		return err
	}
	s.refreshPolls(ctx, roomID, []id.EventID{pollID})
	s.notify()
	return nil
}

// EndPoll closes the poll pollID of roomID, so no later votes count and
// everyone sees the results. Only its sender or a user who can delete
// others' messages may end a poll.
func (s *Service) EndPoll(ctx context.Context, roomID id.RoomID, pollID id.EventID) error {
	start, poll, err := s.openPoll(ctx, roomID, pollID)
	if err != nil {
		return err
	}
	if !s.CanRedactMessage(ctx, roomID, start.Sender) {
		return ErrCannotEndPoll
	}
	text := pollEndFallback(poll)
	content := map[string]any{"m.relates_to": pollReference(pollID)}
	evtType := event.EventUnstablePollEnd
	if poll.Stable {
		evtType = event.Type{Type: msc.PollEnd.Stable, Class: event.MessageEventType}
		results := make(map[string]int, len(poll.Answers))
		for _, a := range poll.Answers {
			results[a.ID] = a.Votes
		}
		content[msc.ExtensibleText.Stable] = []map[string]string{{"body": text}}
		content[msc.PollResults.Stable] = results
	} else {
		content[event.EventUnstablePollEnd.Type] = map[string]any{}
		content[msc.PlainText.Unstable] = text
	}
	if _, err := s.client.Send(ctx, roomID, evtType, content, false, false); err != nil {
		return err
	}
	s.refreshPolls(ctx, roomID, []id.EventID{pollID})
	s.notify()
	return nil
}

// pollEndFallback is the text a poll end carries for clients without polls.
// It is protocol text, so it is not localized.
func pollEndFallback(poll *state.Poll) string {
	ended := *poll
	ended.Ended = true
	var top []string
	for _, a := range ended.Answers {
		if ended.Winning(a.ID) {
			top = append(top, a.Text)
		}
	}
	switch len(top) {
	case 0:
		return "The poll has ended. No votes were cast."
	case 1:
		return "The poll has ended. Top answer: " + top[0]
	default:
		return "The poll has ended. Top answers: " + strings.Join(top, ", ")
	}
}

// PollDraft is a poll the user is about to send.
type PollDraft struct {
	Question string
	Answers  []string
	// MaxSelections is how many answers one voter may pick, at least 1.
	MaxSelections int
	// Disclosed shows the results while the poll is open.
	Disclosed bool
}

// MinPollAnswers is the fewest answers a poll can be sent with.
const MinPollAnswers = 2

// MaxPollAnswers is the most answers a poll can be sent with; clients drop
// any after the 20th.
const MaxPollAnswers = maxPollAnswers

// Clean trims the draft and drops empty answers, then reports whether it can
// be sent: it needs a question and 2 to 20 answers.
func (d PollDraft) Clean() (PollDraft, bool) {
	out := PollDraft{Question: strings.TrimSpace(d.Question), MaxSelections: d.MaxSelections, Disclosed: d.Disclosed}
	for _, answer := range d.Answers {
		if answer = strings.TrimSpace(answer); answer != "" {
			out.Answers = append(out.Answers, answer)
		}
	}
	out.MaxSelections = max(1, min(out.MaxSelections, len(out.Answers)))
	ok := out.Question != "" && len(out.Answers) >= MinPollAnswers && len(out.Answers) <= MaxPollAnswers
	return out, ok
}

func pollTextContent(text string) []map[string]string {
	return []map[string]string{{"body": text}}
}

// pollStartContent is the unstable MSC3381 content of draft, which is what
// room versions without extensible events understand. The fallback text lists
// the answers for clients that cannot show polls.
func pollStartContent(draft PollDraft) map[string]any {
	answers := make([]map[string]any, 0, len(draft.Answers))
	fallback := []string{draft.Question}
	for i, answer := range draft.Answers {
		answers = append(answers, map[string]any{
			"id":                   random.String(16),
			msc.PlainText.Unstable: answer,
		})
		fallback = append(fallback, strconv.Itoa(i+1)+". "+answer)
	}
	kind := msc.PollUndisclosed.Unstable
	if draft.Disclosed {
		kind = msc.PollDisclosed.Unstable
	}
	return map[string]any{
		event.EventUnstablePollStart.Type: map[string]any{
			"kind":           kind,
			"max_selections": draft.MaxSelections,
			"question": map[string]any{
				msc.PlainText.Unstable: draft.Question,
				"body":                 draft.Question,
				"msgtype":              string(event.MsgText),
			},
			"answers": answers,
		},
		msc.PlainText.Unstable: strings.Join(fallback, "\n"),
	}
}

// SendPoll sends draft as a new poll in roomID, in reply to or inside the
// thread of rel.
func (s *Service) SendPoll(ctx context.Context, roomID id.RoomID, draft PollDraft, rel Relation) error {
	if s == nil || s.client == nil {
		return mxerr.ErrClientUnavailable
	}
	draft, ok := draft.Clean()
	if !ok {
		return ErrInvalidPoll
	}
	content := pollStartContent(draft)
	if relatesTo, mentions := s.relatesTo(roomID, rel); relatesTo != nil {
		content["m.relates_to"] = relatesTo
		if mentions != nil && s.client.Account != nil && rel.ReplyTo.Sender != s.client.Account.UserID {
			content["m.mentions"] = mentions
		}
	}
	return s.sendEventWithEcho(ctx, roomID, event.EventUnstablePollStart, content)
}
