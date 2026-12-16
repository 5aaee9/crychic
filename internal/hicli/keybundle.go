// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package hicli

import (
	"crychic/internal/hicli/jsoncmd"

	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"net/http"
	"time"

	"github.com/rs/zerolog"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/crypto"
	"maunium.net/go/mautrix/crypto/attachment"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

const roomKeyBundleLifetime = 24 * time.Hour

func (h *HiClient) inviteUser(ctx context.Context, room id.RoomID, req *mautrix.ReqInviteUser) (jsoncmd.InviteHistoryNotice, error) {
	var notice jsoncmd.InviteHistoryNotice
	if h.Crypto != nil && h.ClientStore != nil {
		shareCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		err := h.shareInviteHistory(shareCtx, room, req.UserID)
		cancel()
		if errors.Is(err, crypto.ErrNoEligibleBundleDevices) {
			notice = jsoncmd.HistoryNoEligibleDevices
		} else if err != nil {
			notice = jsoncmd.HistoryShareFailed
			zerolog.Ctx(ctx).Warn().Err(err).Stringer("room_id", room).Msg("Failed to share room history before invite")
		}
	}
	_, err := h.Client.InviteUser(ctx, room, req)
	if err != nil {
		return "", err
	}
	return notice, nil
}

func (h *HiClient) shareInviteHistory(ctx context.Context, room id.RoomID, user id.UserID) error {
	encrypted, err := h.ClientStore.IsEncrypted(ctx, room)
	if err != nil || !encrypted {
		return err
	}
	vis, err := h.ClientStore.GetHistoryVisibility(ctx, room)
	if err != nil {
		return err
	}
	if vis != nil && vis.HistoryVisibility != event.HistoryVisibilityShared && vis.HistoryVisibility != event.HistoryVisibilityWorldReadable {
		return nil
	}
	if h.KeyBackupKey != nil && h.KeyBackupVersion != "" {
		restoreCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		err = h.RestoreKeyBackup(restoreCtx, room, func(KeyBackupRestoreProgress) {})
		cancel()
		if err != nil {
			zerolog.Ctx(ctx).Warn().Err(err).Stringer("room_id", room).Msg("Failed to restore history before sharing local keys")
		}
	}
	return h.Crypto.SendRoomKeyBundle(ctx, room, user)
}

func (h *HiClient) bundleSenderSigned(ctx context.Context, evt *crypto.DecryptedOlmEvent) (bool, error) {
	// Olm has already validated the embedded keys against the envelope. Bypass
	// ResolveTrust's local verification shortcut, not the signature checks.
	d := evt.SenderDevice
	if d == nil || evt.SenderDeviceKeys == nil || d.Deleted || d.Trust < id.TrustStateUnset || d.UserID != evt.Sender || d.IdentityKey != evt.SenderKey {
		return false, nil
	}
	keys, err := h.Crypto.CryptoStore.GetCrossSigningKeys(ctx, evt.Sender)
	if err != nil {
		return false, err
	}
	if keys[id.XSUsageSelfSigning].Key == "" || keys[id.XSUsageMaster].Key == "" {
		if _, err = h.Crypto.FetchKeys(ctx, []id.UserID{evt.Sender}, true); err != nil {
			return false, err
		}
	}
	peer := *d
	peer.Trust = id.TrustStateUnset
	trust, err := h.Crypto.ResolveTrustContextWithKeys(ctx, &peer, evt.SenderDeviceKeys)
	return trust >= id.TrustStateCrossSignedUntrusted, err
}

func (h *HiClient) receiveRoomKeyBundle(ctx context.Context, evt *crypto.DecryptedOlmEvent, c *event.RoomKeyBundleEventContent) {
	log := zerolog.Ctx(ctx)
	if ok, err := h.bundleSenderSigned(ctx, evt); err != nil || !ok {
		log.Warn().Err(err).Stringer("sender", evt.Sender).Msg("Ignoring room key bundle without verified owner signatures")
		return
	}
	file, err := json.Marshal(c.File)
	if err == nil {
		_, err = h.DB.Exec(ctx, `INSERT OR REPLACE INTO pending_room_key_bundle (room_id,sender,sender_key,file,received_at) VALUES ($1,$2,$3,$4,$5)`, c.RoomID, evt.Sender, evt.SenderKey, file, time.Now().UnixMilli())
	}
	if err != nil {
		log.Err(err).Msg("Failed to persist room key bundle")
		return
	}
	h.wakeBundleQueue(ctx)
}

func (h *HiClient) wakeBundleQueue(ctx context.Context) {
	if sc, _ := ctx.Value(syncContextKey).(*syncContext); sc != nil {
		sc.shouldWakeupRequestQueue = true
	} else {
		h.WakeupRequestQueue()
	}
}

func (h *HiClient) recordAcceptedInvite(ctx context.Context, room id.RoomID) error {
	invite, err := h.DB.InvitedRoom.Get(ctx, room)
	if err != nil || invite == nil {
		return err
	}
	for _, e := range invite.InviteState {
		if e.Type != event.StateMember || e.GetStateKey() != h.Account.UserID.String() || e.Sender == "" {
			continue
		}
		if e.Content.Raw["membership"] != "invite" && e.Content.AsMember().Membership != event.MembershipInvite {
			continue
		}
		_, err = h.DB.Exec(ctx, "INSERT OR REPLACE INTO accepted_room_invite (room_id,sender,joined_at) VALUES ($1,$2,$3)", room, e.Sender, time.Now().UnixMilli())
		if err == nil {
			h.wakeBundleQueue(ctx)
		}
		return err
	}
	return nil
}

func (h *HiClient) processRoomKeyBundles(ctx context.Context) error {
	cutoff := time.Now().Add(-roomKeyBundleLifetime).UnixMilli()
	if _, err := h.DB.Exec(ctx, "DELETE FROM pending_room_key_bundle WHERE room_id IN (SELECT room_id FROM accepted_room_invite WHERE joined_at <= $1)", cutoff); err != nil {
		return err
	}
	if _, err := h.DB.Exec(ctx, "DELETE FROM accepted_room_invite WHERE joined_at <= $1", cutoff); err != nil {
		return err
	}
	// Never hold a cursor over a download. A replacement gets a fresh id, so
	// finishing an in-flight download cannot delete a newer bundle.
	var after int64
	for {
		var c event.RoomKeyBundleEventContent
		var sender id.UserID
		var key id.SenderKey
		var file []byte
		err := h.DB.QueryRow(ctx, `SELECT b.id,b.room_id,b.sender,b.sender_key,b.file
FROM pending_room_key_bundle b JOIN accepted_room_invite USING(room_id,sender)
JOIN room USING(room_id) LEFT JOIN left_room l USING(room_id)
WHERE l.room_id IS NULL AND b.id > $1 AND joined_at > $2
ORDER BY b.id LIMIT 1`, after, time.Now().Add(-roomKeyBundleLifetime).UnixMilli()).Scan(&after, &c.RoomID, &sender, &key, &file)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		err = json.Unmarshal(file, &c.File)
		permanent := err != nil
		if err == nil {
			var bundle *crypto.RoomKeyBundle
			bundle, err = h.Crypto.DownloadRoomKeyBundle(ctx, &c)
			if err == nil {
				err = h.Crypto.ImportRoomKeyBundleFrom(ctx, sender, key, c.RoomID, bundle)
			} else {
				permanent = permanentBundleError(err)
			}
		}
		if err != nil {
			zerolog.Ctx(ctx).Warn().Err(err).Bool("permanent", permanent).Stringer("room_id", c.RoomID).Msg("Failed to import room key bundle")
			if !permanent {
				continue
			}
		}
		if _, err = h.DB.Exec(ctx, "DELETE FROM pending_room_key_bundle WHERE id = $1", after); err != nil {
			return err
		}
	}
}

func permanentBundleError(err error) bool {
	var he mautrix.HTTPError
	if errors.As(err, &he) && (he.IsStatus(http.StatusNotFound) || he.IsStatus(http.StatusGone)) {
		return true
	}
	for _, cause := range []error{mautrix.MNotFound, id.ErrInvalidContentURI, attachment.ErrHashMismatch, attachment.ErrInvalidKey, attachment.ErrInvalidHash, attachment.ErrInvalidInitVector, attachment.ErrUnsupportedAlgorithm, attachment.ErrUnsupportedVersion} {
		if errors.Is(err, cause) {
			return true
		}
	}
	return false
}
