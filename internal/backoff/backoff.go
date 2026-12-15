// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package backoff holds the retry delays shared by Crychic's recovery loops,
// so a loop names how patient it is instead of carrying its own numbers.
package backoff

import (
	"math/rand/v2"
	"time"
)

// Policy is an exponential backoff: the first retry waits Min, each later
// one waits twice as long up to Max, and every wait is spread by Jitter
// (a fraction, 0.2 meaning a fifth either way) so clients that failed
// together do not retry together.
type Policy struct {
	Min    time.Duration
	Max    time.Duration
	Jitter float64
}

var (
	// Interactive suits work a person is waiting on, such as a reconnect
	// right after the network comes back.
	Interactive = Policy{Min: 250 * time.Millisecond, Max: 5 * time.Second, Jitter: 0.2}
	// Background suits loops that keep the client current, such as sync.
	Background = Policy{Min: time.Second, Max: 30 * time.Second, Jitter: 0.2}
	// Slow suits optional work that can wait for the server or network to
	// recover, such as key requests or media that failed to load.
	Slow = Policy{Min: time.Minute, Max: 15 * time.Minute, Jitter: 0.2}
)

// Delay returns the wait before retry number attempt, counted from zero.
func (p Policy) Delay(attempt int) time.Duration {
	return p.delay(attempt, rand.Float64())
}

// delay is Delay with the random draw r in [0, 1) passed in, for tests.
func (p Policy) delay(attempt int, r float64) time.Duration {
	d := p.Max
	if attempt < 0 {
		attempt = 0
	}
	if attempt < 62 && p.Min<<attempt > 0 && p.Min<<attempt < p.Max {
		d = p.Min << attempt
	}
	if p.Jitter > 0 {
		d = time.Duration(float64(d) * (1 - p.Jitter + 2*p.Jitter*r))
	}
	return d
}
