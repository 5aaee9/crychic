// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"crychic/internal/hicli/database"
	"github.com/tidwall/gjson"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/msc"
	"crychic/internal/state"
)

// threadRootOf returns the thread root ev belongs to, or "" when ev is not a
// thread event.
func threadRootOf(ev *database.Event) id.EventID {
	if ev == nil || ev.RelationType != event.RelThread {
		return ""
	}
	return ev.RelatesTo
}

// replyTargetOf returns the event ev replies to. A thread event's
// is_falling_back reply only exists for clients without threads, so it is not
// a reply.
func replyTargetOf(ev *database.Event) id.EventID {
	replyID := ev.GetReplyTo()
	if replyID == "" || ev.RelationType != event.RelThread {
		return replyID
	}
	const path = `m\.relates_to.is_falling_back`
	if gjson.GetBytes(ev.Content, path).Bool() || gjson.GetBytes(ev.Decrypted, path).Bool() {
		return ""
	}
	return replyID
}

type threadAggregate struct {
	count        int
	participated bool
	latestRowID  database.EventRowID
	latestAt     time.Time
}

// queryThreadAggregates counts the locally known, unredacted replies of each
// root in roomID, skipping senders in ignored as the server aggregation does.
func queryThreadAggregates(
	ctx context.Context,
	db *sql.DB,
	roomID id.RoomID,
	roots []id.EventID,
	self id.UserID,
	ignored []id.UserID,
) (map[id.EventID]threadAggregate, error) {
	if db == nil || len(roots) == 0 {
		return nil, nil
	}
	args := []any{self, self, roomID, msc.SoftFailed.Unstable}
	var q strings.Builder
	// SQLite takes the bare rowid column from the row holding MAX(timestamp),
	// so the query must keep a single min/max aggregate.
	q.WriteString(`SELECT t.relates_to, COUNT(*), MAX(t.timestamp), t.rowid,
			SUM(t.sender = ?) > 0 OR EXISTS (
				SELECT 1 FROM event r
				WHERE r.room_id = t.room_id AND r.event_id = t.relates_to AND r.sender = ?
			)
		FROM event t
		WHERE t.room_id = ? AND t.relation_type = 'm.thread'
			AND t.redacted_by IS NULL
			AND t.unsigned ->> ? IS NULL
			AND t.relates_to IN (`)
	for i, root := range roots {
		if i > 0 {
			q.WriteString(", ")
		}
		q.WriteString("?")
		args = append(args, root)
	}
	q.WriteString(")")
	if len(ignored) > 0 {
		q.WriteString(" AND t.sender NOT IN (")
		for i, uid := range ignored {
			if i > 0 {
				q.WriteString(", ")
			}
			q.WriteString("?")
			args = append(args, uid)
		}
		q.WriteString(")")
	}
	q.WriteString(" GROUP BY t.relates_to")
	rows, err := db.QueryContext(ctx, q.String(), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make(map[id.EventID]threadAggregate)
	for rows.Next() {
		var root string
		var agg threadAggregate
		var tsMs int64
		if err := rows.Scan(&root, &agg.count, &tsMs, &agg.latestRowID, &agg.participated); err != nil {
			return nil, err
		}
		agg.latestAt = time.UnixMilli(tsMs)
		out[id.EventID(root)] = agg
	}
	return out, rows.Err()
}

// loadThreadSummaries builds the summaries of roots from the local database.
func (s *Service) loadThreadSummaries(ctx context.Context, roomID id.RoomID, roots []id.EventID) (map[id.EventID]state.ThreadSummary, error) {
	var self id.UserID
	var ignored []id.UserID
	s.store.WithRLock(func(st *state.Store) {
		self = st.Account.UserID
		ignored = st.Account.IgnoredUsers
	})
	aggs, err := queryThreadAggregates(ctx, s.sqlDB, roomID, roots, self, ignored)
	if err != nil || len(aggs) == 0 {
		return nil, err
	}
	rowIDs := make([]database.EventRowID, 0, len(aggs))
	for _, agg := range aggs {
		rowIDs = append(rowIDs, agg.latestRowID)
	}
	latest := make(map[database.EventRowID]*database.Event, len(rowIDs))
	if s.client != nil && s.client.DB != nil {
		evts, err := s.client.DB.Event.GetByRowIDs(ctx, rowIDs...)
		if err != nil {
			return nil, err
		}
		for _, ev := range evts {
			if ev != nil {
				latest[ev.RowID] = ev
			}
		}
	}
	out := make(map[id.EventID]state.ThreadSummary, len(aggs))
	for root, agg := range aggs {
		sum := state.ThreadSummary{
			Count:        agg.count,
			Participated: agg.participated,
			LatestAt:     agg.latestAt,
		}
		if ref := s.buildReplyRefFromEvent(latest[agg.latestRowID]); ref != nil {
			sum.Latest = *ref
		}
		out[root] = sum
	}
	return out, nil
}

// refreshThreadSummaries reloads the summaries of roots in roomID and reports
// whether any changed.
func (s *Service) refreshThreadSummaries(ctx context.Context, roomID id.RoomID, roots []id.EventID) bool {
	if roomID == "" || len(roots) == 0 {
		return false
	}
	sums, err := s.loadThreadSummaries(ctx, roomID, roots)
	if err != nil {
		s.log.Warn().Err(err).Stringer("room_id", roomID).Msg("Failed to load thread summaries")
		return false
	}
	var changed bool
	s.store.WithTrackedLock(func(st *state.Store) {
		changed = st.SetThreadSummariesLocked(roomID, roots, sums)
	})
	return changed
}

// refreshThreadSummariesFor reloads the summaries of every possible root in
// groups.
func (s *Service) refreshThreadSummariesFor(ctx context.Context, roomID id.RoomID, groups ...[]*database.Event) bool {
	var roots []id.EventID
	for _, g := range groups {
		roots = append(roots, threadRootCandidates(g)...)
	}
	return s.refreshThreadSummaries(ctx, roomID, roots)
}

// threadRootOfEventID returns the thread root of the event evtID in roomID.
func (s *Service) threadRootOfEventID(ctx context.Context, roomID id.RoomID, evtID id.EventID) id.EventID {
	if evtID == "" {
		return ""
	}
	return threadRootOf(s.loadEvent(ctx, roomID, evtID))
}

// refreshTouchedThreads reloads the summaries of threads that gained,
// changed, or lost replies, in rooms whose timeline is loaded.
func (s *Service) refreshTouchedThreads(ctx context.Context, roots map[id.RoomID]map[id.EventID]struct{}) bool {
	changed := false
	for roomID, set := range roots {
		tracked := false
		s.store.WithRLock(func(st *state.Store) {
			tracked = len(st.Timelines[roomID]) > 0 || st.FocusedTimelines[roomID] != nil
		})
		if !tracked || len(set) == 0 {
			continue
		}
		list := make([]id.EventID, 0, len(set))
		for root := range set {
			list = append(list, root)
		}
		if s.refreshThreadSummaries(ctx, roomID, list) {
			changed = true
		}
	}
	return changed
}

// latestMainMessageRowID returns the newest message of roomID's main
// timeline in the local database, or 0 when there is none.
func latestMainMessageRowID(ctx context.Context, db *sql.DB, roomID id.RoomID, skipRedacted bool) (database.EventRowID, error) {
	if db == nil {
		return 0, nil
	}
	var rowID database.EventRowID
	err := db.QueryRowContext(ctx, `SELECT e.rowid
		FROM timeline_chunk c
		CROSS JOIN timeline_item ti ON ti.chunk_id = c.id
		JOIN event e ON e.rowid = ti.event_rowid
		WHERE c.room_id = ? AND c.kind = 0 AND e.state_key IS NULL
			AND (NOT ? OR e.redacted_by IS NULL)
			AND COALESCE(e.relation_type, '') NOT IN ('m.thread', 'm.replace', 'm.annotation')
			AND (COALESCE(e.decrypted_type, e.type) IN ('m.room.message', 'm.sticker', 'm.room.encrypted') OR COALESCE(e.relation_type, '') <> 'm.reference')
			AND COALESCE(e.decrypted_type, e.type) NOT IN (
				'm.room.redaction', 'm.reaction',
				'm.call.candidates', 'm.call.negotiate', 'm.call.select_answer', 'm.call.sdp_stream_metadata_changed',
				?, ?, ?, ?
			)
			AND COALESCE(e.decrypted_type, e.type) NOT LIKE 'm.key.verification.%'
		ORDER BY c.sort_rank DESC, ti.seq DESC LIMIT 1`, roomID, skipRedacted,
		msc.PollResponse.Stable, msc.PollResponse.Unstable, msc.Beacon.Stable, msc.Beacon.Unstable,
	).Scan(&rowID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return rowID, err
}

// threadRootCandidates returns the IDs of evts that can be thread roots.
func threadRootCandidates(evts []*database.Event) []id.EventID {
	out := make([]id.EventID, 0, len(evts))
	for _, ev := range evts {
		if ev == nil || ev.ID == "" || ev.StateKey != nil || ev.RelationType != "" {
			continue
		}
		out = append(out, ev.ID)
	}
	return out
}
