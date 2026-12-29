// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"crychic/internal/matrix/delayed"
	"crychic/internal/state"
)

const (
	// scheduledCheckGrace is how long after a message is due it is looked
	// up, giving the homeserver time to send it.
	scheduledCheckGrace = 5 * time.Second
	// scheduledRetryWait is how long to wait before looking again when a
	// look-up failed or the homeserver has not sent a due message yet.
	scheduledRetryWait = time.Minute
	// scheduledLookupTimeout bounds one look-up.
	scheduledLookupTimeout = 20 * time.Second
)

// scheduledCheck wakes checkScheduled when the next scheduled message is due.
type scheduledCheck struct {
	mu    sync.Mutex
	timer *time.Timer
	// running keeps checks from overlapping.
	running atomic.Bool
}

// arm runs check after wait, in place of the check armed before.
func (c *scheduledCheck) arm(wait time.Duration, check func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.stopLocked()
	c.timer = time.AfterFunc(wait, check)
}

func (c *scheduledCheck) stop() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.stopLocked()
}

func (c *scheduledCheck) stopLocked() {
	if c.timer != nil {
		c.timer.Stop()
		c.timer = nil
	}
}

// armScheduledCheck sets the timer that looks up scheduled messages for when
// the next one is due, waiting at least minWait.
func (s *Service) armScheduledCheck(minWait time.Duration) {
	var next time.Time
	s.store.WithRLock(func(st *state.Store) {
		for _, list := range st.Scheduled {
			for _, msg := range list {
				if !msg.Failed && (next.IsZero() || msg.SendAt.Before(next)) {
					next = msg.SendAt
				}
			}
		}
	})
	if next.IsZero() {
		s.scheduled.stop()
		return
	}
	s.scheduled.arm(max(time.Until(next)+scheduledCheckGrace, minWait), s.checkScheduled)
}

// checkScheduled looks up every scheduled message that is due and updates
// its record with what the homeserver did: a sent or cancelled message is
// forgotten, one it could not send is marked failed, and one it delayed
// further moves to its new time.
func (s *Service) checkScheduled() {
	if !s.scheduled.running.CompareAndSwap(false, true) {
		return
	}
	defer s.scheduled.running.Store(false)
	caps := s.ServerCapabilities()
	if !caps.Loaded {
		s.armScheduledCheck(scheduledRetryWait)
		return
	}
	if !caps.DelayedEvents.Available() {
		// Nothing can be asked; the records stay for the user to dismiss.
		return
	}
	now := time.Now()
	var due []state.ScheduledMessage
	s.store.WithRLock(func(st *state.Store) {
		for _, list := range st.Scheduled {
			for _, msg := range list {
				if !msg.Failed && !msg.SendAt.After(now) {
					due = append(due, msg)
				}
			}
		}
	})
	retry := false
	for _, msg := range due {
		ctx, cancel := context.WithTimeout(context.Background(), scheduledLookupTimeout)
		status, err := delayed.Lookup(ctx, s.client.Client, caps.DelayedEvents.API, msg.DelayID)
		cancel()
		switch {
		case errors.Is(err, delayed.ErrNotFound):
			// The homeserver keeps finished events only for a while, so this
			// one was sent or dropped long ago.
			s.forgetScheduled(context.Background(), msg.RoomID, msg.DelayID)
		case err != nil:
			s.log.Debug().Err(err).Str("delay_id", string(msg.DelayID)).Msg("Failed to look up scheduled message")
			retry = true
		default:
			if s.applyScheduledStatus(msg, status, now) {
				retry = true
			}
		}
	}
	var minWait time.Duration
	if retry {
		minWait = scheduledRetryWait
	}
	s.armScheduledCheck(minWait)
}

// applyScheduledStatus updates msg's record with status and reports whether
// msg is due but still waiting on the homeserver.
func (s *Service) applyScheduledStatus(msg state.ScheduledMessage, status delayed.Status, now time.Time) (stillDue bool) {
	ctx := context.Background()
	switch status.Outcome {
	case delayed.Sent, delayed.Cancelled:
		s.forgetScheduled(ctx, msg.RoomID, msg.DelayID)
		return false
	case delayed.Failed:
		msg.Failed = true
	default:
		if status.SendAt.IsZero() || !status.SendAt.After(now) {
			return true
		}
		msg.SendAt = status.SendAt
	}
	s.updateScheduled(ctx, msg)
	return false
}

// updateScheduled saves msg over the record with the same delay ID, if the
// record is still there.
func (s *Service) updateScheduled(ctx context.Context, msg state.ScheduledMessage) {
	var exists bool
	s.store.WithTrackedLock(func(st *state.Store) {
		for _, m := range st.Scheduled[msg.RoomID] {
			if m.DelayID == msg.DelayID {
				exists = true
				st.PutScheduledLocked(msg)
				return
			}
		}
	})
	if !exists {
		// Sent or cancelled from this client meanwhile.
		return
	}
	if err := saveScheduledDB(ctx, s.sqlDB, msg); err != nil {
		s.log.Warn().Err(err).Str("delay_id", string(msg.DelayID)).Msg("Failed to save scheduled message")
	}
	s.notify()
}
