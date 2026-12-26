// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"cmp"
	"context"
	"crychic/internal/state"
	"slices"
	"strconv"
	"strings"
	"time"

	"crychic/internal/hicli/database"
	"crychic/internal/hicli/jsoncmd"
	"github.com/liustack/sqlite/search"
	"maunium.net/go/mautrix/id"
)

const (
	serverSearchPageSize = 50
	localSearchPageSize  = 50
	recentMentionsLimit  = 50
	// searchSnippetChars is about what the eight lines of a hit row show.
	searchSnippetChars = 280
)

// SearchOrder is the order of the messages a search finds.
type SearchOrder int

const (
	// SearchNewest lists the newest messages first.
	SearchNewest SearchOrder = iota
	// SearchRelevance lists first the messages that fit the query best.
	SearchRelevance
)

// SearchPage is one page of message search results. NextBatch is empty on the
// last page.
type SearchPage struct {
	Hits      []state.SearchHit
	NextBatch string
}

// partialBatch begins the NextBatch of a local search page that continues among
// the messages with only some of the words searched for.
const partialBatch = "p"

// SearchLocal searches synced messages in order. The messages with only some of
// the words, or with the characters of each inside other words, come after
// those with every word, the best fits first, marked Partial.
func (s *Service) SearchLocal(ctx context.Context, query string, roomIDs []id.RoomID, sender id.UserID, order SearchOrder, nextBatch string) (*SearchPage, error) {
	return s.searchLocalPage(ctx, query, roomIDs, sender, order, nextBatch, localSearchPageSize)
}

func (s *Service) searchLocalPage(ctx context.Context, query string, roomIDs []id.RoomID, sender id.UserID, order SearchOrder, nextBatch string, pageSize int) (*SearchPage, error) {
	page := &SearchPage{}
	if s.client == nil || s.sqlDB == nil {
		return page, nil
	}
	// A page starts at an offset among the messages with every word, or
	// after partialBatch among those with only some, which come after them.
	rest, partial := strings.CutPrefix(nextBatch, partialBatch)
	offset, err := strconv.Atoi(rest)
	if err != nil || offset < 0 {
		offset = 0
	}
	hasQuery := strings.TrimSpace(query) != ""
	var ids []database.EventRowID
	if !partial {
		if ids, err = searchEventRowIDs(ctx, s.sqlDB, query, roomIDs, sender, order, pageSize+1, offset); err != nil {
			return page, err
		}
		switch {
		case len(ids) > pageSize:
			ids = ids[:pageSize]
			page.NextBatch = strconv.Itoa(offset + pageSize)
		case hasQuery && len(ids) > 0:
			// The partial matches are the next page: these do not wait
			// for them.
			page.NextBatch = partialBatch + "0"
		case hasQuery:
			partial, offset = true, 0
		}
	}
	partialFrom := len(ids)
	if partial && hasQuery {
		some, more, err := partialEventRowIDs(ctx, s.sqlDB, query, roomIDs, sender, pageSize, offset)
		if err != nil {
			return page, err
		}
		if more {
			page.NextBatch = partialBatch + strconv.Itoa(offset+pageSize)
		}
		ids = append(ids, some...)
	}
	if len(ids) == 0 {
		return page, nil
	}
	evts, err := s.client.DB.Event.GetByRowIDs(ctx, ids...)
	if err != nil {
		return page, err
	}
	// GetByRowIDs has no ORDER BY: put the events back in the order the
	// search gave.
	at := make(map[database.EventRowID]int, len(ids))
	for i, rowID := range ids {
		at[rowID] = i
	}
	slices.SortFunc(evts, func(a, b *database.Event) int { return cmp.Compare(at[a.RowID], at[b.RowID]) })
	partialEvents := make(map[id.EventID]bool)
	for _, evt := range evts {
		if at[evt.RowID] >= partialFrom {
			partialEvents[evt.ID] = true
		}
	}
	hits, err := s.eventsToSearchHits(ctx, evts, query)
	if err != nil {
		return page, err
	}
	for i := range hits {
		hits[i].Partial = partialEvents[hits[i].EventID]
	}
	page.Hits = hits
	return page, nil
}

// SearchServer searches unencrypted room messages on the homeserver in order,
// optionally restricted to roomIDs and/or sender.
func (s *Service) SearchServer(ctx context.Context, query string, roomIDs []id.RoomID, sender id.UserID, order SearchOrder, nextBatch string) (*SearchPage, error) {
	query = strings.TrimSpace(query)
	if query == "" || s.client == nil || s.client.API == nil {
		return &SearchPage{}, nil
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
		SortByTime: order != SearchRelevance,
		NextBatch:  nextBatch,
	})
	if err != nil {
		return nil, err
	}
	evts := resp.Events
	// Guard against homeservers that ignore filter.senders.
	if sender != "" {
		evts = slices.DeleteFunc(slices.Clone(evts), func(evt *database.Event) bool {
			return evt == nil || evt.Sender != sender
		})
	}
	hits, err := s.eventsToSearchHits(ctx, evts, query)
	if err != nil {
		return nil, err
	}
	page := &SearchPage{Hits: hits}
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
	return s.eventsToSearchHits(ctx, resp.Events, "")
}

// serverMentionPages caps how many pages ServerMentions reads in one call
// while looking for mentions in the rooms asked for.
const serverMentionPages = 5

// ServerMentions lists the messages that highlighted the user, as the
// homeserver recorded them, newest first, continuing from from. It also
// covers history this device never synced. With roomIDs only mentions in
// those rooms are kept.
func (s *Service) ServerMentions(ctx context.Context, roomIDs []id.RoomID, from string) (*SearchPage, error) {
	page := &SearchPage{}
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
		hits, err := s.eventsToSearchHits(ctx, evts, "")
		if err != nil {
			return nil, err
		}
		page.Hits = append(page.Hits, hits...)
		next = resp.NextBatch
		if next == "" || len(page.Hits) > 0 {
			break
		}
	}
	page.NextBatch = next
	return page, nil
}

// searchSnippet marks the words of query in the stretch of body that holds
// them best, or is nil without a query.
func searchSnippet(body, query string) ([]search.Part, error) {
	if strings.TrimSpace(query) == "" {
		return nil, nil
	}
	return search.Snippet(database.EventSearchTokenize, body, query, searchSnippetChars)
}

func (s *Service) eventsToSearchHits(ctx context.Context, evts []*database.Event, query string) ([]state.SearchHit, error) {
	hits := make([]state.SearchHit, 0, len(evts))
	var err error
	s.store.WithRLock(func(st *state.Store) {
		for _, evt := range evts {
			if evt == nil {
				continue
			}
			msg := s.convertEvent(evt)
			if msg == nil || msg.IsIgnored {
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
			var snippet []search.Part
			if snippet, err = searchSnippet(msg.Body, query); err != nil {
				return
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
				Snippet:         snippet,
				Timestamp:       msg.Timestamp,
			})
		}
	})
	if err != nil {
		return nil, err
	}
	return s.enrichSearchHits(ctx, hits), nil
}
