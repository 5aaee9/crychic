// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package hicli

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/rs/zerolog"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
)

const (
	slidingPresenceInterval = 25 * time.Second
	slidingPresenceTimeout  = 10 * time.Second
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
				if IsPresenceUnsupportedError(err) {
					h.MarkPresenceUnsupported()
				}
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
		if IsPresenceUnsupportedError(err) {
			h.MarkPresenceUnsupported()
		}
		return "", "", err
	}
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

// startSlidingPresenceKeepalive keeps the user's presence alive while sliding
// sync is running, because Synapse's sliding sync endpoint does not feed the
// 30s sync-online timeout.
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
		var lastFailed bool
		runOnce := func() {
			desired, err := h.keepalivePresenceOnce(keepCtx)
			if err == nil {
				lastFailed = false
				return
			}
			if keepCtx.Err() != nil || errors.Is(err, context.Canceled) {
				return
			}
			ev := zerolog.Ctx(keepCtx).Debug()
			if !lastFailed && !IsPresenceUnsupportedError(err) {
				ev = zerolog.Ctx(keepCtx).Warn()
			}
			lastFailed = true
			ev.Err(err).Str("presence", string(desired)).Msg("Failed to keep alive presence")
		}
		runOnce()
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			if h.PresenceUnsupported() {
				return
			}
			select {
			case <-keepCtx.Done():
				return
			case <-ticker.C:
			}
			runOnce()
		}
	}()
	return func() {
		cancel()
		<-done
	}
}

func (h *HiClient) keepalivePresenceOnce(ctx context.Context) (event.Presence, error) {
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
	pubCtx, cancel := context.WithTimeout(mautrix.WithMaxRetries(ctx, 0), slidingPresenceTimeout)
	defer cancel()
	_, _, err := h.PublishPresence(pubCtx, desired, nil)
	return desired, err
}
