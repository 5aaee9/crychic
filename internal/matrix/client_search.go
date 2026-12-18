// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"crychic/internal/state"
	"slices"
	"strconv"
	"strings"
	"time"

	"crychic/internal/hicli/database"
	"crychic/internal/hicli/jsoncmd"
	"maunium.net/go/mautrix/id"
)

const (
	serverSearchPageSize = 50
	localSearchPageSize  = 50
	recentMentionsLimit  = 50
)

// SearchLocal runs a fast local search across synced messages.
func (s *Service) SearchLocal(ctx context.Context, query string, roomIDs []id.RoomID) ([]state.SearchHit, error) {
	return s.SearchLocalFiltered(ctx, query, roomIDs, "")
}

// LocalSearchPage is one page of a local message search. NextCursor is empty
// on the last page.
type LocalSearchPage struct {
	Hits       []state.SearchHit
	NextCursor string
}

// SearchLocalFiltered runs a fast local search across synced messages,
// optionally restricted to roomIDs and/or sender.
func (s *Service) SearchLocalFiltered(ctx context.Context, query string, roomIDs []id.RoomID, sender id.UserID) ([]state.SearchHit, error) {
	page, err := s.SearchLocalPage(ctx, query, roomIDs, sender, 0)
	if err != nil {
		return nil, err
	}
	return page.Hits, nil
}

// SearchLocalPage returns one page of locally stored messages matching query,
// newest first, starting at offset, optionally restricted to roomIDs and/or sender.
func (s *Service) SearchLocalPage(ctx context.Context, query string, roomIDs []id.RoomID, sender id.UserID, offset int) (*LocalSearchPage, error) {
	page := &LocalSearchPage{}
	if s.client == nil || s.sqlDB == nil {
		return page, nil
	}
	if offset < 0 {
		offset = 0
	}
	ids, err := searchEventRowIDsFiltered(ctx, s.sqlDB, query, roomIDs, sender, localSearchPageSize, offset)
	if err != nil || len(ids) == 0 {
		return page, err
	}
	evts, err := s.client.DB.Event.GetByRowIDs(ctx, ids...)
	if err != nil {
		return page, err
	}
	slices.SortFunc(evts, func(a, b *database.Event) int { return b.Timestamp.Compare(a.Timestamp.Time) })
	page.Hits = s.eventsToSearchHits(ctx, evts)
	if len(ids) >= localSearchPageSize {
		page.NextCursor = strconv.Itoa(offset + localSearchPageSize)
	}
	return page, nil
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
	return s.SearchServerFiltered(ctx, query, roomIDs, "", nextBatch)
}

// SearchServerFiltered searches unencrypted room messages on the homeserver,
// optionally restricted to roomIDs and/or sender.
func (s *Service) SearchServerFiltered(ctx context.Context, query string, roomIDs []id.RoomID, sender id.UserID, nextBatch string) (*ServerSearchPage, error) {
	query = strings.TrimSpace(query)
	if query == "" || s.client == nil || s.client.API == nil {
		return &ServerSearchPage{}, nil
	}
	var senders []id.UserID
	if sender != "" {
		senders = []id.UserID{sender}
	}
	resp, err := s.client.API.SearchServer(ctx, &jsoncmd.SearchServerParams{
		SearchTerm: query,
		RoomIDs:    roomIDs,
		Senders:    senders,
		Limit:      serverSearchPageSize,
		SortByTime: true,
		NextBatch:  nextBatch,
	})
	if err != nil {
		return nil, err
	}
	evts := resp.Events
	if sender != "" {
		evts = slices.DeleteFunc(slices.Clone(evts), func(evt *database.Event) bool {
			return evt == nil || evt.Sender != sender
		})
	}
	page := &ServerSearchPage{Hits: s.eventsToSearchHits(ctx, evts)}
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
	return s.eventsToSearchHits(ctx, resp.Events), nil
}

// serverMentionPages caps how many pages ServerMentions reads in one call
// while looking for mentions in the rooms asked for.
const serverMentionPages = 5

// ServerMentions lists the messages that highlighted the user, as the
// homeserver recorded them, newest first, continuing from from. It also
// covers history this device never synced. With roomIDs only mentions in
// those rooms are kept.
func (s *Service) ServerMentions(ctx context.Context, roomIDs []id.RoomID, from string) (*ServerSearchPage, error) {
	page := &ServerSearchPage{}
	if s.client == nil {
		return page, nil
	}
	next := from
	for range serverMentionPages {
		resp, err := s.client.GetServerNotifications(ctx, next, recentMentionsLimit, true)
		if err != nil {
			return nil, err
		}
		evts := resp.Events
		if len(roomIDs) > 0 {
			evts = slices.DeleteFunc(evts, func(evt *database.Event) bool {
				return evt == nil || !slices.Contains(roomIDs, evt.RoomID)
			})
		}
		page.Hits = append(page.Hits, s.eventsToSearchHits(ctx, evts)...)
		next = resp.NextBatch
		if next == "" || len(page.Hits) > 0 {
			break
		}
	}
	page.NextBatch = next
	return page, nil
}

func (s *Service) eventsToSearchHits(ctx context.Context, evts []*database.Event) []state.SearchHit {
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
				Sender:          msg.Sender,
				SenderName:      msg.SenderName,
				SenderAbbr:      msg.SenderAbbr,
				SenderAvatarMXC: msg.SenderAvatarMXC,
				SenderColorIdx:  msg.SenderColorIdx,
				Body:            msg.Body,
				Timestamp:       msg.Timestamp,
			})
		}
	})
	return s.enrichSearchHits(ctx, hits)
}
