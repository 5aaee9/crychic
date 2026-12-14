// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"crychic/internal/state"
	"slices"
	"strings"
	"time"

	"crychic/internal/hicli/database"
	"crychic/internal/hicli/jsoncmd"
	"maunium.net/go/mautrix/id"
)

const (
	serverSearchPageSize = 50
	recentMentionsLimit  = 50
)

// SearchLocal runs a fast local search across synced messages.
func (s *Service) SearchLocal(ctx context.Context, query string, roomIDs []id.RoomID) ([]state.SearchHit, error) {
	evts, err := s.searchEvents(ctx, query, roomIDs, 50)
	if err != nil {
		return nil, err
	}
	return s.eventsToSearchHits(evts), nil
}

// searchEvents loads the newest stored messages matching query, newest first.
func (s *Service) searchEvents(ctx context.Context, query string, roomIDs []id.RoomID, limit int) ([]*database.Event, error) {
	if s.client == nil || s.sqlDB == nil {
		return nil, nil
	}
	ids, err := searchEventRowIDs(ctx, s.sqlDB, query, roomIDs, limit)
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	evts, err := s.client.DB.Event.GetByRowIDs(ctx, ids...)
	if err != nil {
		return nil, err
	}
	slices.SortFunc(evts, func(a, b *database.Event) int { return b.Timestamp.Compare(a.Timestamp.Time) })
	return evts, nil
}

// ServerSearchPage is one page of a server-side message search. NextBatch is
// empty on the last page.
type ServerSearchPage struct {
	Hits      []state.SearchHit
	NextBatch string
}

// SearchServer searches the messages of unencrypted rooms on the homeserver,
// newest first, continuing from nextBatch.
func (s *Service) SearchServer(ctx context.Context, query string, roomIDs []id.RoomID, nextBatch string) (*ServerSearchPage, error) {
	query = strings.TrimSpace(query)
	if query == "" || s.client == nil || s.client.API == nil {
		return &ServerSearchPage{}, nil
	}
	resp, err := s.client.API.SearchServer(ctx, &jsoncmd.SearchServerParams{
		SearchTerm: query,
		RoomIDs:    roomIDs,
		Limit:      serverSearchPageSize,
		SortByTime: true,
		NextBatch:  nextBatch,
	})
	if err != nil {
		return nil, err
	}
	page := &ServerSearchPage{Hits: s.eventsToSearchHits(resp.Events)}
	// A server that repeats the token it was given would page forever.
	if resp.NextBatch != nextBatch {
		page.NextBatch = resp.NextBatch
	}
	return page, nil
}

// GetRecentMentions returns the newest stored messages that highlighted the
// user under their push rules.
func (s *Service) GetRecentMentions(ctx context.Context, roomIDs []id.RoomID) ([]state.SearchHit, error) {
	if s.client == nil {
		return nil, nil
	}
	resp, err := s.client.GetMentions(ctx, time.Now(), database.UnreadTypeHighlight, recentMentionsLimit, roomIDs)
	if err != nil {
		return nil, err
	}
	return s.eventsToSearchHits(resp.Events), nil
}

func (s *Service) eventsToSearchHits(evts []*database.Event) []state.SearchHit {
	hits := make([]state.SearchHit, 0, len(evts))
	s.store.WithRLock(func(st *state.Store) {
		for _, evt := range evts {
			if evt == nil {
				continue
			}
			msg := s.convertEvent(evt)
			if msg == nil {
				continue
			}
			rname := string(evt.RoomID)
			if r, ok := st.Rooms[evt.RoomID]; ok && r.Name != "" {
				rname = r.Name
			} else if !ok {
				if left := st.LeftRooms[evt.RoomID]; left != nil && left.Name != "" {
					rname = left.Name
				}
			}
			hits = append(hits, state.SearchHit{
				RoomID:          evt.RoomID,
				RoomName:        rname,
				EventID:         evt.ID,
				SenderName:      msg.SenderName,
				SenderAbbr:      msg.SenderAbbr,
				SenderAvatarMXC: msg.SenderAvatarMXC,
				SenderColorIdx:  msg.SenderColorIdx,
				Body:            msg.Body,
				Timestamp:       msg.Timestamp,
			})
		}
	})
	return hits
}
