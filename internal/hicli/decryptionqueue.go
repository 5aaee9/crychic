// Copyright (c) 2024 Tulir Asokan
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this
// file, You can obtain one at http://mozilla.org/MPL/2.0/.

package hicli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"runtime/debug"
	"sync"
	"time"

	"github.com/rs/zerolog"
	"github.com/tidwall/gjson"
	"go.mau.fi/util/exstrings"
	"go.mau.fi/util/jsontime"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/crypto"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/backoff"
	"crychic/internal/hicli/database"
	"crychic/internal/hicli/jsoncmd"
)

// keyRequestBackoff paces the request queue after a key backup fetch, a key
// request or a device list fetch fails, so an offline client waits instead of
// retrying the same work in a tight loop.
var keyRequestBackoff = backoff.Slow

// maxBackupFetchAttempts is how many times a key backup fetch that failed for
// a passing reason is tried before the queue asks other devices instead.
const maxBackupFetchAttempts = 4

// errBackupKeyUnusable marks a backup entry that was fetched but cannot be
// used, which no retry will fix.
var errBackupKeyUnusable = errors.New("key backup entry is unusable")

// isTransientRequestError reports whether a failed request may succeed if
// tried again later: the network failed, the server was overloaded or
// rate limited the client, or it answered with a server error.
func isTransientRequestError(err error) bool {
	if errors.Is(err, errBackupKeyUnusable) {
		return false
	}
	var httpErr mautrix.HTTPError
	if errors.As(err, &httpErr) && httpErr.Response != nil {
		code := httpErr.Response.StatusCode
		return code == http.StatusTooManyRequests || code >= http.StatusInternalServerError
	}
	return true
}

func (h *HiClient) fetchFromKeyBackup(ctx context.Context, roomID id.RoomID, sessionID id.SessionID) (*crypto.InboundGroupSession, error) {
	data, err := h.Client.GetKeyBackupForRoomAndSession(ctx, h.KeyBackupVersion, roomID, sessionID)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch key from server: %w", err)
	} else if data == nil {
		return nil, nil
	}
	decrypted, err := data.SessionData.Decrypt(h.KeyBackupKey)
	if err != nil {
		return nil, fmt.Errorf("%w: failed to decrypt key: %w", errBackupKeyUnusable, err)
	}
	sess, err := h.Crypto.ImportRoomKeyFromBackup(ctx, h.KeyBackupVersion, roomID, sessionID, decrypted)
	if err != nil {
		return nil, fmt.Errorf("failed to import decrypted key: %w", err)
	}
	return sess, nil
}

func (h *HiClient) handleReceivedMegolmSession(ctx context.Context, roomID id.RoomID, sessionID id.SessionID, firstKnownIndex uint32) {
	log := zerolog.Ctx(ctx)
	err := h.DB.SessionRequest.Remove(ctx, sessionID, firstKnownIndex)
	if err != nil {
		log.Warn().Err(err).Msg("Failed to remove session request after receiving megolm session")
	}
	// When receiving megolm sessions in sync, wake up the request queue to ensure they get uploaded to key backup
	syncCtx, ok := ctx.Value(syncContextKey).(*syncContext)
	if ok {
		syncCtx.shouldWakeupRequestQueue = true
	}
	events, err := h.DB.Event.GetFailedByMegolmSessionID(ctx, roomID, sessionID)
	if err != nil {
		log.Err(err).Msg("Failed to get events that failed to decrypt to retry decryption")
	} else if len(events) == 0 {
		log.Trace().Msg("No events to retry decryption for")
	} else {
		go h.bgHandleReceivedMegolmSession(context.WithValue(ctx, syncContextKey, nil), roomID, firstKnownIndex, events)
	}
}

func (h *HiClient) bgHandleReceivedMegolmSession(
	ctx context.Context,
	roomID id.RoomID,
	firstKnownIndex uint32,
	events []*database.Event,
) {
	if ctx.Err() != nil {
		return
	}
	defer h.backgroundMegolmDecrypters.Task()()
	log := zerolog.Ctx(ctx)
	decrypted := events[:0]
	for _, evt := range events {
		if evt.Decrypted != nil {
			continue
		}
		result := gjson.GetBytes(evt.Content, "ciphertext")
		idx, err := crypto.ParseMegolmMessageIndex(exstrings.UnsafeBytes(result.Str))
		if err != nil {
			log.Warn().Err(err).Stringer("event_id", evt.ID).Msg("Failed to parse megolm message index")
		} else if uint32(idx) < firstKnownIndex {
			log.Debug().Stringer("event_id", evt.ID).Msg("Skipping event with megolm message index lower than first known index")
			continue
		}

		rawEvt := evt.AsRawMautrix()
		if rawEvt == nil {
			continue
		}
		var mautrixEvt *event.Event
		mautrixEvt, err = h.decryptEventInto(ctx, rawEvt, evt)
		if err != nil {
			log.Warn().Err(err).Stringer("event_id", evt.ID).Msg("Failed to decrypt event even after receiving megolm session")
		} else {
			decrypted = append(decrypted, evt)
			h.postDecryptProcess(ctx, nil, evt, mautrixEvt)
			ch, ok := h.eventDecryptionWaiters.Pop(evt.ID)
			if ok {
				close(ch)
			}
		}
	}
	if len(decrypted) > 0 {
		var newPreview database.EventRowID
		var newSortingTimestamp jsontime.UnixMilli
		err := h.DB.DoTxn(ctx, nil, func(ctx context.Context) error {
			for _, evt := range decrypted {
				err := h.DB.Event.UpdateDecrypted(ctx, evt)
				if err != nil {
					return fmt.Errorf("failed to save decrypted content for %s: %w", evt.ID, err)
				}
				if evt.CanUseForPreview() {
					changedPreview, changedSortingTimestamp, err := h.DB.Room.UpdatePreviewIfLaterOnTimeline(ctx, evt.RoomID, evt.RowID, evt.Timestamp)
					if err != nil {
						return fmt.Errorf("failed to update room %s preview to %d: %w", evt.RoomID, evt.RowID, err)
					}
					if changedPreview != 0 {
						newPreview = changedPreview
					}
					if !changedSortingTimestamp.IsZero() {
						newSortingTimestamp = changedSortingTimestamp
					}
				}
			}
			return nil
		})
		if err != nil {
			log.Err(err).Msg("Failed to save decrypted events")
		} else {
			h.EventHandler(&jsoncmd.EventsDecrypted{
				Events:            decrypted,
				PreviewEventRowID: newPreview,
				SortingTimestamp:  newSortingTimestamp,
				RoomID:            roomID,
			})
		}
	}
}

func (h *HiClient) WakeupRequestQueue() {
	select {
	case h.requestQueueWakeup <- struct{}{}:
	default:
	}
}

func (h *HiClient) RunRequestQueue(ctx context.Context) {
	log := zerolog.Ctx(ctx).With().Str("action", "request queue").Logger()
	ctx = log.WithContext(ctx)
	log.Info().Msg("Starting key request queue")
	defer func() {
		log.Info().Msg("Stopping key request queue")
	}()
	var deviceListFailures int
	var deviceListRetryAt time.Time
	for {
		if time.Now().After(deviceListRetryAt) {
			err := h.FetchKeysForOutdatedUsers(ctx)
			if err != nil {
				deviceListRetryAt = time.Now().Add(keyRequestBackoff.Delay(deviceListFailures))
				deviceListFailures++
				log.Err(err).Time("retry_at", deviceListRetryAt).
					Msg("Failed to fetch outdated device lists for tracked users")
			} else {
				deviceListFailures = 0
				deviceListRetryAt = time.Time{}
			}
		}
		if err := h.processRoomKeyBundles(ctx); err != nil {
			log.Err(err).Msg("Failed to process room key bundles")
		}
		h.uploadKeysToBackup(ctx)
		madeRequests, err := h.RequestQueuedSessions(ctx)
		if err != nil {
			log.Err(err).Msg("Failed to handle session request queue")
		} else if madeRequests {
			continue
		}
		retryAt := deviceListRetryAt
		if at, ok, err := h.DB.SessionRequest.NextAttemptAt(ctx); err != nil {
			log.Err(err).Msg("Failed to get next session request retry time")
		} else if ok && (retryAt.IsZero() || at.Before(retryAt)) {
			retryAt = at
		}
		if !h.waitRequestQueue(ctx, retryAt) {
			return
		}
	}
}

// waitRequestQueue blocks until the queue is woken up or retryAt passes,
// and returns false when ctx ends. A zero retryAt waits for a wakeup only.
func (h *HiClient) waitRequestQueue(ctx context.Context, retryAt time.Time) bool {
	var retry <-chan time.Time
	if !retryAt.IsZero() {
		// Never wait less than a second, so a clock that disagrees with the
		// stored retry times cannot turn this into a busy loop.
		timer := time.NewTimer(max(time.Until(retryAt), time.Second))
		defer timer.Stop()
		retry = timer.C
	}
	select {
	case <-ctx.Done():
		return false
	case <-h.requestQueueWakeup:
	case <-retry:
	}
	return true
}

// postponeSessionRequest counts a failed attempt at req and sets when it
// may be tried again.
func (h *HiClient) postponeSessionRequest(ctx context.Context, req *database.SessionRequest) {
	retryAt := time.Now().Add(keyRequestBackoff.Delay(req.Attempts))
	req.Attempts++
	err := h.DB.SessionRequest.Postpone(ctx, req.SessionID, req.Attempts, retryAt)
	if err != nil {
		zerolog.Ctx(ctx).Err(err).Stringer("session_id", req.SessionID).
			Msg("Failed to postpone session request after a failed attempt")
	}
}

func (h *HiClient) requestQueuedSession(ctx context.Context, req *database.SessionRequest) {
	log := zerolog.Ctx(ctx)
	if !req.BackupChecked {
		sess, err := h.fetchFromKeyBackup(ctx, req.RoomID, req.SessionID)
		if err != nil && ctx.Err() != nil {
			// Shutting down: leave the request as it was for the next start.
			return
		} else if err != nil && isTransientRequestError(err) && req.Attempts+1 < maxBackupFetchAttempts {
			log.Warn().Err(err).
				Stringer("session_id", req.SessionID).
				Int("attempt", req.Attempts+1).
				Msg("Failed to fetch session from key backup, will try again")
			h.postponeSessionRequest(ctx, req)
		} else if err != nil || sess == nil || sess.Internal.FirstKnownIndex() > req.MinIndex {
			if err != nil {
				log.Err(err).
					Stringer("session_id", req.SessionID).
					Msg("Failed to fetch session from key backup, asking other devices instead")
			}
			req.BackupChecked = true
			err = h.DB.SessionRequest.Put(ctx, req)
			if err != nil {
				log.Err(err).Stringer("session_id", req.SessionID).Msg("Failed to update session request after checking backup")
			}
		} else {
			log.Debug().Stringer("session_id", req.SessionID).
				Msg("Found session with sufficiently low first known index, removing from queue")
			err = h.DB.SessionRequest.Remove(ctx, req.SessionID, sess.Internal.FirstKnownIndex())
			if err != nil {
				log.Err(err).Stringer("session_id", req.SessionID).Msg("Failed to remove session from request queue")
			}
		}
	} else {
		err := h.Crypto.SendRoomKeyRequest(ctx, req.RoomID, "", req.SessionID, "", map[id.UserID][]id.DeviceID{
			h.Account.UserID: {"*"},
			req.Sender:       {"*"},
		})
		if err != nil && ctx.Err() != nil {
			return
		} else if err != nil {
			log.Err(err).
				Stringer("session_id", req.SessionID).
				Int("attempt", req.Attempts+1).
				Msg("Failed to send key request, will try again")
			h.postponeSessionRequest(ctx, req)
		} else {
			log.Debug().Stringer("session_id", req.SessionID).Msg("Sent key request")
			req.RequestSent = true
			err = h.DB.SessionRequest.Put(ctx, req)
			if err != nil {
				log.Err(err).Stringer("session_id", req.SessionID).Msg("Failed to update session request after sending request")
			}
		}
	}
}

const MaxParallelRequests = 5

func (h *HiClient) RequestQueuedSessions(ctx context.Context) (bool, error) {
	sessions, err := h.DB.SessionRequest.Next(ctx, MaxParallelRequests, time.Now())
	if err != nil {
		return false, fmt.Errorf("failed to get next events to decrypt: %w", err)
	} else if len(sessions) == 0 {
		return false, nil
	}
	var wg sync.WaitGroup
	var panicOnce sync.Once
	var panicked any
	wg.Add(len(sessions))
	for _, req := range sessions {
		go func() {
			defer wg.Done()
			// A panic here would kill the process; hand it to the queue loop's
			// goroutine so its supervisor logs it and restarts the loop.
			defer func() {
				if r := recover(); r != nil {
					stack := debug.Stack()
					panicOnce.Do(func() { panicked = fmt.Sprintf("%v\n%s", r, stack) })
				}
			}()
			h.requestQueuedSession(ctx, req)
		}()
	}
	wg.Wait()
	if panicked != nil {
		panic(panicked)
	}

	return true, err
}

func (h *HiClient) FetchKeysForOutdatedUsers(ctx context.Context) error {
	outdatedUsers, err := h.Crypto.CryptoStore.GetOutdatedTrackedUsers(ctx)
	if err != nil {
		return err
	} else if len(outdatedUsers) == 0 {
		return nil
	}
	_, err = h.Crypto.FetchKeys(ctx, outdatedUsers, false)
	return err
}
