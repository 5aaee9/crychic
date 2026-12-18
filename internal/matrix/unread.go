// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"crychic/internal/hicli/database"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

// unreadByThreadQuery counts the unread events of a room per thread, "main"
// for the main timeline. hicli's own counts ignore thread_id, so one thread's
// receipt would clear every other thread.
//
// An unthreaded receipt marks everything before it read, except that hicli
// also files the user's own messages as unthreaded receipts, overwriting the
// previous one; one on a thread event therefore only counts for that thread,
// and the user's own messages each read their own thread or main timeline.
// A thread the user never read or wrote in counts as read up to the main
// timeline's read position.
// Like hicli, a room without any receipt or message of the user has nothing
// unread.
const unreadByThreadQuery = `
	WITH own AS (
		SELECT th, MAX(upto) AS upto FROM (
			SELECT CASE
					WHEN rc.thread_id <> '' THEN rc.thread_id
					WHEN e.relation_type = 'm.thread' THEN e.relates_to
					ELSE ''
				END AS th,
				t.rowid AS upto
			FROM receipt rc
			JOIN event e ON e.room_id = rc.room_id AND e.event_id = rc.event_id
			JOIN timeline t ON t.event_rowid = e.rowid
			WHERE rc.room_id = ?1 AND rc.user_id = ?2 AND rc.receipt_type IN ('m.read', 'm.read.private')
			UNION ALL
			SELECT CASE WHEN e.relation_type = 'm.thread' THEN e.relates_to ELSE 'main' END,
				t.rowid
			FROM timeline t JOIN event e ON e.rowid = t.event_rowid
			WHERE t.room_id = ?1 AND e.sender = ?2 AND e.state_key IS NULL
				AND COALESCE(e.relation_type, '') IN ('', 'm.thread')
		)
		GROUP BY th
	),
	base AS (
		SELECT (SELECT upto FROM own WHERE th = '') AS all_upto,
			(SELECT upto FROM own WHERE th = 'main') AS main_upto,
			-- No unread event precedes the lowest read position, unless a
			-- thread falls back to the start of the room.
			CASE WHEN EXISTS (SELECT 1 FROM own WHERE th IN ('', 'main'))
				THEN (SELECT MIN(upto) FROM own) ELSE 0 END AS floor
	),
	pending AS (
		SELECT CASE WHEN e.relation_type = 'm.thread' THEN e.relates_to ELSE 'main' END AS th,
			t.rowid AS pos, e.unread_type AS ut
		FROM timeline t JOIN event e ON e.rowid = t.event_rowid
		WHERE t.room_id = ?1 AND t.rowid > (SELECT floor FROM base)
			AND e.unread_type > 0 AND e.redacted_by IS NULL
	)
	SELECT p.th,
		SUM((p.ut & 1) <> 0), SUM((p.ut & 2) <> 0), SUM((p.ut & 4) <> 0), SUM((p.ut & 16) <> 0)
	FROM pending p
	CROSS JOIN base b
	LEFT JOIN own o ON o.th = p.th
	WHERE EXISTS (SELECT 1 FROM own)
		AND p.pos > MAX(COALESCE(b.all_upto, 0), COALESCE(o.upto, b.main_upto, 0))
	GROUP BY p.th`

// queryUnreadByThread returns roomID's unread counts per thread root, with
// the main timeline's under event.ReadReceiptThreadMain.
func queryUnreadByThread(ctx context.Context, db *sql.DB, roomID id.RoomID, self id.UserID) (map[string]state.UnreadCounts, error) {
	if db == nil || self == "" {
		return nil, nil
	}
	rows, err := db.QueryContext(ctx, unreadByThreadQuery, roomID, self)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make(map[string]state.UnreadCounts)
	for rows.Next() {
		var th string
		var c state.UnreadCounts
		if err := rows.Scan(&th, &c.Messages, &c.Notifications, &c.Highlights, &c.Mentions); err != nil {
			return nil, err
		}
		out[th] = c
	}
	return out, rows.Err()
}

// unreadGapQuery describes a room whose read position may lie before its
// stored timeline: whether that position is stored (own_local, the same rows
// as unreadByThreadQuery's "own"), whether the user has a read receipt at
// all, whether older history can still be fetched, and the stored unread
// events, which all follow the read position when it is not stored.
const unreadGapQuery = `
	SELECT
		EXISTS (
			SELECT 1 FROM receipt rc
			JOIN event e ON e.room_id = rc.room_id AND e.event_id = rc.event_id
			JOIN timeline t ON t.event_rowid = e.rowid
			WHERE rc.room_id = ?1 AND rc.user_id = ?2 AND rc.receipt_type IN ('m.read', 'm.read.private')
		) OR EXISTS (
			SELECT 1 FROM timeline t JOIN event e ON e.rowid = t.event_rowid
			WHERE t.room_id = ?1 AND e.sender = ?2 AND e.state_key IS NULL
				AND COALESCE(e.relation_type, '') IN ('', 'm.thread')
		),
		EXISTS (SELECT 1 FROM receipt WHERE room_id = ?1 AND user_id = ?2 AND receipt_type IN ('m.read', 'm.read.private')),
		COALESCE((SELECT prev_batch FROM room WHERE room_id = ?1), '') NOT IN ('', ?3),
		(SELECT COUNT(*) FROM timeline t JOIN event e ON e.rowid = t.event_rowid
			WHERE t.room_id = ?1 AND e.unread_type > 0 AND e.redacted_by IS NULL AND e.sender <> ?2),
		(SELECT COUNT(*) FROM timeline t JOIN event e ON e.rowid = t.event_rowid
			WHERE t.room_id = ?1 AND (e.unread_type & 2) <> 0 AND e.redacted_by IS NULL AND e.sender <> ?2),
		(SELECT COUNT(*) FROM timeline t JOIN event e ON e.rowid = t.event_rowid
			WHERE t.room_id = ?1 AND (e.unread_type & 4) <> 0 AND e.redacted_by IS NULL AND e.sender <> ?2),
		(SELECT COUNT(*) FROM timeline t JOIN event e ON e.rowid = t.event_rowid
			WHERE t.room_id = ?1 AND (e.unread_type & 16) <> 0 AND e.redacted_by IS NULL AND e.sender <> ?2)`

type unreadGap struct {
	ownLocal   bool
	hasReceipt bool
	moreBefore bool
	stored     state.UnreadCounts
}

// unknownUnread reports unread events whose count needs the read position,
// which is older than the stored timeline.
func (g unreadGap) unknownUnread() bool {
	return !g.ownLocal && g.hasReceipt && g.stored.Messages > 0
}

func queryUnreadGap(ctx context.Context, db *sql.DB, roomID id.RoomID, self id.UserID) (unreadGap, error) {
	var g unreadGap
	err := db.QueryRowContext(ctx, unreadGapQuery, roomID, self, database.PrevBatchPaginationComplete).
		Scan(&g.ownLocal, &g.hasReceipt, &g.moreBefore, &g.stored.Messages, &g.stored.Notifications, &g.stored.Highlights, &g.stored.Mentions)
	return g, err
}

// unreadMentionsQuery lists unread highlight/mention events (matching
// UnreadTypeHighlight | UnreadTypeMention = 20) in chronological timeline order.
const unreadMentionsQuery = `
	WITH own AS (
		SELECT th, MAX(upto) AS upto FROM (
			SELECT CASE
					WHEN rc.thread_id <> '' THEN rc.thread_id
					WHEN e.relation_type = 'm.thread' THEN e.relates_to
					ELSE ''
				END AS th,
				t.rowid AS upto
			FROM receipt rc
			JOIN event e ON e.room_id = rc.room_id AND e.event_id = rc.event_id
			JOIN timeline t ON t.event_rowid = e.rowid
			WHERE rc.room_id = ?1 AND rc.user_id = ?2 AND rc.receipt_type IN ('m.read', 'm.read.private')
			UNION ALL
			SELECT CASE WHEN e.relation_type = 'm.thread' THEN e.relates_to ELSE 'main' END,
				t.rowid
			FROM timeline t JOIN event e ON e.rowid = t.event_rowid
			WHERE t.room_id = ?1 AND e.sender = ?2 AND e.state_key IS NULL
				AND COALESCE(e.relation_type, '') IN ('', 'm.thread')
		)
		GROUP BY th
	),
	base AS (
		SELECT (SELECT upto FROM own WHERE th = '') AS all_upto,
			(SELECT upto FROM own WHERE th = 'main') AS main_upto,
			CASE WHEN EXISTS (SELECT 1 FROM own WHERE th IN ('', 'main'))
				THEN (SELECT MIN(upto) FROM own) ELSE 0 END AS floor
	),
	pending AS (
		SELECT CASE WHEN e.relation_type = 'm.thread' THEN e.relates_to ELSE 'main' END AS th,
			t.rowid AS pos, e.event_id, e.sender, e.timestamp
		FROM timeline t JOIN event e ON e.rowid = t.event_rowid
		WHERE t.room_id = ?1 AND t.rowid > (SELECT floor FROM base)
			AND (e.unread_type & 20) <> 0 AND e.redacted_by IS NULL
	)
	SELECT p.event_id, CASE WHEN p.th = 'main' THEN '' ELSE p.th END, p.sender, p.timestamp
	FROM pending p
	CROSS JOIN base b
	LEFT JOIN own o ON o.th = p.th
	WHERE EXISTS (SELECT 1 FROM own)
		AND p.pos > MAX(COALESCE(b.all_upto, 0), COALESCE(o.upto, b.main_upto, 0))
	ORDER BY p.pos ASC`

const unreadGapMentionsQuery = `
	SELECT e.event_id,
		CASE WHEN e.relation_type = 'm.thread' THEN COALESCE(e.relates_to, '') ELSE '' END,
		e.sender, e.timestamp
	FROM timeline t JOIN event e ON e.rowid = t.event_rowid
	WHERE t.room_id = ?1 AND (e.unread_type & 20) <> 0 AND e.redacted_by IS NULL AND e.sender <> ?2
	ORDER BY t.rowid ASC`

func queryUnreadMentions(ctx context.Context, db *sql.DB, roomID id.RoomID, self id.UserID, gapFallback bool) ([]state.UnreadMention, error) {
	if db == nil || self == "" {
		return nil, nil
	}
	q := unreadMentionsQuery
	if gapFallback {
		q = unreadGapMentionsQuery
	}
	rows, err := db.QueryContext(ctx, q, roomID, self)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []state.UnreadMention
	for rows.Next() {
		var evID, threadRoot, sender string
		var tsMs int64
		if err := rows.Scan(&evID, &threadRoot, &sender, &tsMs); err != nil {
			return nil, err
		}
		out = append(out, state.UnreadMention{
			EventID:    id.EventID(evID),
			ThreadRoot: id.EventID(threadRoot),
			Sender:     id.UserID(sender),
			Timestamp:  time.UnixMilli(tsMs),
		})
	}
	return out, rows.Err()
}

// historySearchLimit bounds how many older events are fetched per room to find
// the read position; beyond it the badge keeps the stored count as a lower bound.
const historySearchLimit = 1000

// refreshUnreadCounts recomputes the unread counts of rooms from the local
// database: each room's badge counts its main timeline and all its threads.
// A room whose read position is older than its stored timeline counts its
// stored unread events as a lower bound while older events are fetched. Rooms without
// a stored message to preview fetch older events the same way.
func (s *Service) refreshUnreadCounts(ctx context.Context, rooms []id.RoomID) {
	if s.sqlDB == nil || len(rooms) == 0 {
		return
	}
	self := s.selfUserID()
	previewMissing := make(map[id.RoomID]bool)
	s.store.WithRLock(func(st *state.Store) {
		for _, roomID := range rooms {
			if r := st.Rooms[roomID]; r != nil && !r.IsSpace && r.Preview.Kind == state.PreviewNone {
				previewMissing[roomID] = true
			}
		}
	})
	previewRows := make(map[database.EventRowID]id.RoomID)
	type result struct {
		room       id.RoomID
		total      state.UnreadCounts
		main       int
		threads    map[id.EventID]state.UnreadCounts
		followed   map[id.EventID]bool
		mentions   []state.UnreadMention
		lowerBound bool
	}
	results := make([]result, 0, len(rooms))
	for _, roomID := range rooms {
		byThread, err := queryUnreadByThread(ctx, s.sqlDB, roomID, self)
		if err != nil {
			s.log.Warn().Err(err).Stringer("room_id", roomID).Msg("Failed to count unread messages")
			continue
		}
		res := result{room: roomID, threads: make(map[id.EventID]state.UnreadCounts)}
		gapFallback := false
		if len(byThread) == 0 || previewMissing[roomID] {
			gap, err := queryUnreadGap(ctx, s.sqlDB, roomID, self)
			searched := s.historySearch.searched(roomID)
			if err != nil {
				s.log.Warn().Err(err).Stringer("room_id", roomID).Msg("Failed to check unread read position")
			} else if previewMissing[roomID] {
				if rowID, err := latestMainMessageRowID(ctx, s.sqlDB, roomID); err == nil && rowID != 0 {
					previewRows[rowID] = roomID
				} else if err == nil && gap.moreBefore && !searched {
					s.queueHistorySearch(roomID)
				}
			}
			if err == nil && len(byThread) == 0 && gap.unknownUnread() {
				// Every stored unread event follows the read position, so they
				// count as a lower bound while older history is missing.
				res.total, res.main = gap.stored, gap.stored.Messages
				res.lowerBound = gap.moreBefore
				gapFallback = true
				if gap.moreBefore && !searched && gap.stored.Messages < historySearchLimit {
					s.queueHistorySearch(roomID)
				}
			}
		}
		for th, c := range byThread {
			if th == string(event.ReadReceiptThreadMain) {
				res.total = res.total.Add(c)
				res.main = c.Messages
			} else {
				res.threads[id.EventID(th)] = c
			}
		}
		res.followed = s.followedThreads(ctx, roomID, res.threads)
		for root := range res.followed {
			res.total = res.total.Add(res.threads[root])
		}
		if res.total.Highlights > 0 || res.total.Mentions > 0 {
			mentions, err := queryUnreadMentions(ctx, s.sqlDB, roomID, self, gapFallback)
			if err != nil {
				s.log.Warn().Err(err).Stringer("room_id", roomID).Msg("Failed to list unread mentions")
			} else {
				for i := range mentions {
					name := s.resolveMemberName(roomID, mentions[i].Sender)
					mentions[i].SenderName = name
					mentions[i].SenderAbbr = state.AbbrFor(name)
					mentions[i].SenderAvatarMXC = s.resolveMemberAvatar(roomID, mentions[i].Sender)
					mentions[i].SenderColorIdx = state.ColorIndexFor(string(mentions[i].Sender))
				}
				res.mentions = mentions
			}
		}
		results = append(results, res)
	}
	s.store.WithLock(func(st *state.Store) {
		for _, res := range results {
			if r := st.Rooms[res.room]; r != nil {
				r.UnreadMessages = res.total.Messages
				r.UnreadNotifs = res.total.Notifications
				r.UnreadHighlights = res.total.Highlights
				r.UnreadMentions = res.total.Mentions
				r.UnreadMainMessages = res.main
				r.UnreadLowerBound = res.lowerBound
			}
			st.SetThreadUnreadLocked(res.room, res.threads, res.followed)
			st.SetUnreadMentionsLocked(res.room, res.mentions)
		}
		st.RebuildSpacesLocked()
	})
	s.resolveMissingRoomPreviews(previewRows)
}

// followedThreads returns the threads of unread that the user follows: those
// they took part in, by the local database or the server's summary, and those
// that mention them. Only these count towards the room and notify.
func (s *Service) followedThreads(ctx context.Context, roomID id.RoomID, unread map[id.EventID]state.UnreadCounts) map[id.EventID]bool {
	if len(unread) == 0 {
		return nil
	}
	followed := make(map[id.EventID]bool)
	roots := make([]id.EventID, 0, len(unread))
	for root, c := range unread {
		if c.Highlights > 0 || c.Mentions > 0 {
			followed[root] = true
		} else {
			roots = append(roots, root)
		}
	}
	s.store.WithRLock(func(st *state.Store) {
		for _, root := range roots {
			if st.Threads[roomID][root].Participated {
				followed[root] = true
			}
		}
	})
	aggs, err := queryThreadAggregates(ctx, s.sqlDB, roomID, roots, s.selfUserID(), nil)
	if err != nil {
		s.log.Warn().Err(err).Stringer("room_id", roomID).Msg("Failed to check thread participation")
	}
	for root, agg := range aggs {
		if agg.participated {
			followed[root] = true
		}
	}
	return followed
}

// threadedReceipts reports whether the server takes receipts with a
// thread_id (Matrix v1.4).
func (s *Service) threadedReceipts() bool {
	return s.client != nil && s.client.Client != nil && s.client.Client.SpecVersions != nil &&
		s.client.Client.SpecVersions.ContainsGreaterOrEqual(mautrix.SpecV14)
}

type receiptKey struct {
	room   id.RoomID
	thread string
	typ    event.ReceiptType
}

// sendReceipt sends the user's read receipt for eventID in threadID ("" for
// an unthreaded receipt) in the background. Re-entering a read room would
// otherwise resend the same receipt every time, so a repeat is skipped.
func (s *Service) sendReceipt(ctx context.Context, roomID id.RoomID, eventID id.EventID, threadID string) {
	if s == nil || roomID == "" || eventID == "" || s.client == nil || !s.client.IsLoggedIn() {
		return
	}
	if s.store != nil && s.store.IsLeftRoom(roomID) {
		return
	}
	key := receiptKey{roomID, threadID, s.readReceiptType()}
	s.mu.Lock()
	if s.sentReceipts[key] == eventID {
		s.mu.Unlock()
		return
	}
	s.sentReceipts[key] = eventID
	s.mu.Unlock()
	go func() {
		if err := s.client.MarkRead(ctx, roomID, eventID, key.typ, threadID); err != nil {
			s.log.Warn().Err(err).Stringer("room_id", roomID).Msg("Failed to send read receipt")
			s.mu.Lock()
			if s.sentReceipts[key] == eventID {
				delete(s.sentReceipts, key)
			}
			s.mu.Unlock()
		}
	}()
}

// MarkThreadRead sends a read receipt for eventID in the thread at root.
// Servers without threaded receipts would take it as reading the whole room,
// so none is sent to them.
func (s *Service) MarkThreadRead(ctx context.Context, roomID id.RoomID, root, eventID id.EventID) {
	if root == "" || !s.threadedReceipts() {
		return
	}
	s.sendReceipt(ctx, roomID, eventID, string(root))
}

// MarkThreadsRead sends a thread receipt for the newest reply of each of
// roomID's unread threads, leaving its main timeline unread.
func (s *Service) MarkThreadsRead(ctx context.Context, roomID id.RoomID) {
	if s.sqlDB == nil || !s.threadedReceipts() {
		return
	}
	var roots []id.EventID
	s.store.WithRLock(func(st *state.Store) {
		for root := range st.ThreadUnread[roomID] {
			roots = append(roots, root)
		}
	})
	for _, root := range roots {
		s.MarkThreadFullyRead(ctx, roomID, root)
	}
}

// MarkThreadFullyRead sends a thread receipt for the newest reply of
// roomID's thread at root.
func (s *Service) MarkThreadFullyRead(ctx context.Context, roomID id.RoomID, root id.EventID) {
	if s.sqlDB == nil || !s.threadedReceipts() {
		return
	}
	var evtID string
	err := s.sqlDB.QueryRowContext(ctx, `SELECT e.event_id
		FROM timeline t JOIN event e ON e.rowid = t.event_rowid
		WHERE t.room_id = ? AND e.relation_type = 'm.thread' AND e.relates_to = ?
			AND e.event_id NOT LIKE '~%'
		ORDER BY t.rowid DESC LIMIT 1`, roomID, root).Scan(&evtID)
	if err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			s.log.Warn().Err(err).Stringer("room_id", roomID).Msg("Failed to find the newest thread reply")
		}
		return
	}
	s.sendReceipt(ctx, roomID, id.EventID(evtID), string(root))
}
