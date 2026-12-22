// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"cmp"
	"context"
	"database/sql"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli/database"
	"crychic/internal/state"
)

const (
	// historyMinKeepPerRoom keeps enough recent timeline messages per room so
	// quiet chats stay readable and keep their sidebar preview after pruning.
	historyMinKeepPerRoom = 50
	historyPruneInterval  = 24 * time.Hour
)

// HistoryUsage is how many cached message events take how many bytes.
type HistoryUsage struct {
	Count int
	Bytes int64
}

// RoomHistoryUsage is the cached message history of one room.
type RoomHistoryUsage struct {
	RoomID id.RoomID
	HistoryUsage
}

// HistoryCacheUsage breaks locally cached message history down by room.
type HistoryCacheUsage struct {
	Total HistoryUsage
	// Rooms lists rooms with locally cached messages, largest first.
	Rooms []RoomHistoryUsage
}

type historyPruner struct {
	maxAge    atomic.Int64
	lastPrune atomic.Int64

	// mutMu serializes history prune and clear operations against matrix.db.
	mutMu sync.Mutex

	mu      sync.Mutex
	ctx     context.Context
	cancel  context.CancelFunc
	closed  bool
	running bool
	pending bool
	wg      sync.WaitGroup
}

func (p *historyPruner) open() {
	p.mu.Lock()
	p.closed = false
	p.mu.Unlock()
}

func (s *Service) resetHistoryPrune() {
	p := &s.historyPrune
	p.mu.Lock()
	if p.cancel != nil {
		p.cancel()
	}
	p.ctx, p.cancel = nil, nil
	p.pending = false
	p.closed = true
	p.mu.Unlock()
	p.wg.Wait()
}

// SetHistoryMaxAge updates the local message history retention duration,
// <= 0 for none, and schedules background pruning when enabled.
func (s *Service) SetHistoryMaxAge(maxAge time.Duration) {
	if s == nil {
		return
	}
	if maxAge < 0 {
		maxAge = 0
	}
	s.historyPrune.maxAge.Store(int64(maxAge))
	if maxAge > 0 {
		s.scheduleHistoryPrune()
	}
}

// HistoryMaxAge returns the local message history retention duration, or 0
// when message history does not expire.
func (s *Service) HistoryMaxAge() time.Duration {
	if s == nil {
		return 0
	}
	return time.Duration(s.historyPrune.maxAge.Load())
}

func (s *Service) maybePruneHistoryOnResume() {
	if s == nil || s.HistoryMaxAge() <= 0 {
		return
	}
	last := s.historyPrune.lastPrune.Load()
	if last != 0 && time.Since(time.Unix(0, last)) < historyPruneInterval {
		return
	}
	s.scheduleHistoryPrune()
}

func (s *Service) scheduleHistoryPrune() {
	if s == nil || s.sqlDB == nil || s.HistoryMaxAge() <= 0 {
		return
	}
	p := &s.historyPrune
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	p.pending = true
	if p.running {
		p.mu.Unlock()
		return
	}
	if p.ctx == nil {
		p.ctx, p.cancel = context.WithCancel(context.Background())
	}
	ctx := p.ctx
	p.running = true
	p.wg.Add(1)
	p.mu.Unlock()

	go func() {
		defer p.wg.Done()
		for {
			p.mu.Lock()
			if p.closed || !p.pending || ctx.Err() != nil {
				p.running = false
				p.mu.Unlock()
				return
			}
			p.pending = false
			p.mu.Unlock()

			if maxAge := s.HistoryMaxAge(); maxAge > 0 {
				if _, err := s.PruneHistoryOlderThan(ctx, maxAge); err != nil && ctx.Err() == nil {
					s.log.Warn().Err(err).Msg("Failed to prune old message history")
				} else if ctx.Err() == nil {
					p.lastPrune.Store(time.Now().UnixNano())
				}
			}
		}
	}()
}

const clearableEventPredicate = `state_key IS NULL
	AND event_id NOT LIKE '~%'
	AND rowid NOT IN (SELECT event_rowid FROM current_state)
	AND rowid NOT IN (SELECT child_event_rowid FROM space_edge WHERE child_event_rowid IS NOT NULL)
	AND rowid NOT IN (SELECT parent_event_rowid FROM space_edge WHERE parent_event_rowid IS NOT NULL)`

const eventPayloadBytesExpr = `length(content) + COALESCE(length(decrypted), 0) + length(unsigned) + COALESCE(length(local_content), 0)`

// HistoryStats returns the total count and estimated payload size of locally
// cached clearable message events for this account.
func (s *Service) HistoryStats(ctx context.Context) (HistoryUsage, error) {
	if s == nil || s.sqlDB == nil {
		return HistoryUsage{}, nil
	}
	var u HistoryUsage
	err := s.sqlDB.QueryRowContext(
		ctx,
		`SELECT COUNT(*), COALESCE(SUM(`+eventPayloadBytesExpr+`), 0) FROM event WHERE `+clearableEventPredicate,
	).Scan(&u.Count, &u.Bytes)
	return u, err
}

// HistoryCacheUsage breaks locally cached message history down by room,
// largest first. State events and unsent local echoes are excluded.
func (s *Service) HistoryCacheUsage(ctx context.Context) (HistoryCacheUsage, error) {
	if s == nil || s.sqlDB == nil {
		return HistoryCacheUsage{}, nil
	}
	rows, err := s.sqlDB.QueryContext(
		ctx,
		`SELECT room_id, COUNT(*), COALESCE(SUM(`+eventPayloadBytesExpr+`), 0)
		 FROM event
		 WHERE `+clearableEventPredicate+`
		 GROUP BY room_id`,
	)
	if err != nil {
		return HistoryCacheUsage{}, err
	}
	defer func() { _ = rows.Close() }()

	var usage HistoryCacheUsage
	for rows.Next() {
		var ru RoomHistoryUsage
		if err := rows.Scan(&ru.RoomID, &ru.Count, &ru.Bytes); err != nil {
			return HistoryCacheUsage{}, err
		}
		if ru.Count == 0 {
			continue
		}
		usage.Total.Count += ru.Count
		usage.Total.Bytes += ru.Bytes
		usage.Rooms = append(usage.Rooms, ru)
	}
	if err := rows.Err(); err != nil {
		return HistoryCacheUsage{}, err
	}
	slices.SortFunc(usage.Rooms, func(a, b RoomHistoryUsage) int {
		return cmp.Or(cmp.Compare(b.Bytes, a.Bytes), cmp.Compare(b.Count, a.Count), cmp.Compare(a.RoomID, b.RoomID))
	})
	return usage, nil
}

// ClearRoomHistory removes all locally cached clearable message events for
// roomID while keeping room state, encryption keys, and unsent echoes intact.
func (s *Service) ClearRoomHistory(ctx context.Context, roomID id.RoomID) (int64, error) {
	if s == nil || s.sqlDB == nil || roomID == "" {
		return 0, nil
	}
	release, err := s.acquireRoomPagination(ctx, roomID, true)
	if err != nil {
		return 0, err
	}
	defer release()

	s.historyPrune.mutMu.Lock()
	defer s.historyPrune.mutMu.Unlock()

	tx, err := s.sqlDB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	var freed int64
	err = tx.QueryRowContext(
		ctx,
		`SELECT COALESCE(SUM(`+eventPayloadBytesExpr+`), 0) FROM event WHERE room_id = ?1 AND `+clearableEventPredicate,
		roomID,
	).Scan(&freed)
	if err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM timeline WHERE room_id = ?1`, roomID); err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM event WHERE room_id = ?1 AND `+clearableEventPredicate, roomID); err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(
		ctx,
		`UPDATE room SET prev_batch = '', mod_timestamp = unixepoch('subsec')*1000 WHERE room_id = ?1`,
		roomID,
	); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}

	s.mu.Lock()
	delete(s.loadedRooms, roomID)
	if s.eventCache != nil {
		s.eventCache.removeRoom(roomID)
	}
	s.mu.Unlock()
	active := s.ActiveRoom()

	if s.store != nil {
		s.store.WithLock(func(st *state.Store) {
			delete(st.Timelines, roomID)
			st.TimelineRev[roomID]++
			st.DropThreadsLocked(roomID)
			delete(st.FocusedTimelines, roomID)
			if r := st.TimelineRoomLocked(roomID); r != nil {
				r.HistoryStart = state.HistoryMore
				r.Preview = state.MessagePreview{}
			}
		})
	}
	s.notify()
	if roomID == active && s.client != nil && s.client.IsLoggedIn() {
		go s.EnsureRoomLoaded(context.Background(), roomID)
	}
	return freed, nil
}

// ClearAllHistory removes all locally cached clearable message events across
// every room while preserving account credentials, encryption state, room
// metadata, and unsent local echoes.
func (s *Service) ClearAllHistory(ctx context.Context) (int64, error) {
	if s == nil || s.sqlDB == nil {
		return 0, nil
	}
	s.historyPrune.mutMu.Lock()
	defer s.historyPrune.mutMu.Unlock()

	tx, err := s.sqlDB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	var freed int64
	err = tx.QueryRowContext(
		ctx,
		`SELECT COALESCE(SUM(`+eventPayloadBytesExpr+`), 0) FROM event WHERE `+clearableEventPredicate,
	).Scan(&freed)
	if err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM timeline`); err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM event WHERE `+clearableEventPredicate); err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(
		ctx,
		`UPDATE room SET prev_batch = '', mod_timestamp = unixepoch('subsec')*1000`,
	); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}

	if _, err := s.sqlDB.ExecContext(ctx, `VACUUM`); err != nil {
		s.log.Warn().Err(err).Msg("Failed to vacuum matrix database after clearing history")
	} else {
		var busy, pages, checkpointed int
		_ = s.sqlDB.QueryRowContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`).Scan(&busy, &pages, &checkpointed)
	}

	s.mu.Lock()
	clear(s.loadedRooms)
	if s.eventCache != nil {
		s.eventCache.Clear()
	}
	s.mu.Unlock()
	active := s.ActiveRoom()

	if s.store != nil {
		s.store.WithLock(func(st *state.Store) {
			for rid := range st.Timelines {
				delete(st.Timelines, rid)
				st.TimelineRev[rid]++
				st.DropThreadsLocked(rid)
			}
			clear(st.FocusedTimelines)
			for _, r := range st.Rooms {
				r.HistoryStart = state.HistoryMore
				r.Preview = state.MessagePreview{}
			}
			for _, r := range st.LeftRooms {
				r.HistoryStart = state.HistoryMore
				r.Preview = state.MessagePreview{}
			}
		})
	}
	s.notify()
	if active != "" && s.client != nil && s.client.IsLoggedIn() {
		go s.EnsureRoomLoaded(context.Background(), active)
	}
	return freed, nil
}

type pruneCandidate struct {
	rowID      int64
	roomID     id.RoomID
	eventID    id.EventID
	bytes      int64
	inTimeline bool
}

// PruneHistoryOlderThan deletes clearable message events older than maxAge
// while retaining at least historyMinKeepPerRoom newest timeline messages per
// joined room, room previews, edits/reactions of kept messages, thread roots
// of kept thread replies, and archived left rooms.
func (s *Service) PruneHistoryOlderThan(ctx context.Context, maxAge time.Duration) (int64, error) {
	if s == nil || s.sqlDB == nil || maxAge <= 0 {
		return 0, nil
	}
	s.historyPrune.mutMu.Lock()
	defer s.historyPrune.mutMu.Unlock()

	cutoffMs := time.Now().Add(-maxAge).UnixMilli()

	tx, err := s.sqlDB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	const selectExpired = `
		WITH recent_timeline AS (
			SELECT event_rowid
			FROM (
				SELECT event_rowid,
				       ROW_NUMBER() OVER (PARTITION BY room_id ORDER BY rowid DESC) AS rn
				FROM timeline
			)
			WHERE rn <= ?1
		),
		base_keep AS (
			SELECT e.rowid, e.room_id, e.event_id, e.last_edit_rowid, e.relates_to, e.relation_type
			FROM event e
			WHERE e.state_key IS NOT NULL
			   OR e.event_id LIKE '~%'
			   OR e.timestamp >= ?2
			   OR e.room_id IN (SELECT room_id FROM left_room)
			   OR e.rowid IN (SELECT event_rowid FROM current_state)
			   OR e.rowid IN (SELECT child_event_rowid FROM space_edge WHERE child_event_rowid IS NOT NULL)
			   OR e.rowid IN (SELECT parent_event_rowid FROM space_edge WHERE parent_event_rowid IS NOT NULL)
			   OR e.rowid IN (SELECT preview_event_rowid FROM room WHERE preview_event_rowid IS NOT NULL)
			   OR e.rowid IN (SELECT event_rowid FROM recent_timeline)
		),
		keep_ids AS (
			SELECT rowid FROM base_keep
			UNION
			SELECT last_edit_rowid AS rowid FROM base_keep WHERE last_edit_rowid IS NOT NULL
			UNION
			SELECT rel.rowid
			FROM event rel
			JOIN base_keep k ON rel.room_id = k.room_id AND rel.relates_to = k.event_id
			WHERE rel.state_key IS NULL AND rel.relation_type IN ('m.replace', 'm.annotation')
			UNION
			SELECT root.rowid
			FROM event root
			JOIN base_keep k ON root.room_id = k.room_id AND root.event_id = k.relates_to
			WHERE k.relation_type = 'm.thread' AND k.relates_to IS NOT NULL
		)
		SELECT e.rowid, e.room_id, e.event_id,
		       ` + eventPayloadBytesExpr + `,
		       EXISTS(SELECT 1 FROM timeline t WHERE t.event_rowid = e.rowid)
		FROM event e
		WHERE e.rowid NOT IN (SELECT rowid FROM keep_ids)`

	rows, err := tx.QueryContext(ctx, selectExpired, historyMinKeepPerRoom, cutoffMs)
	if err != nil {
		return 0, err
	}
	var candidates []pruneCandidate
	var freed int64
	deletedByRoom := make(map[id.RoomID]map[id.EventID]struct{})
	affectedTimelineRooms := make(map[id.RoomID]struct{})
	for rows.Next() {
		var c pruneCandidate
		var inTimeline int
		if err := rows.Scan(&c.rowID, &c.roomID, &c.eventID, &c.bytes, &inTimeline); err != nil {
			_ = rows.Close()
			return 0, err
		}
		c.inTimeline = inTimeline != 0
		candidates = append(candidates, c)
		freed += c.bytes
		set := deletedByRoom[c.roomID]
		if set == nil {
			set = make(map[id.EventID]struct{})
			deletedByRoom[c.roomID] = set
		}
		set[c.eventID] = struct{}{}
		if c.inTimeline {
			affectedTimelineRooms[c.roomID] = struct{}{}
		}
	}
	if err := rows.Close(); err != nil {
		return 0, err
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	if len(candidates) == 0 {
		return 0, nil
	}

	if err := deleteEventRows(ctx, tx, candidates); err != nil {
		return 0, err
	}
	for rid := range affectedTimelineRooms {
		if _, err := tx.ExecContext(
			ctx,
			`UPDATE room SET prev_batch = ?1, mod_timestamp = unixepoch('subsec')*1000 WHERE room_id = ?2`,
			database.PrevBatchPruned,
			rid,
		); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}

	s.mu.Lock()
	if s.eventCache != nil {
		for rid := range deletedByRoom {
			s.eventCache.removeRoom(rid)
		}
	}
	s.mu.Unlock()

	if s.store != nil {
		s.store.WithLock(func(st *state.Store) {
			for rid, evIDs := range deletedByRoom {
				if tl := st.Timelines[rid]; len(tl) > 0 {
					kept := slices.DeleteFunc(slices.Clone(tl), func(m *state.Message) bool {
						if m == nil {
							return false
						}
						_, del := evIDs[m.EventID]
						return del
					})
					if len(kept) != len(tl) {
						st.Timelines[rid] = kept
						st.TimelineRev[rid]++
					}
				}
			}
			for rid := range affectedTimelineRooms {
				if r := st.TimelineRoomLocked(rid); r != nil {
					r.HistoryStart = state.HistoryMore
				}
			}
		})
	}
	s.notify()
	return freed, nil
}

func deleteEventRows(ctx context.Context, tx *sql.Tx, candidates []pruneCandidate) error {
	const chunk = 500
	for part := range slices.Chunk(candidates, chunk) {
		in := strings.TrimSuffix(strings.Repeat("?,", len(part)), ",")
		args := make([]any, len(part))
		for i, c := range part {
			args[i] = c.rowID
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM event WHERE rowid IN (`+in+`)`, args...); err != nil {
			return err
		}
	}
	return nil
}
