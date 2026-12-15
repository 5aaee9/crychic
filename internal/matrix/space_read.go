// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"time"

	"go.mau.fi/util/jsontime"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli/database"
	"crychic/internal/state"
)

// roomReadWorkers bounds the read marker requests one action sends at once,
// so many rooms do not burst past the homeserver's rate limits.
const roomReadWorkers = 4

var errRoomReadFailed = errors.New("could not mark the room as read")

// SpaceReadResult counts the rooms a Space read action finished. Failed rooms
// keep their unread state and can be retried by running the action again.
type SpaceReadResult struct {
	MarkedRooms int
	FailedRooms int
}

type roomsReadResult struct {
	SpaceReadResult
	firstErr error
}

// roomReadEvent is the newest event of a room when the action started.
type roomReadEvent struct {
	id        id.EventID
	timestamp time.Time
	row       database.TimelineRowID
}

// roomReadTarget is one unread room and the state needed to mark it read.
type roomReadTarget struct {
	roomID       id.RoomID
	event        roomReadEvent
	markedUnread bool
}

// roomReadOutcome records the server writes made for one room before the
// local unread state is updated.
type roomReadOutcome struct {
	receiptType    event.ReceiptType
	receiptOK      bool
	markedUnreadOK bool
	err            error
}

// MarkSpaceRead marks every unread room listed under spaceID read. spaceID
// may be a Matrix space and its joined sub-spaces, or the Home and DMs rail
// entries. Read markers are fixed before any request is sent, so messages
// arriving while the action runs stay unread. Each room succeeds when its
// read markers are stored and, if it was marked unread, that flag is cleared.
// Per-room failures are counted in the result; error is returned only when no
// action can be attempted.
func (s *Service) MarkSpaceRead(ctx context.Context, spaceID id.RoomID) (SpaceReadResult, error) {
	if err := s.checkReadAction(); err != nil {
		return SpaceReadResult{}, err
	}
	if spaceID == "" {
		return SpaceReadResult{}, nil
	}
	if spaceID != state.SpaceIDHome && spaceID != state.SpaceIDDMs &&
		len(s.store.SpaceRoomIDs(spaceID)) == 0 {
		return SpaceReadResult{}, nil
	}
	res, err := s.markRoomsRead(ctx, s.roomIDsForSpace(spaceID))
	return res.SpaceReadResult, err
}

// markRoomRead marks roomID read up to the newest event at the click.
func (s *Service) markRoomRead(ctx context.Context, roomID id.RoomID) error {
	res, err := s.markRoomsRead(ctx, []id.RoomID{roomID})
	if err != nil {
		return err
	}
	if res.FailedRooms > 0 {
		if res.firstErr != nil {
			return res.firstErr
		}
		return errRoomReadFailed
	}
	return nil
}

func (s *Service) checkReadAction() error {
	if s == nil || s.store == nil || s.sqlDB == nil || s.client == nil ||
		s.client.Client == nil || s.client.DB == nil || !s.client.IsLoggedIn() {
		return ErrClientUnavailable
	}
	return nil
}

// roomIDsForSpace returns every joined room listed under a rail entry.
func (s *Service) roomIDsForSpace(spaceID id.RoomID) []id.RoomID {
	favourites, rooms := s.store.RoomsForSpace(spaceID)
	ids := make([]id.RoomID, 0, len(favourites)+len(rooms))
	for _, group := range [][]*state.Room{favourites, rooms} {
		for _, r := range group {
			ids = append(ids, r.ID)
		}
	}
	return ids
}

// markRoomsRead marks unread roomIDs read at one shared snapshot. Only rooms
// already unread when it starts take part. Their newest events are fixed
// before any request is sent, so later messages stay unread. The local
// receipt and unread counts are updated before it returns.
func (s *Service) markRoomsRead(ctx context.Context, roomIDs []id.RoomID) (roomsReadResult, error) {
	var result roomsReadResult
	if err := s.checkReadAction(); err != nil {
		return result, err
	}
	if len(roomIDs) == 0 {
		return result, nil
	}

	var initial []*state.Room
	seen := make(map[id.RoomID]struct{}, len(roomIDs))
	s.store.WithRLock(func(st *state.Store) {
		for _, roomID := range roomIDs {
			if _, dup := seen[roomID]; dup {
				continue
			}
			seen[roomID] = struct{}{}
			if r := st.Rooms[roomID]; r != nil && !r.IsSpace && r.IsUnread() {
				cp := *r
				initial = append(initial, &cp)
			}
		}
	})
	if len(initial) == 0 {
		return result, nil
	}

	events := make(map[id.RoomID]roomReadEvent, len(initial))
	for _, r := range initial {
		ev, ok, err := s.latestRoomEvent(ctx, r.ID)
		if err != nil {
			s.log.Warn().Err(err).Stringer("room_id", r.ID).Msg("Failed to find the newest event while marking rooms as read")
			continue
		}
		if ok {
			events[r.ID] = ev
		}
	}

	current := make(map[id.RoomID]state.Room, len(initial))
	s.store.WithRLock(func(st *state.Store) {
		for _, r := range initial {
			if cur := st.Rooms[r.ID]; cur != nil && cur.IsUnread() {
				current[r.ID] = *cur
			}
		}
	})
	var targets []roomReadTarget
	for _, r := range initial {
		cur, ok := current[r.ID]
		if !ok {
			continue
		}
		ev, hasEvent := events[r.ID]
		if !hasEvent && !cur.MarkedUnread {
			// There is no event to attach a receipt to, so the unread
			// counts cannot be cleared reliably.
			result.FailedRooms++
			continue
		}
		targets = append(targets, roomReadTarget{
			roomID:       r.ID,
			event:        ev,
			markedUnread: cur.MarkedUnread,
		})
	}
	if len(targets) == 0 {
		return result, nil
	}

	outcomes := make([]roomReadOutcome, len(targets))
	sem := make(chan struct{}, roomReadWorkers)
	var wg sync.WaitGroup
	for i, target := range targets {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			outcomes[i] = s.sendRoomRead(ctx, target)
		}()
	}
	wg.Wait()

	var (
		refreshRooms []id.RoomID
		clearFlags   []id.RoomID
		flagsChanged bool
	)
	for i, target := range targets {
		out := outcomes[i]
		ok := out.receiptOK && out.markedUnreadOK
		if target.event.id != "" && out.receiptOK {
			if err := s.recordLocalRoomReceipt(ctx, target, out.receiptType); err != nil {
				s.log.Warn().Err(err).Stringer("room_id", target.roomID).Msg("Failed to store the local read receipt")
				ok = false
				if result.firstErr == nil {
					result.firstErr = err
				}
			} else {
				refreshRooms = append(refreshRooms, target.roomID)
			}
		}
		if target.markedUnread && out.markedUnreadOK {
			clearFlags = append(clearFlags, target.roomID)
		}
		if ok {
			result.MarkedRooms++
		} else {
			result.FailedRooms++
			if result.firstErr == nil && out.err != nil {
				result.firstErr = out.err
			}
		}
	}
	if len(clearFlags) > 0 {
		s.store.WithLock(func(st *state.Store) {
			for _, roomID := range clearFlags {
				if st.ClearMarkedUnreadLocked(roomID) {
					flagsChanged = true
				}
			}
			if flagsChanged {
				st.RebuildSpacesLocked()
			}
		})
	}
	if len(refreshRooms) > 0 {
		s.refreshUnreadCounts(ctx, refreshRooms)
	}
	if flagsChanged || len(refreshRooms) > 0 {
		s.notify()
	}
	return result, nil
}

// latestRoomEvent returns the newest stored event of roomID. Local echoes are
// ignored, matching the read markers sent for ordinary room reads.
func (s *Service) latestRoomEvent(ctx context.Context, roomID id.RoomID) (roomReadEvent, bool, error) {
	var (
		ev      roomReadEvent
		evtID   string
		tsMilli int64
		rowID   int64
	)
	err := s.sqlDB.QueryRowContext(ctx, `SELECT e.event_id, e.timestamp, t.rowid
		FROM timeline t JOIN event e ON e.rowid = t.event_rowid
		WHERE t.room_id = ? AND e.event_id NOT LIKE '~%'
		ORDER BY t.rowid DESC LIMIT 1`, roomID).Scan(&evtID, &tsMilli, &rowID)
	if errors.Is(err, sql.ErrNoRows) {
		return ev, false, nil
	}
	if err != nil {
		return ev, false, err
	}
	ev.id = id.EventID(evtID)
	ev.row = database.TimelineRowID(rowID)
	if tsMilli > 0 {
		ev.timestamp = time.UnixMilli(tsMilli)
	}
	return ev, true, nil
}

// sendRoomRead stores the read markers for one room, then clears its
// marked-unread flag if needed. A failed receipt skips the flag so the room
// remains unread.
func (s *Service) sendRoomRead(ctx context.Context, target roomReadTarget) roomReadOutcome {
	typ := s.readReceiptType()
	out := roomReadOutcome{receiptType: typ, receiptOK: true, markedUnreadOK: true}
	if target.event.id != "" {
		content := &mautrix.ReqSetReadMarkers{FullyRead: target.event.id}
		switch typ {
		case event.ReceiptTypeReadPrivate:
			content.ReadPrivate = target.event.id
		default:
			content.Read = target.event.id
		}
		if err := s.client.Client.SetReadMarkers(ctx, target.roomID, content); err != nil {
			s.log.Warn().Err(err).Stringer("room_id", target.roomID).Msg("Failed to mark a room read")
			out.receiptOK = false
			out.markedUnreadOK = false
			out.err = err
			return out
		}
	}
	if target.markedUnread {
		if err := s.client.Client.SetRoomAccountData(ctx, target.roomID,
			event.AccountDataMarkedUnread.Type, &event.MarkedUnreadEventContent{Unread: false}); err != nil {
			s.log.Warn().Err(err).Stringer("room_id", target.roomID).Msg("Failed to clear the marked-unread flag")
			out.markedUnreadOK = false
			out.err = err
		}
	}
	return out
}

// recordLocalRoomReceipt records our outgoing read receipt in the local
// database so unread counts can be recomputed against the same boundary the
// server just accepted. A receipt that would move an existing local read
// position backward is not written.
func (s *Service) recordLocalRoomReceipt(ctx context.Context, target roomReadTarget, typ event.ReceiptType) error {
	self := s.selfUserID()
	if self == "" {
		return errors.New("no signed-in user")
	}
	var existingRow int64
	err := s.sqlDB.QueryRowContext(ctx, `SELECT COALESCE(MAX(t.rowid), 0)
		FROM receipt rc
		LEFT JOIN event e ON e.room_id = rc.room_id AND e.event_id = rc.event_id
		LEFT JOIN timeline t ON t.room_id = rc.room_id AND t.event_rowid = e.rowid
		WHERE rc.room_id = ? AND rc.user_id = ? AND rc.thread_id = ''
			AND rc.receipt_type IN (?, ?)`,
		target.roomID, self, event.ReceiptTypeRead, event.ReceiptTypeReadPrivate).Scan(&existingRow)
	if err != nil {
		return err
	}
	if existingRow <= int64(target.event.row) {
		rec := &database.Receipt{
			RoomID:      target.roomID,
			UserID:      self,
			ReceiptType: typ,
			EventID:     target.event.id,
			Timestamp:   jsontime.UnixMilliNow(),
		}
		if err := s.client.DB.Receipt.Put(ctx, rec); err != nil {
			return err
		}
	}

	var (
		advanced bool
		pos      state.ReadPosition
	)
	s.store.WithLock(func(st *state.Store) {
		advanced = st.AdvanceReadPositionLocked(target.roomID, &state.Message{
			EventID:   target.event.id,
			RoomID:    target.roomID,
			Timestamp: target.event.timestamp,
		})
		if advanced {
			pos = st.ReadPositions[target.roomID]
		}
	})
	if advanced {
		s.QueueReadPosition(target.roomID, pos, false)
	}
	return nil
}
