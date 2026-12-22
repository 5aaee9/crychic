// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"strings"
	"time"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/hicli"
	"crychic/internal/matrix/mxerr"
	"crychic/internal/state"
)

// offlinePublishTimeout bounds the best-effort offline update on exit and
// logout, so a slow homeserver cannot hold them up.
const offlinePublishTimeout = 3 * time.Second

// presenceFor maps the presence preference and the user's idleness to the
// presence this device publishes.
func presenceFor(mode config.PresenceMode, idle bool) event.Presence {
	switch mode {
	case config.PresenceOnline:
		return event.PresenceOnline
	case config.PresenceAway:
		return event.PresenceUnavailable
	case config.PresenceOffline:
		return event.PresenceOffline
	}
	if idle {
		return event.PresenceUnavailable
	}
	return event.PresenceOnline
}

func (s *Service) desiredPresence() event.Presence {
	return presenceFor(s.prefs.Get().PresenceMode, s.idle.Load())
}

// seedInitialPresence aligns the client's first sync set_presence and
// lastPresence with the saved preference so startup does not issue a redundant
// PUT /presence before sync runs.
func (s *Service) seedInitialPresence() {
	initial := s.desiredPresence()
	s.lastPresence.Store(initial)
	if s.client != nil && s.client.Client != nil {
		s.client.Client.SyncPresence = initial
	}
}

// SetIdle reports whether the user has been away from the computer for the
// auto-away timeout. It only matters in the automatic presence mode.
func (s *Service) SetIdle(idle bool) {
	s.idle.Store(idle)
	s.refreshPresence()
}

func (s *Service) usesSlidingSync() bool {
	return s.client != nil && s.client.UsesSlidingSync()
}

func (s *Service) presenceInterval() time.Duration {
	if s.presencePollInterval > 0 {
		return s.presencePollInterval
	}
	return presencePollInterval
}

// startPresence fetches initial presence and, under sliding sync, polls the
// active DM peer's presence because Synapse's sliding sync endpoint does not
// deliver m.presence events (own online keepalive is handled by hicli).
// compat(synapse)
func (s *Service) startPresence(ctx context.Context) {
	if s.client == nil || s.client.Client == nil || !s.client.IsLoggedIn() || s.sessionEnded.Load() {
		return
	}
	if s.usesSlidingSync() {
		s.pollSlidingPresence(ctx)
		if ctx.Err() == nil && !s.isPresenceUnsupported() {
			s.startPresenceLoop()
		}
	}
	s.fetchInitialPresence(ctx)
}

func (s *Service) pollSlidingPresence(ctx context.Context) {
	if !s.usesSlidingSync() || s.isPresenceUnsupported() || !s.client.IsLoggedIn() || s.sessionEnded.Load() {
		return
	}
	if s.net != nil && s.net.systemOffline.Load() {
		return
	}
	var users []id.UserID
	if s.desiredPresence() == event.PresenceOffline {
		s.store.WithRLock(func(st *state.Store) {
			if st.Account.UserID != "" {
				users = append(users, st.Account.UserID)
			}
		})
	}
	if roomID := s.ActiveRoom(); roomID != "" {
		s.store.WithRLock(func(st *state.Store) {
			if r := st.Rooms[roomID]; r != nil && r.DMUserID != "" {
				users = append(users, r.DMUserID)
			}
		})
	}
	s.fetchPresenceForUsersWithTTL(ctx, users, s.presenceInterval())
}

func (s *Service) startPresenceLoop() {
	if !s.usesSlidingSync() || s.isPresenceUnsupported() || s.client == nil || !s.client.IsLoggedIn() || s.sessionEnded.Load() {
		return
	}
	s.presencePollMu.Lock()
	defer s.presencePollMu.Unlock()
	if s.presencePollCancel != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	s.presencePollCancel, s.presencePollDone = cancel, done
	interval := s.presenceInterval()
	go func() {
		defer close(done)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			if ctx.Err() != nil || !s.usesSlidingSync() || s.isPresenceUnsupported() {
				return
			}
			s.pollSlidingPresence(ctx)
		}
	}()
}

// pausePresence stops presence traffic while the server has ended the
// session; Start resumes it after signing in again. It does not wait for the
// poll loop, because the session can end from inside a poll.
func (s *Service) pausePresence() {
	s.presencePollMu.Lock()
	cancel := s.presencePollCancel
	s.presencePollCancel, s.presencePollDone = nil, nil
	s.presencePollMu.Unlock()
	if cancel != nil {
		cancel()
	}
	s.stopPresenceRetry(false)
}

func (s *Service) stopPresenceLoop() {
	s.presencePollMu.Lock()
	cancel := s.presencePollCancel
	done := s.presencePollDone
	s.presencePollCancel, s.presencePollDone = nil, nil
	s.presencePollMu.Unlock()
	if cancel != nil {
		cancel()
		<-done
	}
}

func (s *Service) stopPresenceRetry(permanent bool) {
	s.presenceRetryMu.Lock()
	defer s.presenceRetryMu.Unlock()
	if permanent {
		s.presenceStopped = true
	}
	if s.presenceRetryTimer != nil {
		s.presenceRetryTimer.Stop()
		s.presenceRetryTimer = nil
	}
}

func (s *Service) schedulePresenceRetry(delay time.Duration) {
	s.presenceRetryMu.Lock()
	defer s.presenceRetryMu.Unlock()
	if s.presenceStopped {
		return
	}
	if s.presenceRetryTimer != nil {
		s.presenceRetryTimer.Stop()
	}
	s.presenceRetryTimer = time.AfterFunc(max(delay, time.Millisecond), func() {
		s.presenceRetryMu.Lock()
		stopped := s.presenceStopped
		s.presenceRetryTimer = nil
		s.presenceRetryMu.Unlock()
		if !stopped {
			s.refreshPresence()
		}
	})
}

// refreshPresence publishes the desired presence when it changed. The next
// sync request carries it too, but the explicit update shows it right away
// instead of after the current long poll ends.
func (s *Service) refreshPresence() {
	if s.client == nil || s.client.Client == nil || !s.client.IsLoggedIn() || s.isPresenceUnsupported() || s.sessionEnded.Load() {
		return
	}
	next := s.desiredPresence()
	if cur, _ := s.lastPresence.Load().(event.Presence); cur == next {
		s.stopPresenceRetry(false)
		return
	}
	if wait := s.client.PresenceRetryAfter(); wait > 0 {
		s.schedulePresenceRetry(wait)
		return
	}
	s.stopPresenceRetry(false)
	prev := s.lastPresence.Swap(next)
	if prev == next {
		return
	}
	prevPresence, _ := prev.(event.Presence)
	go func() {
		ctx, cancel := context.WithTimeout(mautrix.WithMaxRetries(context.Background(), 0), 15*time.Second)
		defer cancel()
		if err := s.publishPresence(ctx, "", nil); err != nil {
			s.lastPresence.CompareAndSwap(next, prevPresence)
			if isPresenceUnsupportedError(err) {
				s.log.Debug().Err(err).Str("presence", string(next)).Msg("Presence endpoint unsupported")
			} else if retryAfter, limited := hicli.PresenceRateLimitDelay(err); limited {
				s.log.Debug().Err(err).Str("presence", string(next)).Dur("retry_after", retryAfter).Msg("Presence update rate limited, retrying later")
				s.schedulePresenceRetry(max(s.client.PresenceRetryAfter(), retryAfter))
			} else {
				s.log.Warn().Err(err).Str("presence", string(next)).Msg("Failed to publish presence")
			}
		}
	}()
}

// publishOffline tells the homeserver this device went offline, before the
// client stops on exit or logout. It is best effort and never retries on 429.
func (s *Service) publishOffline(ctx context.Context) {
	if s.client == nil || !s.client.IsLoggedIn() || s.isPresenceUnsupported() {
		return
	}
	if last, _ := s.lastPresence.Load().(event.Presence); last == event.PresenceOffline {
		return
	}
	if s.client.PresenceRetryAfter() > 0 {
		return
	}
	pubCtx, cancel := context.WithTimeout(mautrix.WithMaxRetries(ctx, 0), offlinePublishTimeout)
	defer cancel()
	if err := s.publishPresence(pubCtx, event.PresenceOffline, nil); err != nil {
		s.log.Debug().Err(err).Msg("Failed to publish offline presence")
	}
}

// SetOwnStatusMessage sets the account's presence status message; an empty or
// blank message clears it.
func (s *Service) SetOwnStatusMessage(ctx context.Context, msg string) error {
	msg = strings.TrimSpace(msg)
	return s.publishPresence(ctx, "", &msg)
}

// publishPresence sends presence, or the desired presence when it is empty,
// together with statusMsg, or with the status message the homeserver holds
// when statusMsg is nil, so presence changes never drop a status set from
// another client. HiClient.PublishPresence echoes the update back through
// SyncHooks.Presence (ingestPresence) to update local state and TTL.
func (s *Service) publishPresence(ctx context.Context, presence event.Presence, statusMsg *string) error {
	if s.client == nil || s.client.Client == nil || !s.client.IsLoggedIn() {
		return mxerr.ErrClientUnavailable
	}
	if presence == "" {
		presence = s.desiredPresence()
	}
	_, _, err := s.client.PublishPresence(ctx, presence, statusMsg)
	return err
}

// applyPresenceLocked records a user's presence and status message, ignoring
// unknown presence values, and reports whether anything changed.
func applyPresenceLocked(st *state.Store, uid id.UserID, p event.Presence, statusMsg string) bool {
	next, ok := mapMatrixPresence(p)
	if !ok {
		return false
	}
	changed := false
	if st.Presence[uid] != next {
		st.Presence[uid] = next
		changed = true
	}
	if st.StatusMessages[uid] != statusMsg {
		if statusMsg == "" {
			delete(st.StatusMessages, uid)
		} else {
			st.StatusMessages[uid] = statusMsg
		}
		changed = true
	}
	return changed
}
