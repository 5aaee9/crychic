// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"crychic/internal/hicli/database"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

const unreadMentionMask = database.UnreadTypeHighlight | database.UnreadTypeMention

// An unthreaded receipt marks everything before it read, except that hicli
// also files the user's own messages as unthreaded receipts, overwriting the
// previous one; one on a thread event therefore only counts for that thread,
// and the user's own messages each read their own thread or main timeline.
// A thread the user never read or wrote in counts as read up to the main
// timeline's read position.
// Like hicli, a room without any receipt or message of the user has nothing
// unread.
const unreadOwnAndBaseCTE = `
	WITH own_raw AS (
		SELECT CASE
				WHEN rc.thread_id <> '' THEN rc.thread_id
				WHEN e.relation_type = 'm.thread' THEN e.relates_to
				ELSE ''
			END AS th,
			c.sort_rank AS r,
			ti.seq AS s
		FROM receipt rc
		JOIN event e ON e.room_id = rc.room_id AND e.event_id = rc.event_id
		JOIN timeline_item ti ON ti.room_id = rc.room_id AND ti.event_rowid = e.rowid
		JOIN timeline_chunk c ON c.id = ti.chunk_id
		WHERE rc.room_id = ?1 AND rc.user_id = ?2 AND rc.receipt_type IN ('m.read', 'm.read.private')
		UNION ALL
		SELECT CASE WHEN e.relation_type = 'm.thread' THEN e.relates_to ELSE 'main' END,
			c.sort_rank,
			ti.seq
		FROM timeline_chunk c
		CROSS JOIN timeline_item ti ON ti.chunk_id = c.id
		JOIN event e ON e.rowid = ti.event_rowid
		WHERE c.room_id = ?1 AND c.kind = 0 AND e.sender = ?2 AND e.state_key IS NULL
			AND COALESCE(e.relation_type, '') IN ('', 'm.thread')
	),
	own AS (
		SELECT th, r AS upto_rank, s AS upto_seq
		FROM (
			SELECT th, r, s,
				ROW_NUMBER() OVER (PARTITION BY th ORDER BY r DESC, s DESC) AS rn
			FROM own_raw
		)
		WHERE rn = 1
	),
	floor_row AS (
		SELECT upto_rank AS floor_rank, upto_seq AS floor_seq
		FROM own
		ORDER BY upto_rank ASC, upto_seq ASC
		LIMIT 1
	),
	base AS (
		SELECT
			(SELECT upto_rank FROM own WHERE th = '') AS all_rank,
			(SELECT upto_seq  FROM own WHERE th = '') AS all_seq,
			(SELECT upto_rank FROM own WHERE th = 'main') AS main_rank,
			(SELECT upto_seq  FROM own WHERE th = 'main') AS main_seq,
			-- No unread event precedes the lowest read position, unless a
			-- thread falls back to the start of the room.
			CASE WHEN EXISTS (SELECT 1 FROM own WHERE th IN ('', 'main'))
				THEN (SELECT floor_rank FROM floor_row) ELSE NULL END AS floor_rank,
			CASE WHEN EXISTS (SELECT 1 FROM own WHERE th IN ('', 'main'))
				THEN (SELECT floor_seq FROM floor_row) ELSE NULL END AS floor_seq
	)`

const unreadPendingWhere = `FROM pending p
	CROSS JOIN base b
	LEFT JOIN own o ON o.th = p.th
	WHERE EXISTS (SELECT 1 FROM own)
		AND (b.all_rank IS NULL OR (p.rank, p.seq) > (b.all_rank, b.all_seq))
		AND (COALESCE(o.upto_rank, b.main_rank) IS NULL
			OR (p.rank, p.seq) > (COALESCE(o.upto_rank, b.main_rank), COALESCE(o.upto_seq, b.main_seq)))`

const unreadGapTimelineFrom = `FROM timeline_chunk c
	CROSS JOIN timeline_item ti ON ti.chunk_id = c.id
	JOIN event e ON e.rowid = ti.event_rowid
	WHERE c.room_id = ?1 AND c.kind = 0 AND e.redacted_by IS NULL AND e.sender <> ?2`

// unreadByThreadQuery counts the unread events of a room per thread, "main"
// for the main timeline. hicli's own counts ignore thread_id, so one thread's
// receipt would clear every other thread.
var unreadByThreadQuery = fmt.Sprintf(`%s,
	pending AS (
		SELECT CASE WHEN e.relation_type = 'm.thread' THEN e.relates_to ELSE 'main' END AS th,
			c.sort_rank AS rank, ti.seq AS seq, e.unread_type AS ut
		FROM timeline_chunk c
		CROSS JOIN timeline_item ti ON ti.chunk_id = c.id
		JOIN event e ON e.rowid = ti.event_rowid
		CROSS JOIN base b
		WHERE c.room_id = ?1 AND c.kind = 0
			AND (b.floor_rank IS NULL OR (c.sort_rank, ti.seq) > (b.floor_rank, b.floor_seq))
			AND e.unread_type > 0 AND e.redacted_by IS NULL
	)
	SELECT p.th,
		SUM((p.ut & %d) <> 0), SUM((p.ut & %d) <> 0), SUM((p.ut & %d) <> 0), SUM((p.ut & %d) <> 0)
	%s
	GROUP BY p.th`,
	unreadOwnAndBaseCTE,
	database.UnreadTypeNormal, database.UnreadTypeNotify, database.UnreadTypeHighlight, database.UnreadTypeMention,
	unreadPendingWhere)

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
var unreadGapQuery = fmt.Sprintf(`
	WITH own_raw AS (
		SELECT CASE
				WHEN rc.thread_id <> '' THEN rc.thread_id
				WHEN e.relation_type = 'm.thread' THEN e.relates_to
				ELSE ''
			END AS th,
			c.sort_rank AS r
		FROM receipt rc
		JOIN event e ON e.room_id = rc.room_id AND e.event_id = rc.event_id
		JOIN timeline_item ti ON ti.room_id = rc.room_id AND ti.event_rowid = e.rowid
		JOIN timeline_chunk c ON c.id = ti.chunk_id
		WHERE rc.room_id = ?1 AND rc.user_id = ?2 AND rc.receipt_type IN ('m.read', 'm.read.private')
		UNION ALL
		SELECT CASE WHEN e.relation_type = 'm.thread' THEN e.relates_to ELSE 'main' END,
			c.sort_rank AS r
		FROM timeline_chunk c
		CROSS JOIN timeline_item ti ON ti.chunk_id = c.id
		JOIN event e ON e.rowid = ti.event_rowid
		WHERE c.room_id = ?1 AND c.kind = 0 AND e.sender = ?2 AND e.state_key IS NULL
			AND COALESCE(e.relation_type, '') IN ('', 'm.thread')
	),
	own_max AS (
		SELECT th, MAX(r) AS max_r FROM own_raw GROUP BY th
	),
	own_floor AS (
		SELECT CASE
			WHEN NOT EXISTS (SELECT 1 FROM own_max WHERE th IN ('', 'main')) THEN NULL
			ELSE (
				SELECT MIN(
					CASE
						WHEN all_r IS NOT NULL AND all_r > om.max_r THEN all_r
						ELSE om.max_r
					END
				)
				FROM own_max om
				LEFT JOIN (SELECT max_r AS all_r FROM own_max WHERE th = '') a ON 1 = 1
			)
		END AS floor_r
	)
	SELECT
		EXISTS (SELECT 1 FROM own_max),
		EXISTS (SELECT 1 FROM receipt WHERE room_id = ?1 AND user_id = ?2 AND receipt_type IN ('m.read', 'm.read.private')),
		EXISTS (SELECT 1 FROM timeline_chunk WHERE room_id = ?1 AND kind = 1),
		EXISTS (
			SELECT 1 FROM timeline_chunk g
			CROSS JOIN own_floor f
			WHERE g.room_id = ?1 AND g.kind = 1
				AND EXISTS (SELECT 1 FROM own_max)
				AND (f.floor_r IS NULL OR g.sort_rank > f.floor_r)
		),
		(SELECT COUNT(*) %[1]s AND e.unread_type > 0),
		(SELECT COUNT(*) %[1]s AND (e.unread_type & %[2]d) <> 0),
		(SELECT COUNT(*) %[1]s AND (e.unread_type & %[3]d) <> 0),
		(SELECT COUNT(*) %[1]s AND (e.unread_type & %[4]d) <> 0)`,
	unreadGapTimelineFrom, database.UnreadTypeNotify, database.UnreadTypeHighlight, database.UnreadTypeMention)

type unreadGap struct {
	ownLocal    bool
	hasReceipt  bool
	moreBefore  bool
	gapAfterOwn bool
	stored      state.UnreadCounts
}

// unknownUnread reports unread events whose count needs the read position,
// which is older than the stored timeline.
func (g unreadGap) unknownUnread() bool {
	return !g.ownLocal && g.hasReceipt && g.stored.Messages > 0
}

// needsUnreadSearch reports whether missing history may still hide unread
// events (either before the stored timeline or in a gap after the read marker).
func (g unreadGap) needsUnreadSearch() bool {
	return g.unknownUnread() || g.gapAfterOwn
}

func queryUnreadGap(ctx context.Context, db *sql.DB, roomID id.RoomID, self id.UserID) (unreadGap, error) {
	var g unreadGap
	err := db.QueryRowContext(ctx, unreadGapQuery, roomID, self).
		Scan(&g.ownLocal, &g.hasReceipt, &g.moreBefore, &g.gapAfterOwn, &g.stored.Messages, &g.stored.Notifications, &g.stored.Highlights, &g.stored.Mentions)
	return g, err
}

// unreadMentionsQuery lists unread highlights and mentions in timeline order.
var unreadMentionsQuery = fmt.Sprintf(`%s,
	pending AS (
		SELECT CASE WHEN e.relation_type = 'm.thread' THEN e.relates_to ELSE 'main' END AS th,
			c.sort_rank AS rank, ti.seq AS seq, e.event_id, e.sender, e.timestamp
		FROM timeline_chunk c
		CROSS JOIN timeline_item ti ON ti.chunk_id = c.id
		JOIN event e ON e.rowid = ti.event_rowid
		CROSS JOIN base b
		WHERE c.room_id = ?1 AND c.kind = 0
			AND (b.floor_rank IS NULL OR (c.sort_rank, ti.seq) > (b.floor_rank, b.floor_seq))
			AND (e.unread_type & %d) <> 0 AND e.redacted_by IS NULL
	)
	SELECT p.event_id, CASE WHEN p.th = 'main' THEN '' ELSE p.th END, p.sender, p.timestamp
	%s
	ORDER BY p.rank ASC, p.seq ASC`, unreadOwnAndBaseCTE, unreadMentionMask, unreadPendingWhere)

var unreadGapMentionsQuery = fmt.Sprintf(`
	SELECT e.event_id,
		CASE WHEN e.relation_type = 'm.thread' THEN COALESCE(e.relates_to, '') ELSE '' END,
		e.sender, e.timestamp
	%s AND (e.unread_type & %d) <> 0
	ORDER BY c.sort_rank ASC, ti.seq ASC`, unreadGapTimelineFrom, unreadMentionMask)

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
		gap, gapErr := queryUnreadGap(ctx, s.sqlDB, roomID, self)
		searched := s.timeline.search.searched(roomID)
		if gapErr != nil {
			s.log.Warn().Err(gapErr).Stringer("room_id", roomID).Msg("Failed to check unread read position")
		} else {
			if previewMissing[roomID] {
				if rowID, err := latestMainMessageRowID(ctx, s.sqlDB, roomID, s.hideDeletedMessages()); err == nil && rowID != 0 {
					previewRows[rowID] = roomID
				} else if err == nil && gap.moreBefore && !searched {
					s.queueHistorySearch(roomID)
				}
			}
			if len(byThread) == 0 && gap.unknownUnread() {
				// Every stored unread event follows the read position, so they
				// count as a lower bound while older history is missing.
				res.total, res.main = gap.stored, gap.stored.Messages
				res.lowerBound = gap.moreBefore
				gapFallback = true
				if gap.moreBefore && !searched && gap.stored.Messages < historySearchLimit {
					s.queueHistorySearch(roomID)
				}
			} else if gap.gapAfterOwn {
				res.lowerBound = true
				if !searched {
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
					name := s.roomState.MemberName(roomID, mentions[i].Sender)
					mentions[i].SenderName = name
					mentions[i].SenderAbbr = state.AbbrFor(name)
					mentions[i].SenderAvatarMXC = s.roomState.MemberAvatar(roomID, mentions[i].Sender)
					mentions[i].SenderColorIdx = state.ColorIndexFor(string(mentions[i].Sender))
				}
				res.mentions = mentions
			}
		}
		results = append(results, res)
	}
	s.store.WithTrackedLock(func(st *state.Store) {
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
	if !s.timeline.claimReceipt(key, eventID) {
		return
	}
	go func() {
		if err := s.client.MarkRead(ctx, roomID, eventID, key.typ, threadID); err != nil {
			s.log.Warn().Err(err).Stringer("room_id", roomID).Msg("Failed to send read receipt")
			s.timeline.dropReceipt(key, eventID)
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
		FROM timeline_chunk c
		CROSS JOIN timeline_item ti ON ti.chunk_id = c.id
		JOIN event e ON e.rowid = ti.event_rowid
		WHERE c.room_id = ? AND c.kind = 0 AND e.relation_type = 'm.thread' AND e.relates_to = ?
			AND e.event_id NOT LIKE '~%'
		ORDER BY c.sort_rank DESC, ti.seq DESC LIMIT 1`, roomID, root).Scan(&evtID)
	if err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			s.log.Warn().Err(err).Stringer("room_id", roomID).Msg("Failed to find the newest thread reply")
		}
		return
	}
	s.sendReceipt(ctx, roomID, id.EventID(evtID), string(root))
}
