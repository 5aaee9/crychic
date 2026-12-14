// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"crychic/internal/hicli/database"
	"github.com/tidwall/gjson"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

// MSC3381 poll event types. Senders use the unstable types in current room
// versions and the stable ones only where extensible events are supported.
const (
	evtPollStart    = "m.poll.start"
	evtPollResponse = "m.poll.response"
	evtPollEnd      = "m.poll.end"
)

// maxPollAnswers is how many answers MSC3381 keeps of a poll.
const maxPollAnswers = 20

func isPollStartType(t string) bool {
	return t == evtPollStart || t == event.EventUnstablePollStart.Type
}

func isPollResponseType(t string) bool {
	return t == evtPollResponse || t == event.EventUnstablePollResponse.Type
}

func isPollEndType(t string) bool {
	return t == evtPollEnd || t == event.EventUnstablePollEnd.Type
}

// pollText reads an MSC1767 text block: the text/plain body of m.text, or
// the unstable org.matrix.msc1767 forms.
func pollText(obj gjson.Result) string {
	if r := obj.Get(`m\.text`); r.IsArray() {
		if t := firstExtensibleText(r); t != "" {
			return t
		}
	}
	if r := obj.Get(`org\.matrix\.msc1767\.text`); r.Type == gjson.String && r.Str != "" {
		return r.Str
	}
	if r := obj.Get(`org\.matrix\.msc1767\.message`); r.IsArray() {
		if t := firstExtensibleText(r); t != "" {
			return t
		}
	}
	return obj.Get("body").Str
}

// parsePollStart reads the poll of a poll start event, with no votes, or nil
// when evtType is no poll start or the poll offers no answers.
func parsePollStart(evtType string, raw []byte) *state.Poll {
	var block gjson.Result
	switch evtType {
	case evtPollStart:
		block = gjson.GetBytes(raw, `m\.poll`)
	case event.EventUnstablePollStart.Type:
		block = gjson.GetBytes(raw, `org\.matrix\.msc3381\.poll\.start`)
	default:
		return nil
	}
	if !block.IsObject() {
		return nil
	}
	poll := &state.Poll{
		Question: strings.TrimSpace(pollText(block.Get("question"))),
		Stable:   evtType == evtPollStart,
	}
	seen := make(map[string]bool)
	for i, a := range block.Get("answers").Array() {
		if i == maxPollAnswers {
			break
		}
		answerID := a.Get(`m\.id`).Str
		if !poll.Stable || answerID == "" {
			answerID = cmp.Or(a.Get("id").Str, answerID)
		}
		if answerID == "" || seen[answerID] {
			continue
		}
		seen[answerID] = true
		poll.Answers = append(poll.Answers, state.PollAnswer{ID: answerID, Text: strings.TrimSpace(pollText(a))})
	}
	if len(poll.Answers) == 0 {
		return nil
	}
	switch block.Get("kind").Str {
	case "m.disclosed", "org.matrix.msc3381.poll.disclosed":
		poll.Disclosed = true
	}
	poll.MaxSelections = 1
	if ms := block.Get("max_selections"); ms.Type == gjson.Number && ms.Int() > 1 {
		poll.MaxSelections = int(min(ms.Int(), int64(len(poll.Answers))))
	}
	return poll
}

// pollSelections reads the answer IDs a poll response picks. ok is false for
// a response that holds no selection list.
func pollSelections(evtType string, raw []byte) (answers []string, ok bool) {
	paths := []string{`org\.matrix\.msc3381\.poll\.response.answers`, `m\.selections`}
	if evtType == evtPollResponse {
		slices.Reverse(paths)
	}
	list := gjson.GetBytes(raw, paths[0])
	if !list.Exists() {
		list = gjson.GetBytes(raw, paths[1])
	}
	if !list.IsArray() {
		return nil, false
	}
	for _, v := range list.Array() {
		if v.Type != gjson.String {
			return nil, false
		}
		answers = append(answers, v.Str)
	}
	return answers, true
}

// pollTargetOf returns the poll a vote or poll end refers to, or "".
func pollTargetOf(ev *database.Event) id.EventID {
	if ev == nil || ev.StateKey != nil {
		return ""
	}
	t := ev.GetType().Type
	if !isPollResponseType(t) && !isPollEndType(t) {
		return ""
	}
	if ev.RelatesTo != "" {
		return ev.RelatesTo
	}
	raw := ev.Content
	if len(ev.Decrypted) > 0 {
		raw = ev.Decrypted
	}
	if gjson.GetBytes(raw, `m\.relates_to.rel_type`).Str != string(event.RelReference) {
		return ""
	}
	return id.EventID(gjson.GetBytes(raw, `m\.relates_to.event_id`).Str)
}

// sendFailed reports whether ev is a local echo that failed to send.
func sendFailed(ev *database.Event) bool {
	return ev.SendError != "" && ev.SendError != "not sent"
}

// countPollVotes returns poll with the votes and end among related, the
// events that refer to it, counted as MSC3381 says: the poll closes at its
// first valid end, sent by pollSender or a user canEnd allows; each user's
// newest vote before then counts, and a vote naming an unknown answer
// counts as none.
func countPollVotes(poll *state.Poll, pollSender id.UserID, related []*database.Event, self id.UserID, canEnd func(id.UserID) bool) *state.Poll {
	if poll == nil {
		return nil
	}
	out := *poll
	out.Answers = slices.Clone(poll.Answers)
	for i := range out.Answers {
		out.Answers[i].Votes = 0
	}
	out.Ended, out.Voters, out.Own = false, 0, nil

	evts := slices.Clone(related)
	slices.SortStableFunc(evts, func(a, b *database.Event) int {
		return cmp.Or(a.Timestamp.Time.Compare(b.Timestamp.Time), cmp.Compare(a.RowID, b.RowID))
	})
	counts := func(ev *database.Event) bool {
		return ev != nil && ev.RedactedBy == "" && !sendFailed(ev)
	}
	var endAt time.Time
	for _, ev := range evts {
		if counts(ev) && isPollEndType(ev.GetType().Type) && (ev.Sender == pollSender || (canEnd != nil && canEnd(ev.Sender))) {
			out.Ended = true
			endAt = ev.Timestamp.Time
			break
		}
	}
	known := make(map[string]int, len(out.Answers))
	for i, a := range out.Answers {
		known[a.ID] = i
	}
	votes := make(map[id.UserID][]string)
	var order []id.UserID
	for _, ev := range evts {
		evtType := ev.GetType().Type
		if !counts(ev) || !isPollResponseType(evtType) || (out.Ended && ev.Timestamp.Time.After(endAt)) {
			continue
		}
		raw := ev.Content
		if len(ev.Decrypted) > 0 {
			raw = ev.Decrypted
		}
		if _, ok := votes[ev.Sender]; !ok {
			order = append(order, ev.Sender)
		}
		votes[ev.Sender] = validPollVote(&out, known, evtType, raw)
	}
	for _, user := range order {
		picked := votes[user]
		if len(picked) == 0 {
			continue
		}
		out.Voters++
		for _, answerID := range picked {
			if idx, ok := known[answerID]; ok && idx < len(out.Answers) {
				out.Answers[idx].Votes++
			}
		}
		if user == self {
			out.Own = picked
		}
	}
	return &out
}

// validPollVote returns the answers a vote picks, cut to the poll's
// selection limit, or nil when it names an unknown answer.
func validPollVote(poll *state.Poll, known map[string]int, evtType string, raw []byte) []string {
	answers, ok := pollSelections(evtType, raw)
	if !ok {
		return nil
	}
	if len(answers) > poll.MaxSelections {
		answers = answers[:poll.MaxSelections]
	}
	var picked []string
	for _, answerID := range answers {
		if _, ok := known[answerID]; !ok {
			return nil
		}
		if !slices.Contains(picked, answerID) {
			picked = append(picked, answerID)
		}
	}
	return picked
}

// pollWithVotes returns poll, read from start, with the votes stored for it
// counted.
func (s *Service) pollWithVotes(ctx context.Context, start *database.Event, poll *state.Poll) *state.Poll {
	if poll == nil || start == nil || start.ID == "" || strings.HasPrefix(string(start.ID), "~") ||
		s.client == nil || s.client.DB == nil {
		return poll
	}
	related, err := s.client.DB.Event.GetRelatedEvents(ctx, start.RoomID, start.ID, event.RelReference, "")
	if err != nil {
		return poll
	}
	var canEnd func(id.UserID) bool
	if s.client.ClientStore != nil {
		if pl, err := s.client.ClientStore.GetPowerLevels(ctx, start.RoomID); err == nil && pl != nil {
			canEnd = func(user id.UserID) bool { return pl.GetUserLevel(user) >= pl.Redact() }
		}
	}
	var self id.UserID
	if s.client.Account != nil {
		self = s.client.Account.UserID
	}
	return countPollVotes(poll, start.Sender, related, self, canEnd)
}

// refreshPolls recounts the votes of pollIDs in roomID and updates the
// messages showing them.
func (s *Service) refreshPolls(ctx context.Context, roomID id.RoomID, pollIDs []id.EventID) {
	if s.client == nil || s.client.DB == nil || len(pollIDs) == 0 {
		return
	}
	polls := make(map[id.EventID]*state.Poll, len(pollIDs))
	for _, pollID := range pollIDs {
		if _, poll := s.loadPoll(ctx, roomID, pollID); poll != nil {
			polls[pollID] = poll
		}
	}
	if len(polls) == 0 {
		return
	}
	s.store.WithLock(func(st *state.Store) {
		st.ForEachRoomTimelineLocked(roomID, func(msgs []*state.Message) bool {
			changed := false
			for _, msg := range msgs {
				if poll, ok := polls[msg.EventID]; ok && msg.Poll != nil && !pollsEqual(msg.Poll, poll) {
					msg.Poll = poll
					changed = true
				}
			}
			return changed
		})
	})
}

// loadPoll returns the poll start event pollID of roomID and its poll with
// the votes counted, or a nil poll when pollID is no poll or was redacted.
func (s *Service) loadPoll(ctx context.Context, roomID id.RoomID, pollID id.EventID) (*database.Event, *state.Poll) {
	s.mu.Lock()
	ev := s.eventCache.GetByID(pollID)
	s.mu.Unlock()
	if ev == nil && s.client != nil && s.client.DB != nil {
		ev, _ = s.client.DB.Event.GetByID(ctx, roomID, pollID)
	}
	if ev == nil || ev.RedactedBy != "" {
		return ev, nil
	}
	raw := ev.Content
	if len(ev.Decrypted) > 0 {
		raw = ev.Decrypted
	}
	return ev, s.pollWithVotes(ctx, ev, parsePollStart(ev.GetType().Type, raw))
}

func pollsEqual(a, b *state.Poll) bool {
	return a.Question == b.Question && a.MaxSelections == b.MaxSelections && a.Disclosed == b.Disclosed &&
		a.Stable == b.Stable && a.Ended == b.Ended && a.Voters == b.Voters &&
		slices.Equal(a.Answers, b.Answers) && slices.Equal(a.Own, b.Own)
}

// addPollTarget records in targets the poll ev votes in or ends.
func addPollTarget(targets map[id.RoomID]map[id.EventID]struct{}, roomID id.RoomID, ev *database.Event) {
	pollID := pollTargetOf(ev)
	if pollID == "" || roomID == "" {
		return
	}
	if targets[roomID] == nil {
		targets[roomID] = make(map[id.EventID]struct{})
	}
	targets[roomID][pollID] = struct{}{}
}

// refreshPollTargets recounts every poll in targets.
func (s *Service) refreshPollTargets(ctx context.Context, targets map[id.RoomID]map[id.EventID]struct{}) {
	for roomID, set := range targets {
		ids := make([]id.EventID, 0, len(set))
		for pollID := range set {
			ids = append(ids, pollID)
		}
		s.refreshPolls(ctx, roomID, ids)
	}
}

// addRedactedPollTarget records in targets the poll that redactedID, a
// redacted event in roomID, voted in or ended. A redacted event may have
// lost its decrypted type, so any reference counts: refreshPolls skips
// targets that are no polls.
func (s *Service) addRedactedPollTarget(ctx context.Context, targets map[id.RoomID]map[id.EventID]struct{}, roomID id.RoomID, redactedID id.EventID) {
	s.mu.Lock()
	ev := s.eventCache.GetByID(redactedID)
	s.mu.Unlock()
	if ev == nil && s.client != nil && s.client.DB != nil {
		ev, _ = s.client.DB.Event.GetByID(ctx, roomID, redactedID)
	}
	if ev == nil || ev.RelationType != event.RelReference || ev.RelatesTo == "" {
		return
	}
	if targets[roomID] == nil {
		targets[roomID] = make(map[id.EventID]struct{})
	}
	targets[roomID][ev.RelatesTo] = struct{}{}
}
