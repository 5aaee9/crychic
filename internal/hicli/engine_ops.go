// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package hicli

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"go.mau.fi/util/jsontime"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/crypto/sql_store_upgrade"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/dbguard"
	"crychic/internal/hicli/database"
	"crychic/internal/hicli/database/upgrades"
)

// ErrCryptoStoreUnavailable means the crypto store is not initialized.
var ErrCryptoStoreUnavailable = errors.New("encryption store unavailable")

// DatabaseVersionChecks returns the schema version checks for matrix.db.
func DatabaseVersionChecks() []dbguard.TableCheck {
	return []dbguard.TableCheck{
		{Table: "version", MaxSupported: len(upgrades.Table)},
		{Table: sql_store_upgrade.VersionTableName, MaxSupported: len(sql_store_upgrade.Table)},
		{Table: database.AccountTokenVersionTable, MaxSupported: len(database.AccountTokenUpgrades)},
	}
}

// CheckDatabaseFile verifies that matrix.db at path is not newer than this build supports.
func CheckDatabaseFile(ctx context.Context, path string) error {
	return dbguard.CheckFile(ctx, path, DatabaseVersionChecks()...)
}

// UpgradeDatabases upgrades both the client event database and crypto database.
func (h *HiClient) UpgradeDatabases(ctx context.Context) error {
	if h.DB != nil && h.DB.RawDB != nil {
		if err := dbguard.CheckDB(ctx, h.DB.RawDB, "matrix.db", DatabaseVersionChecks()...); err != nil {
			return err
		}
	}
	if h.DB != nil {
		if err := h.DB.Upgrade(ctx); err != nil {
			return fmt.Errorf("upgrade client db: %w", err)
		}
	}
	if h.CryptoStore != nil && h.CryptoStore.DB != nil {
		if err := h.CryptoStore.DB.Upgrade(ctx); err != nil {
			return fmt.Errorf("upgrade crypto db: %w", err)
		}
	}
	return nil
}

// WaitToDeviceReplies waits until other devices' key and secret requests of
// the syncs so far are answered, which stopping the client would cut off.
func (h *HiClient) WaitToDeviceReplies(ctx context.Context) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		h.toDeviceReplies.Wait()
	}()
	select {
	case <-done:
	case <-ctx.Done():
	}
}

// EncryptAccountTokens encrypts stored account access and refresh tokens with key.
func (h *HiClient) EncryptAccountTokens(ctx context.Context, key []byte) error {
	if h.DB == nil {
		return errors.New("client database unavailable")
	}
	return h.DB.Account.EncryptTokens(ctx, key)
}

// RestoreSlidingCursors persists migrated sliding sync cursors when the stored
// account does not have any yet, keeping h.Account in sync with the database.
func (h *HiClient) RestoreSlidingCursors(ctx context.Context, pos, toDeviceSince string) error {
	a := h.Account
	if a == nil || a.SlidingPos != "" || a.SlidingToDeviceSince != "" {
		return nil
	}
	if err := h.DB.Account.PutSlidingCursors(ctx, a.UserID, pos, toDeviceSince); err != nil {
		return err
	}
	a.SlidingPos, a.SlidingToDeviceSince = pos, toDeviceSince
	return nil
}

// ClearUnverifiedNextBatch discards a stored v3 sync token saved while the
// device is still unverified and not actively syncing.
func (h *HiClient) ClearUnverifiedNextBatch(ctx context.Context) (bool, error) {
	acc := h.Account
	if acc == nil || acc.NextBatch == "" || h.VerificationState.IsVerified || h.IsSyncing() {
		return false, nil
	}
	if err := h.DB.Account.PutNextBatch(ctx, acc.UserID, ""); err != nil {
		return false, err
	}
	acc.NextBatch = ""
	return true, nil
}

// DiscardOutboundGroupSession drops roomID's outbound Megolm session under
// encryptLock so the next send creates a fresh session.
func (h *HiClient) DiscardOutboundGroupSession(ctx context.Context, roomID id.RoomID) error {
	if h.CryptoStore == nil {
		return ErrCryptoStoreUnavailable
	}
	h.encryptLock.Lock()
	defer h.encryptLock.Unlock()
	return h.CryptoStore.RemoveOutboundGroupSession(ctx, roomID)
}

// RotateSharedOutboundGroupSessions drops every shared, unexpired outbound
// Megolm session across encrypted rooms so future sends share keys under new
// trust thresholds.
func (h *HiClient) RotateSharedOutboundGroupSessions(ctx context.Context) (int, error) {
	if h.CryptoStore == nil || h.DB == nil {
		return 0, nil
	}
	rooms, err := h.DB.Room.GetAllChangedSince(ctx, 0)
	if err != nil {
		return 0, err
	}
	var rotated int
	for _, room := range rooms {
		if room == nil || room.EncryptionEvent == nil || room.ID == "" {
			continue
		}
		func() {
			h.encryptLock.Lock()
			defer h.encryptLock.Unlock()
			session, err := h.CryptoStore.GetOutboundGroupSession(ctx, room.ID)
			if err != nil {
				h.Log.Warn().Err(err).Stringer("room_id", room.ID).Msg("Failed to load outbound session for rotation")
				return
			}
			if session == nil || !session.Shared || session.Expired() {
				return
			}
			if err := h.CryptoStore.RemoveOutboundGroupSession(ctx, room.ID); err != nil {
				h.Log.Warn().Err(err).Stringer("room_id", room.ID).Msg("Failed to rotate outbound session")
				return
			}
			rotated++
		}()
	}
	return rotated, nil
}

// MarkRoomReadState sends read markers for eventID (when non-empty) and clears
// m.marked_unread (when clearMarkedUnread is true), reporting each step's
// outcome separately so callers can keep partial-failure state accurate.
func (h *HiClient) MarkRoomReadState(
	ctx context.Context,
	roomID id.RoomID,
	eventID id.EventID,
	receiptType event.ReceiptType,
	clearMarkedUnread bool,
) (receiptOK, markedUnreadOK bool, err error) {
	receiptOK, markedUnreadOK = true, true
	if eventID != "" {
		content := &mautrix.ReqSetReadMarkers{FullyRead: eventID}
		switch receiptType {
		case event.ReceiptTypeReadPrivate:
			content.ReadPrivate = eventID
		default:
			content.Read = eventID
		}
		if err = h.Client.SetReadMarkers(ctx, roomID, content); err != nil {
			return false, false, err
		}
	}
	if clearMarkedUnread {
		if err = h.Client.SetRoomAccountData(ctx, roomID,
			event.AccountDataMarkedUnread.Type, &event.MarkedUnreadEventContent{Unread: false}); err != nil {
			return receiptOK, false, err
		}
	}
	return receiptOK, markedUnreadOK, nil
}

// RecordLocalReceipt stores userID's outgoing read receipt in hicli's local
// receipt table unless a newer timeline row already has a recorded receipt.
func (h *HiClient) RecordLocalReceipt(
	ctx context.Context,
	roomID id.RoomID,
	userID id.UserID,
	eventID id.EventID,
	timelinePos database.TimelinePos,
	receiptType event.ReceiptType,
) error {
	if userID == "" && h.Account != nil {
		userID = h.Account.UserID
	}
	if userID == "" {
		return errors.New("no signed-in user")
	}
	var existingPos database.TimelinePos
	err := h.DB.QueryRow(ctx, `SELECT c.sort_rank, ti.seq
		FROM receipt rc
		JOIN event e ON e.room_id = rc.room_id AND e.event_id = rc.event_id
		JOIN timeline_item ti ON ti.room_id = rc.room_id AND ti.event_rowid = e.rowid
		JOIN timeline_chunk c ON c.id = ti.chunk_id
		WHERE rc.room_id = ? AND rc.user_id = ? AND rc.thread_id = ''
			AND rc.receipt_type IN (?, ?)
		ORDER BY c.sort_rank DESC, ti.seq DESC
		LIMIT 1`,
		roomID, userID, event.ReceiptTypeRead, event.ReceiptTypeReadPrivate).Scan(&existingPos.Rank, &existingPos.Seq)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err == nil && !existingPos.IsZero() && (timelinePos.IsZero() || existingPos.After(timelinePos)) {
		return nil
	}
	return h.DB.Receipt.Put(ctx, &database.Receipt{
		RoomID:      roomID,
		UserID:      userID,
		ReceiptType: receiptType,
		EventID:     eventID,
		Timestamp:   jsontime.UnixMilliNow(),
	})
}

// EncryptForRoom returns the event type and content to send content of
// evtType into roomID with: encrypted when the room is.
func (h *HiClient) EncryptForRoom(ctx context.Context, roomID id.RoomID, evtType event.Type, content any) (event.Type, any, error) {
	room, err := h.DB.Room.GetJoined(ctx, roomID)
	if err != nil {
		return evtType, nil, fmt.Errorf("failed to get room metadata: %w", err)
	} else if room == nil {
		return evtType, nil, errors.New("unknown room")
	}
	if room.EncryptionEvent == nil {
		return evtType, content, nil
	}
	encrypted, err := h.Encrypt(ctx, room, evtType, content)
	if err != nil {
		return evtType, nil, fmt.Errorf("failed to encrypt event: %w", err)
	}
	return event.EventEncrypted, encrypted, nil
}
