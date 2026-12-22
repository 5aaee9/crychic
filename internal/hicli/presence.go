// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package hicli

import (
	"context"
	// Dependency error payloads may contain v1 json.Number values.
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/rs/zerolog"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
)

const (
	slidingPresenceInterval = 25 * time.Second
	slidingPresenceTimeout  = 10 * time.Second
	// presenceReportGap keeps reports apart, because Synapse takes one
	// set_presence per user every 10s and silently ignores the rest.
	// compat(synapse)
	presenceReportGap         = 11 * time.Second
	presenceRateLimitFallback = 10 * time.Second
	presenceRateLimitMaxDelay = 5 * time.Minute
)

// presenceStatusRequest is the PUT /presence/{userId}/status body. Unlike
// mautrix.ReqPresence it always sends status_msg, because homeservers clear the
// status message when the field is missing.
type presenceStatusRequest struct {
	Presence  event.Presence `json:"presence"`
	StatusMsg string         `json:"status_msg"`
}

// IsPresenceUnsupportedError reports whether err means the homeserver does not
// expose the presence endpoint at all, as opposed to a per-user 404 M_NOT_FOUND
// or 403 M_FORBIDDEN.
func IsPresenceUnsupportedError(err error) bool {
	if errors.Is(err, mautrix.MUnrecognized) {
		return true
	}
	var httpErr mautrix.HTTPError
	if !errors.As(err, &httpErr) || httpErr.Response == nil {
		return false
	}
	switch httpErr.Response.StatusCode {
	case http.StatusMethodNotAllowed, http.StatusNotImplemented:
		return true
	case http.StatusNotFound:
		return httpErr.RespError == nil
	default:
		return false
	}
}

// PresenceRateLimitDelay reports whether err is a rate-limit rejection (HTTP
// 429 / M_LIMIT_EXCEEDED) and returns how long callers should wait before the
// next presence write.
func PresenceRateLimitDelay(err error) (time.Duration, bool) {
	var httpErr mautrix.HTTPError
	hasHTTP := errors.As(err, &httpErr)
	if !errors.Is(err, mautrix.MLimitExceeded) &&
		(!hasHTTP || httpErr.Response == nil || httpErr.Response.StatusCode != http.StatusTooManyRequests) {
		return 0, false
	}
	if hasHTTP && httpErr.RespError != nil {
		if d, ok := retryAfterMS(httpErr.RespError.ExtraData["retry_after_ms"]); ok {
			return min(d, presenceRateLimitMaxDelay), true
		}
	}
	if hasHTTP && httpErr.Response != nil {
		v := strings.TrimSpace(httpErr.Response.Header.Get("Retry-After"))
		if secs, err := strconv.Atoi(v); err == nil && secs > 0 {
			return min(time.Duration(secs)*time.Second, presenceRateLimitMaxDelay), true
		}
		if t, err := http.ParseTime(v); err == nil {
			if d := time.Until(t); d > 0 {
				return min(d, presenceRateLimitMaxDelay), true
			}
		}
	}
	return presenceRateLimitFallback, true
}

func retryAfterMS(v any) (time.Duration, bool) {
	var ms float64
	switch n := v.(type) {
	case float64:
		ms = n
	case int:
		ms = float64(n)
	case int64:
		ms = float64(n)
	case json.Number:
		ms, _ = n.Float64()
	}
	if ms > 0 {
		return time.Duration(ms) * time.Millisecond, true
	}
	return 0, false
}

// PresenceRetryAfter returns the remaining rate-limit cooldown for presence
// writes, or 0 when no cooldown is active.
func (h *HiClient) PresenceRetryAfter() time.Duration {
	if h == nil {
		return 0
	}
	h.presenceStateMu.Lock()
	until := h.presenceRetryAfter
	h.presenceStateMu.Unlock()
	return max(time.Until(until), 0)
}

func (h *HiClient) recordPresenceError(err error) {
	if IsPresenceUnsupportedError(err) {
		h.MarkPresenceUnsupported()
		return
	}
	h.recordPresenceRateLimit(err)
}

func (h *HiClient) recordPresenceRateLimit(err error) {
	if delay, ok := PresenceRateLimitDelay(err); ok {
		until := time.Now().Add(delay)
		h.presenceStateMu.Lock()
		if until.After(h.presenceRetryAfter) {
			h.presenceRetryAfter = until
		}
		h.presenceStateMu.Unlock()
	}
}

func (h *HiClient) slidingKeepaliveWait(interval time.Duration) time.Duration {
	h.presenceStateMu.Lock()
	lastSent, retryAfter := h.presenceLastSent, h.presenceRetryAfter
	h.presenceStateMu.Unlock()

	var due time.Time
	if !lastSent.IsZero() {
		due = lastSent.Add(interval)
	}
	if retryAfter.After(due) {
		due = retryAfter
	}
	return max(time.Until(due), 0)
}

// PresenceUnsupported reports whether the homeserver has indicated it does not
// support the presence endpoint.
func (h *HiClient) PresenceUnsupported() bool {
	return h.presenceUnsupported.Load()
}

// MarkPresenceUnsupported records that the homeserver does not support presence.
func (h *HiClient) MarkPresenceUnsupported() {
	h.presenceUnsupported.Store(true)
}

// UsesSlidingSync reports whether this client uses MSC4186 sliding sync.
func (h *HiClient) UsesSlidingSync() bool {
	return h != nil && h.Client != nil && h.Client.SpecVersions != nil && h.useSlidingSync()
}

// PublishPresence sends presence (or DesiredPresence when empty) together with
// statusMsg (preserving the homeserver's current status_msg when nil).
func (h *HiClient) PublishPresence(ctx context.Context, presence event.Presence, statusMsg *string) (event.Presence, string, error) {
	if h == nil || h.Client == nil || !h.IsLoggedIn() {
		return "", "", errors.New("client not logged in")
	}
	cli := h.Client
	h.presenceWriteMu.Lock()
	defer h.presenceWriteMu.Unlock()
	if statusMsg == nil {
		cur, err := cli.GetOwnPresence(ctx)
		if err != nil {
			if errors.Is(err, mautrix.MNotFound) {
				empty := ""
				statusMsg = &empty
			} else {
				h.recordPresenceError(err)
				return "", "", err
			}
		} else {
			statusMsg = &cur.StatusMsg
		}
	}
	if presence == "" && h.SyncHooks.DesiredPresence != nil {
		presence = h.SyncHooks.DesiredPresence()
	}
	if presence == "" {
		presence = cli.SyncPresence
	}
	req := presenceStatusRequest{Presence: presence, StatusMsg: *statusMsg}
	u := cli.BuildClientURL("v3", "presence", cli.UserID, "status")
	if _, err := cli.MakeRequest(ctx, http.MethodPut, u, req, nil); err != nil {
		h.recordPresenceError(err)
		return "", "", err
	}
	h.presenceSent(req.Presence)
	if h.SyncHooks.Presence != nil {
		h.SyncHooks.Presence([]*event.Event{{
			Sender: cli.UserID,
			Type:   event.EphemeralEventPresence,
			Content: event.Content{
				Parsed: &event.PresenceEventContent{
					Presence:      req.Presence,
					StatusMessage: req.StatusMsg,
				},
			},
		}})
	}
	return req.Presence, req.StatusMsg, nil
}

func (h *HiClient) presenceSent(presence event.Presence) {
	h.presenceStateMu.Lock()
	h.presenceLastSent = time.Now()
	h.presenceRetryAfter = time.Time{}
	h.presenceStateMu.Unlock()
	if h.SyncHooks.PresencePublished != nil {
		h.SyncHooks.PresencePublished(presence)
	}
}

// PresenceChanged makes the sliding sync keepalive report the desired presence
// soon instead of at its next tick. /v3/sync carries it on its own.
func (h *HiClient) PresenceChanged() {
	select {
	case h.presenceWake <- struct{}{}:
	default:
	}
}

// startSlidingPresenceKeepalive keeps the user's presence alive while sliding
// sync is running, because Synapse's sliding sync endpoint does not feed the
// 30s sync-online timeout.
// compat(synapse)
func (h *HiClient) startSlidingPresenceKeepalive(ctx context.Context) func() {
	if h.PresenceUnsupported() {
		return func() {}
	}
	interval := h.SlidingPresenceInterval
	if interval <= 0 {
		interval = slidingPresenceInterval
	}
	keepCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		var (
			lastFailed      bool
			rateLimitStreak int
			changed         bool
		)
		runOnce := func() time.Duration {
			gap := interval
			if changed {
				gap = min(interval, presenceReportGap)
			}
			if wait := h.slidingKeepaliveWait(gap); wait > 0 {
				return wait
			}
			desired, err := h.keepalivePresenceOnce(keepCtx)
			if err == nil {
				changed = false
				lastFailed = false
				rateLimitStreak = 0
				if wait := h.slidingKeepaliveWait(interval); wait > 0 {
					return wait
				}
				return interval
			}
			if keepCtx.Err() != nil || errors.Is(err, context.Canceled) {
				return 0
			}
			if retryAfter, limited := PresenceRateLimitDelay(err); limited {
				rateLimitStreak++
				zerolog.Ctx(keepCtx).Debug().Err(err).Str("presence", string(desired)).Dur("retry_after", retryAfter).Msg("Presence keepalive rate limited")
				wait := max(h.PresenceRetryAfter(), retryAfter)
				if rateLimitStreak > 1 {
					wait = max(wait, min(interval, (interval/4)<<min(rateLimitStreak-2, 2)))
				}
				return wait
			}
			rateLimitStreak = 0
			ev := zerolog.Ctx(keepCtx).Debug()
			if !lastFailed {
				ev = zerolog.Ctx(keepCtx).Warn()
			}
			lastFailed = true
			ev.Err(err).Str("presence", string(desired)).Msg("Failed to keep alive presence")
			return interval
		}

		timer := time.NewTimer(0)
		defer timer.Stop()
		for {
			select {
			case <-keepCtx.Done():
				return
			case <-h.presenceWake:
				changed = true
			case <-timer.C:
			}
			wait := runOnce()
			if h.PresenceUnsupported() || keepCtx.Err() != nil {
				return
			}
			timer.Reset(max(wait, time.Millisecond))
		}
	}()
	return func() {
		cancel()
		<-done
	}
}

// keepalivePresenceOnce reports the desired presence through /v3/sync, which
// leaves the status message alone. It sends no since token, because the
// homeserver deletes the to-device events before one, and it drops the
// response: sliding sync still has to deliver those events.
func (h *HiClient) keepalivePresenceOnce(ctx context.Context) (event.Presence, error) {
	h.presenceWriteMu.Lock()
	defer h.presenceWriteMu.Unlock()
	if ctx.Err() != nil || h.PresenceUnsupported() || h.slidingFailing.Load() || !h.IsLoggedIn() {
		return "", nil
	}
	desired := h.Client.SyncPresence
	if h.SyncHooks.DesiredPresence != nil {
		desired = h.SyncHooks.DesiredPresence()
	}
	if desired == "" || desired == event.PresenceOffline {
		return desired, nil
	}
	reqCtx, cancel := context.WithTimeout(ctx, slidingPresenceTimeout)
	defer cancel()
	if _, err := h.Client.FullSyncRequest(reqCtx, mautrix.ReqSync{
		FilterID:    toDevicePollFilter,
		SetPresence: desired,
	}); err != nil {
		h.recordPresenceRateLimit(err)
		return desired, err
	}
	h.presenceSent(desired)
	return desired, nil
}
