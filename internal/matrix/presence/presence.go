// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package presence publishes this device's presence and typing, and fetches
// the presence of other users.
package presence

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rs/zerolog"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/hicli"
	"crychic/internal/matrix/mxerr"
	"crychic/internal/state"
)

// Host is what presence needs from the account service around it.
type Host interface {
	// Notify tells the UI that the store changed.
	Notify()
	// Offline reports whether the system has no network.
	Offline() bool
	// SessionEnded reports whether the server stopped accepting the token.
	SessionEnded() bool
	// ActiveRoom is the room the UI shows.
	ActiveRoom() id.RoomID
}

// Presence publishes this device's presence and typing, and fetches the
// presence of others.
type Presence struct {
	host   Host
	client func() *hicli.HiClient
	store  *state.Store
	prefs  func() *config.AccountPrefsStore
	log    zerolog.Logger

	idle       atomic.Bool
	pollMu     sync.Mutex
	pollCancel context.CancelFunc
	pollDone   chan struct{}
	pollEvery  time.Duration
	retryMu    sync.Mutex
	retryTimer *time.Timer
	stopped    bool
	// last holds the event.Presence last published for the idle and preference state.
	last atomic.Value
	// mode holds the config.PresenceMode the homeserver was last told about.
	mode atomic.Value

	fetchMu  sync.Mutex
	fetched  map[id.UserID]time.Time
	inflight map[id.UserID]bool

	typingMu    sync.Mutex
	typingRoom  id.RoomID
	typingUntil time.Time
}

// New returns the presence of one account. client and prefs are looked up on
// each use, since both are replaced while it lives on.
func New(host Host, client func() *hicli.HiClient, store *state.Store, prefs func() *config.AccountPrefsStore, log zerolog.Logger) *Presence {
	return &Presence{
		host: host, client: client, store: store, prefs: prefs, log: log,
		fetched:  make(map[id.UserID]time.Time),
		inflight: make(map[id.UserID]bool),
	}
}

// Published records a presence the client sent on its own.
func (s *Presence) Published(p event.Presence) { s.last.Store(p) }

// Stop ends the poll, waits for it, then cancels a pending retry. After a
// permanent stop no retry is scheduled again.
func (s *Presence) Stop(permanent bool) {
	s.stopLoop()
	s.stopRetry(permanent)
}

// Clear forgets when each user's presence was fetched.
func (s *Presence) Clear() {
	s.fetchMu.Lock()
	clear(s.fetched)
	clear(s.inflight)
	s.fetchMu.Unlock()
}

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

// Desired is the presence this device should have now.
func (s *Presence) Desired() event.Presence {
	return presenceFor(s.prefs().Get().PresenceMode, s.idle.Load())
}

// Seed aligns the client's first sync set_presence and
// last with the saved preference so startup does not issue a redundant
// PUT /presence before sync runs.
func (s *Presence) Seed() {
	initial := s.Desired()
	s.last.Store(initial)
	s.mode.Store(s.prefs().Get().PresenceMode)
	if s.client() != nil && s.client().Client != nil {
		s.client().Client.SyncPresence = initial
	}
}

// SetIdle reports whether the user has been away from the computer for the
// auto-away timeout. It only matters in the automatic presence mode.
func (s *Presence) SetIdle(idle bool) {
	s.idle.Store(idle)
	s.Refresh()
}

func (s *Presence) usesSlidingSync() bool {
	return s.client() != nil && s.client().UsesSlidingSync()
}

func (s *Presence) interval() time.Duration {
	if s.pollEvery > 0 {
		return s.pollEvery
	}
	return pollInterval
}

// Start fetches initial presence and, under sliding sync, polls the
// active DM peer's presence because Synapse's sliding sync endpoint does not
// deliver m.presence events. It polls the user's own too, for a status message
// set on another device.
// compat(synapse)
func (s *Presence) Start(ctx context.Context) {
	if s.client() == nil || s.client().Client == nil || !s.client().IsLoggedIn() || s.host.SessionEnded() {
		return
	}
	if s.usesSlidingSync() {
		s.pollSliding(ctx)
		if ctx.Err() == nil && !s.unsupported() {
			s.startLoop()
		}
	}
	s.fetchInitial(ctx)
}

func (s *Presence) pollSliding(ctx context.Context) {
	if !s.usesSlidingSync() || s.unsupported() || !s.client().IsLoggedIn() || s.host.SessionEnded() {
		return
	}
	if s.host.Offline() {
		return
	}
	var users []id.UserID
	s.store.WithRLock(func(st *state.Store) {
		if st.Account.UserID != "" {
			users = append(users, st.Account.UserID)
		}
	})
	if roomID := s.host.ActiveRoom(); roomID != "" {
		s.store.WithRLock(func(st *state.Store) {
			if r := st.Rooms[roomID]; r != nil && r.DMUserID != "" {
				users = append(users, r.DMUserID)
			}
		})
	}
	s.fetchUsersWithTTL(ctx, users, s.interval())
}

func (s *Presence) startLoop() {
	if !s.usesSlidingSync() || s.unsupported() || s.client() == nil || !s.client().IsLoggedIn() || s.host.SessionEnded() {
		return
	}
	s.pollMu.Lock()
	defer s.pollMu.Unlock()
	if s.pollCancel != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	s.pollCancel, s.pollDone = cancel, done
	interval := s.interval()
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
			if ctx.Err() != nil || !s.usesSlidingSync() || s.unsupported() {
				return
			}
			s.pollSliding(ctx)
		}
	}()
}

// Pause stops presence traffic while the server has ended the
// session; Start resumes it after signing in again. It does not wait for the
// poll loop, because the session can end from inside a poll.
func (s *Presence) Pause() {
	s.pollMu.Lock()
	cancel := s.pollCancel
	s.pollCancel, s.pollDone = nil, nil
	s.pollMu.Unlock()
	if cancel != nil {
		cancel()
	}
	s.stopRetry(false)
}

func (s *Presence) stopLoop() {
	s.pollMu.Lock()
	cancel := s.pollCancel
	done := s.pollDone
	s.pollCancel, s.pollDone = nil, nil
	s.pollMu.Unlock()
	if cancel != nil {
		cancel()
		<-done
	}
}

func (s *Presence) stopRetry(permanent bool) {
	s.retryMu.Lock()
	defer s.retryMu.Unlock()
	if permanent {
		s.stopped = true
	}
	if s.retryTimer != nil {
		s.retryTimer.Stop()
		s.retryTimer = nil
	}
}

func (s *Presence) scheduleRetry(delay time.Duration) {
	s.retryMu.Lock()
	defer s.retryMu.Unlock()
	if s.stopped {
		return
	}
	if s.retryTimer != nil {
		s.retryTimer.Stop()
	}
	s.retryTimer = time.AfterFunc(max(delay, time.Millisecond), func() {
		s.retryMu.Lock()
		stopped := s.stopped
		s.retryTimer = nil
		s.retryMu.Unlock()
		if !stopped {
			s.Refresh()
		}
	})
}

// Refresh publishes the desired presence when it changed. A mode the user
// picked is sent right away. Going idle or coming back is left to sync, which
// speaks for this device only and cannot overwrite the status message.
func (s *Presence) Refresh() {
	if s.client() == nil || s.client().Client == nil || !s.client().IsLoggedIn() || s.unsupported() || s.host.SessionEnded() {
		return
	}
	mode, next := s.prefs().Get().PresenceMode, s.Desired()
	if cur, _ := s.last.Load().(event.Presence); cur == next {
		s.mode.Store(mode)
		s.stopRetry(false)
		return
	}
	if told, ok := s.mode.Load().(config.PresenceMode); ok && told == mode {
		s.last.Store(next)
		s.showOwn(next)
		s.client().PresenceChanged()
		return
	}
	if wait := s.client().PresenceRetryAfter(); wait > 0 {
		s.scheduleRetry(wait)
		return
	}
	s.stopRetry(false)
	prev := s.last.Swap(next)
	if prev == next {
		return
	}
	prevPresence, _ := prev.(event.Presence)
	go func() {
		ctx, cancel := context.WithTimeout(mautrix.WithMaxRetries(context.Background(), 0), 15*time.Second)
		defer cancel()
		if err := s.publish(ctx, "", nil); err != nil {
			s.last.CompareAndSwap(next, prevPresence)
			if isUnsupportedError(err) {
				s.log.Debug().Err(err).Str("presence", string(next)).Msg("Presence endpoint unsupported")
			} else if retryAfter, limited := hicli.PresenceRateLimitDelay(err); limited {
				s.log.Debug().Err(err).Str("presence", string(next)).Dur("retry_after", retryAfter).Msg("Presence update rate limited, retrying later")
				s.scheduleRetry(max(s.client().PresenceRetryAfter(), retryAfter))
			} else {
				s.log.Warn().Err(err).Str("presence", string(next)).Msg("Failed to publish presence")
			}
			return
		}
		s.mode.Store(mode)
	}()
}

// showOwn shows this device's presence before the homeserver echoes it.
func (s *Presence) showOwn(p event.Presence) {
	changed := false
	s.store.WithLock(func(st *state.Store) {
		if self := st.Account.UserID; self != "" {
			changed = applyLocked(st, self, p, st.StatusMessages[self])
		}
	})
	if changed {
		s.host.Notify()
	}
}

// PublishOffline tells the homeserver this device went offline, before the
// client stops on exit or logout. It is best effort and never retries on 429.
func (s *Presence) PublishOffline(ctx context.Context) {
	if s.client() == nil || !s.client().IsLoggedIn() || s.unsupported() {
		return
	}
	if last, _ := s.last.Load().(event.Presence); last == event.PresenceOffline {
		return
	}
	if s.client().PresenceRetryAfter() > 0 {
		return
	}
	pubCtx, cancel := context.WithTimeout(mautrix.WithMaxRetries(ctx, 0), offlinePublishTimeout)
	defer cancel()
	if err := s.publish(pubCtx, event.PresenceOffline, nil); err != nil {
		s.log.Debug().Err(err).Msg("Failed to publish offline presence")
	}
}

// SetStatusMessage sets the account's presence status message; an empty or
// blank message clears it.
func (s *Presence) SetStatusMessage(ctx context.Context, msg string) error {
	msg = strings.TrimSpace(msg)
	return s.publish(ctx, "", &msg)
}

// publish sends presence, or the desired presence when it is empty,
// together with statusMsg, or with the status message the homeserver holds
// when statusMsg is nil, so presence changes never drop a status set from
// another client. HiClient.PublishPresence echoes the update back through
// SyncHooks.Presence (Ingest) to update local state and TTL.
func (s *Presence) publish(ctx context.Context, presence event.Presence, statusMsg *string) error {
	if s.client() == nil || s.client().Client == nil || !s.client().IsLoggedIn() {
		return mxerr.ErrClientUnavailable
	}
	if presence == "" {
		presence = s.Desired()
	}
	_, _, err := s.client().PublishPresence(ctx, presence, statusMsg)
	return err
}

// applyLocked records a user's presence and status message, ignoring
// unknown presence values, and reports whether anything changed.
func applyLocked(st *state.Store, uid id.UserID, p event.Presence, statusMsg string) bool {
	next, ok := mapPresence(p)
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
