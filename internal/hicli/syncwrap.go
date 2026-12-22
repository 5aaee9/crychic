// Copyright (c) 2024 Tulir Asokan
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this
// file, You can obtain one at http://mozilla.org/MPL/2.0/.

package hicli

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/rs/zerolog"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/backoff"
	"crychic/internal/connstate"
	"crychic/internal/hicli/database"
	"crychic/internal/hicli/jsoncmd"
)

// SyncHooks run on the sync goroutine. Configure them before starting sync.
type SyncHooks struct {
	DesiredPresence   func() event.Presence
	BeginBatch        func(rooms int, initial bool)
	EndBatch          func()
	Committed         func(context.Context)
	Presence          func([]*event.Event)
	PresencePublished func(event.Presence)
	DevicesChanged    func([]id.UserID)
	// Failed owns the retry wait for nonfatal failures when set.
	Failed func(fatal bool)
}

// DefaultSyncer provides event registration for verificationhelper. Only
// explicitly dispatched events go to its handlers, never the whole response.
type hiSyncer struct {
	*HiClient
	*mautrix.DefaultSyncer
}

func (h *hiSyncer) updatePresence() {
	if desired := h.SyncHooks.DesiredPresence; desired != nil {
		h.Client.SyncPresence = desired()
	}
}

var _ mautrix.Syncer = (*hiSyncer)(nil)

type contextKey int

const (
	syncContextKey contextKey = iota
	eventDecryptionLockContextKey
)

var isDatabaseBusyError = func(error) bool {
	return false
}

func (h *hiSyncer) ProcessResponse(ctx context.Context, resp *mautrix.RespSync, since string) error {
	return h.processResponse(ctx, resp, since, nil)
}

func (h *hiSyncer) processResponse(ctx context.Context, resp *mautrix.RespSync, since string, meta *slidingSyncMeta) error {
	h.updatePresence()
	hooks := h.SyncHooks
	if hooks.BeginBatch != nil {
		hooks.BeginBatch(len(resp.Rooms.Join)+len(resp.Rooms.Invite)+len(resp.Rooms.Leave), since == "")
	}
	err := h.applyResponse(ctx, resp, since, meta)
	if hooks.EndBatch != nil {
		hooks.EndBatch()
	}
	if err != nil {
		return err
	}
	if hooks.Committed != nil {
		hooks.Committed(ctx)
	}
	if hooks.Presence != nil && len(resp.Presence.Events) > 0 {
		hooks.Presence(resp.Presence.Events)
	}
	if hooks.DevicesChanged != nil && len(resp.DeviceLists.Changed) > 0 {
		hooks.DevicesChanged(slices.Clone(resp.DeviceLists.Changed))
	}
	return nil
}

func (c *HiClient) applyResponse(ctx context.Context, resp *mautrix.RespSync, since string, meta *slidingSyncMeta) error {
	c.lastSync = time.Now()
	if !c.leftSnapshotChecked && c.VerificationState.IsVerified {
		sliding := c.useSlidingSync()
		if progress := c.SlidingProgress(); !sliding || (progress != nil && progress.Done) {
			c.leftSnapshotChecked = true
			if (sliding || since != "") && !c.ForgetForcedUponLeave.Load() {
				if err := c.addLeftSnapshot(ctx, resp); err != nil {
					zerolog.Ctx(ctx).Warn().Err(err).Msg("Failed to load left rooms")
				}
			}
		}
	}
	if since != "" {
		ctx = context.WithValue(ctx, syncContextKey, &syncContext{evt: &jsoncmd.SyncComplete{
			Since:           &since,
			Rooms:           make(map[id.RoomID]*jsoncmd.SyncRoom, len(resp.Rooms.Join)),
			InvitedRooms:    make([]*database.InvitedRoom, 0, len(resp.Rooms.Invite)),
			LeftRooms:       make([]id.RoomID, 0, len(resp.Rooms.Leave)),
			ServerTimestamp: time.Now().UnixMilli(),
		}})
	}
	hasEncrypted := c.preProcessSyncResponse(ctx, resp)
	for i := 0; ; i++ {
		doProcessTxn := func(ctx context.Context) error {
			return c.DB.DoTxn(ctx, nil, func(ctx context.Context) error {
				return c.processSyncResponse(ctx, resp, since, meta)
			})
		}
		var err error
		if hasEncrypted {
			err = c.withEventDecryptionLock(ctx, "", false, doProcessTxn)
		} else {
			err = doProcessTxn(ctx)
		}
		if err == nil {
			break
		}
		failure := &connstate.ApplyError{Err: err}
		if i >= 24 || !isDatabaseBusyError(err) {
			return failure
		}

		delay := busyRetryDelay(i)
		zerolog.Ctx(ctx).Warn().Err(err).Dur("retry_in", delay).Msg("Database is busy, retrying")
		c.markSyncErrored(failure, false)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
	}
	if meta != nil {
		cursors := meta.Cursors
		c.Account.SlidingPos, c.Account.SlidingToDeviceSince = cursors.Pos, cursors.ToDeviceSince
	} else {
		c.Account.NextBatch = resp.NextBatch
	}
	c.postProcessSyncResponse(ctx, resp, since)
	c.syncErrors = 0
	c.markSyncOK()
	return nil
}

// busyRetry is the wait before retrying a sync response the database was
// too busy to store: short, since the writer holding the lock is local, and
// spread so it gets a chance to finish.
var busyRetry = backoff.Policy{Min: 50 * time.Millisecond, Max: time.Second, Jitter: 0.2}

func busyRetryDelay(attempt int) time.Duration { return busyRetry.Delay(attempt) }

func (h *hiSyncer) OnFailedSync(_ *mautrix.RespSync, err error) (time.Duration, error) {
	h.updatePresence()
	c := h.HiClient
	if c.IsGuest() && errors.Is(err, MGuestAccessForbidden) {
		return 0, err
	}
	if errors.Is(err, mautrix.MUnknownToken) || errors.Is(err, mautrix.ErrOAuthInvalidGrant) {
		if c.SyncHooks.Failed != nil {
			c.SyncHooks.Failed(true)
		}
		return 0, err
	}
	c.syncErrors++
	c.markSyncErrored(err, false)
	if c.SyncHooks.Failed != nil {
		c.Log.Err(err).Msg("Sync failed")
		c.SyncHooks.Failed(false)
		return 0, nil
	}
	delay := time.Second
	if c.syncErrors > 5 {
		delay = min(time.Duration(c.syncErrors)*time.Second, 30*time.Second)
	}
	c.Log.Err(err).Dur("retry_in", delay).Msg("Sync failed")
	return delay, nil
}

func (h *hiSyncer) GetFilterJSON(_ id.UserID) *mautrix.Filter {
	if !h.VerificationState.IsVerified {
		return &mautrix.Filter{
			Presence: &mautrix.FilterPart{
				NotRooms: []id.RoomID{"*"},
			},
			Room: &mautrix.RoomFilter{
				NotRooms: []id.RoomID{"*"},
			},
		}
	}
	return &mautrix.Filter{
		Room: &mautrix.RoomFilter{
			IncludeLeave: true,
			State: &mautrix.FilterPart{
				LazyLoadMembers: true,
			},
			Timeline: &mautrix.FilterPart{
				Limit:           100,
				LazyLoadMembers: true,
			},
		},
	}
}

type hiStore HiClient

var _ mautrix.SyncStore = (*hiStore)(nil)

func (h *hiStore) SaveFilterID(_ context.Context, _ id.UserID, _ string) error { return nil }
func (h *hiStore) LoadFilterID(_ context.Context, userID id.UserID) (string, error) {
	if (*HiClient)(h).IsGuest() {
		// Synapse denies guest filter uploads but accepts inline filters on /sync.
		// compat(synapse)
		data, err := json.Marshal((*HiClient)(h).Client.Syncer.GetFilterJSON(userID))
		return string(data), err
	}
	return "", nil
}

func (h *hiStore) SaveNextBatch(ctx context.Context, userID id.UserID, nextBatchToken string) error {
	// This is intentionally a no-op: we don't want to save the next batch before processing the sync
	return nil
}

func (h *hiStore) LoadNextBatch(_ context.Context, userID id.UserID) (string, error) {
	if h.Account.UserID != userID {
		return "", fmt.Errorf("mismatching user ID")
	}
	return h.Account.NextBatch, nil
}
