// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli/database"
	"crychic/internal/matrix/mxerr"
	"crychic/internal/matrix/roomstate"
	"crychic/internal/state"
)

// historyPreviewLimit is how many events one page of a room preview asks for.
const historyPreviewLimit = 30

// ErrHistoryPreviewDenied reports that a room's history can only be read by
// its members.
var ErrHistoryPreviewDenied = errors.New("room history is only visible to members")

// historyPreviewUndecryptable marks encrypted events of a previewed room:
// nobody shares room keys with someone who is not in the room.
const historyPreviewUndecryptable = "not a member of the room"

// HistoryPreview is a page of a room's history read without joining the room.
type HistoryPreview struct {
	// Messages are oldest first.
	Messages []*state.Message
	// Older continues to the page before Messages; empty once the start of
	// the visible history is reached.
	Older string
}

// HistoryPreviewAllowed reports whether a room the user has not joined may
// let them read its history. Only world_readable history is visible to
// non-members; when the room's setting is unknown the server decides.
func HistoryPreviewAllowed(worldReadable, known bool) bool {
	return worldReadable || !known
}

// PreviewRoomHistory reads one page of roomID's history before from (the
// newest page when from is empty) without joining the room, as Matrix
// allows for rooms whose history is world_readable. It returns
// ErrHistoryPreviewDenied when the server only shows the history to members.
// Nothing is stored: the room is not in the local database.
func (s *Service) PreviewRoomHistory(ctx context.Context, roomID id.RoomID, from string) (*HistoryPreview, error) {
	if s == nil || s.client == nil || !s.client.IsLoggedIn() || s.client.Client == nil {
		return nil, mxerr.ErrNotLoggedIn
	}
	if roomID == "" {
		return nil, errors.New("empty room ID")
	}
	filter := &mautrix.FilterPart{LazyLoadMembers: true}
	resp, err := s.client.Client.Messages(ctx, roomID, from, "", mautrix.DirectionBackward, filter, historyPreviewLimit)
	if err != nil {
		if historyPreviewDenied(err) {
			return nil, fmt.Errorf("%w: %w", ErrHistoryPreviewDenied, err)
		}
		return nil, err
	}
	return s.decodeHistoryPreview(roomID, resp), nil
}

// PreviewRoomEventContext reads eventID and its surrounding context without
// joining roomID, as Matrix allows for world_readable rooms. It returns
// ErrHistoryPreviewDenied when the server denies non-member access. Nothing is
// stored in the local database.
func (s *Service) PreviewRoomEventContext(ctx context.Context, roomID id.RoomID, eventID id.EventID) (*HistoryPreview, error) {
	if s == nil || s.client == nil || !s.client.IsLoggedIn() || s.client.Client == nil {
		return nil, mxerr.ErrNotLoggedIn
	}
	if roomID == "" || eventID == "" {
		return nil, errors.New("empty room or event ID")
	}
	filter := &mautrix.FilterPart{LazyLoadMembers: true}
	resp, err := s.client.Client.Context(ctx, roomID, eventID, filter, historyPreviewLimit)
	if err != nil {
		if historyPreviewDenied(err) {
			return nil, fmt.Errorf("%w: %w", ErrHistoryPreviewDenied, err)
		}
		return nil, err
	}
	return s.decodeHistoryPreviewContext(roomID, resp), nil
}

func historyPreviewDenied(err error) bool {
	if errors.Is(err, mautrix.MForbidden) {
		return true
	}
	var httpErr mautrix.HTTPError
	return errors.As(err, &httpErr) && httpErr.IsStatus(http.StatusForbidden)
}

// decodeHistoryPreview turns a backward /messages page into messages, oldest
// first. Sender names come from the member events the page carries, edits and
// redactions in the page apply to their targets, and thread messages stay out
// as they do in the main timeline.
func (s *Service) decodeHistoryPreview(roomID id.RoomID, resp *mautrix.RespMessages) *HistoryPreview {
	if resp == nil {
		return &HistoryPreview{}
	}
	older := ""
	if resp.End != resp.Start {
		older = resp.End
	}
	// The /messages chunk is newest first; reverse to oldest first.
	chronological := make([]*event.Event, 0, len(resp.Chunk))
	for i := len(resp.Chunk) - 1; i >= 0; i-- {
		chronological = append(chronological, resp.Chunk[i])
	}
	return s.decodeHistoryPreviewEvents(roomID, chronological, resp.State, older)
}

// decodeHistoryPreviewContext turns a /context response into messages, oldest
// first. EventsBefore is newest first; Event and EventsAfter are oldest first.
func (s *Service) decodeHistoryPreviewContext(roomID id.RoomID, resp *mautrix.RespContext) *HistoryPreview {
	if resp == nil || resp.Event == nil {
		return &HistoryPreview{}
	}
	chronological := make([]*event.Event, 0, len(resp.EventsBefore)+1+len(resp.EventsAfter))
	for i := len(resp.EventsBefore) - 1; i >= 0; i-- {
		chronological = append(chronological, resp.EventsBefore[i])
	}
	chronological = append(chronological, resp.Event)
	chronological = append(chronological, resp.EventsAfter...)
	return s.decodeHistoryPreviewEvents(roomID, chronological, resp.State, resp.Start)
}

func (s *Service) decodeHistoryPreviewEvents(roomID id.RoomID, chronological, stateEvents []*event.Event, older string) *HistoryPreview {
	out := &HistoryPreview{Older: older}

	// Sender names come from the member events the server sends along with
	// the page, then from member events in the page itself, newest first.
	members := make(map[id.UserID]roomstate.Member)
	addMember := func(evt *event.Event) {
		if evt == nil || evt.Type != event.StateMember || evt.StateKey == nil {
			return
		}
		uid := id.UserID(*evt.StateKey)
		if _, ok := members[uid]; ok {
			return
		}
		_ = evt.Content.ParseRaw(event.StateMember)
		mc := evt.Content.AsMember()
		members[uid] = roomstate.Member{
			DisplayName: mc.Displayname,
			AvatarMXC:   mc.AvatarURL,
			Membership:  string(mc.Membership),
		}
	}
	for _, evt := range stateEvents {
		addMember(evt)
	}
	for i := len(chronological) - 1; i >= 0; i-- {
		addMember(chronological[i])
	}

	events := make([]*database.Event, 0, len(chronological))
	byID := make(map[id.EventID]*database.Event, len(chronological))
	for _, evt := range chronological {
		if evt == nil || evt.ID == "" {
			continue
		}
		if evt.RoomID == "" {
			evt.RoomID = roomID
		}
		ev := database.MautrixToEvent(evt)
		if ev.Type == event.EventEncrypted.Type {
			ev.DecryptionError = historyPreviewUndecryptable
		}
		events = append(events, ev)
		byID[ev.ID] = ev
	}

	edits := make(map[database.EventRowID]*database.Event)
	redactions := make(map[id.EventID]*database.Event)
	for _, ev := range events {
		switch {
		case ev.Type == event.EventRedaction.Type:
			redactions[ev.ID] = ev
		case ev.RelationType == event.RelReplace && ev.RelatesTo != "":
			target := byID[ev.RelatesTo]
			// Only the original sender can edit a message.
			if target == nil || target.Sender != ev.Sender {
				continue
			}
			// Events are oldest first, so the last edit seen wins.
			key := database.EventRowID(len(edits) + 1)
			edits[key] = ev
			target.LastEditRowID = key
		}
	}

	dec := eventDecoder{
		Service:    s,
		byID:       byID,
		edits:      edits,
		redactions: redactions,
		members:    members,
	}
	out.Messages = make([]*state.Message, 0, len(events))
	for _, ev := range events {
		msg := dec.convertEvent(ev)
		if msg == nil || msg.ThreadRoot != "" {
			continue
		}
		out.Messages = append(out.Messages, msg)
	}
	return out
}
