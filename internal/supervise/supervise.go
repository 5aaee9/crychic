// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package supervise keeps long-lived background loops running: a loop that
// panics is logged with its stack and started again after a backoff, instead
// of taking the whole app down.
package supervise

import (
	"context"
	"fmt"
	"runtime/debug"
	"time"

	"github.com/rs/zerolog"

	"crychic/internal/backoff"
)

// healthyAfter is how long a loop must run before a panic counts as a new
// failure rather than one more in a row.
const healthyAfter = 5 * time.Minute

// Loop runs fn until ctx ends or fn returns. When fn panics, Loop logs the
// panic as name and runs fn again after policy's delay, which grows while
// the panics come quickly one after another.
func Loop(ctx context.Context, name string, policy backoff.Policy, fn func(context.Context)) {
	log := zerolog.Ctx(ctx).With().Str("loop", name).Logger()
	failures := 0
	for {
		started := time.Now()
		panicked := runOnce(ctx, &log, fn)
		if !panicked || ctx.Err() != nil {
			return
		}
		if time.Since(started) > healthyAfter {
			failures = 0
		}
		delay := policy.Delay(failures)
		failures++
		log.Warn().Dur("restart_in", delay).Msg("Restarting background loop after a panic")
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
	}
}

func runOnce(ctx context.Context, log *zerolog.Logger, fn func(context.Context)) (panicked bool) {
	defer func() {
		if r := recover(); r != nil {
			panicked = true
			log.Error().
				Str("panic", fmt.Sprint(r)).
				Str("stack", string(debug.Stack())).
				Msg("Background loop panicked")
		}
	}()
	fn(ctx)
	return false
}
