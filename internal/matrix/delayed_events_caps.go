// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"encoding/json/v2"
	"time"

	"maunium.net/go/mautrix"

	"crychic/internal/msc"
)

// DelayedEventsAPI is the dialect of MSC4140 delayed events a homeserver speaks.
type DelayedEventsAPI uint8

const (
	// DelayedEventsUnsupported means the homeserver cannot schedule events,
	// or has turned the feature off.
	DelayedEventsUnsupported DelayedEventsAPI = iota
	// DelayedEventsLegacy is the draft MSC4140 that predates its acceptance:
	// a delay query parameter on the send endpoint, the management action in
	// the request body, and no capability.
	DelayedEventsLegacy
	// DelayedEventsUnstable is the accepted MSC4140 under its unstable prefix.
	DelayedEventsUnstable
	// DelayedEventsStable is the accepted MSC4140 on its stable endpoints.
	DelayedEventsStable
)

// DelayedEventsSupport is whether, and within which limits, the homeserver
// lets this account schedule events to be sent later.
type DelayedEventsSupport struct {
	API DelayedEventsAPI
	// MaxDelay is the longest delay the server accepts, or 0 when the
	// server does not say (legacy servers).
	MaxDelay time.Duration
	// MaxScheduled is how many events the account may have scheduled at
	// once, or 0 when the server does not say (legacy servers).
	MaxScheduled int
}

// Available reports whether events can be scheduled at all.
func (d DelayedEventsSupport) Available() bool {
	return d.API != DelayedEventsUnsupported
}

// AllowsDelay reports whether a delay of d is within the server's limit.
func (d DelayedEventsSupport) AllowsDelay(delay time.Duration) bool {
	if !d.Available() || delay <= 0 {
		return false
	}
	return d.MaxDelay == 0 || delay <= d.MaxDelay
}

type delayedEventsLimits struct {
	MaxDelayMS   *int64 `json:"max_delay_ms"`
	MaxScheduled *int64 `json:"max_scheduled"`
}

// parseDelayedEventsSupport picks the MSC4140 dialect from the capability
// (stable name first) and the /versions flags. Per MSC4140 an absent
// capability, or a zero or missing limit, means the feature is off; only a
// server that advertises the bare unstable flag without any capability is
// taken to speak the pre-acceptance draft.
func parseDelayedEventsSupport(custom map[string]any, versions *mautrix.RespVersions) DelayedEventsSupport {
	api := DelayedEventsStable
	raw, ok := custom[msc.DelayedEventsCapability.Stable]
	if !ok {
		raw, ok = custom[msc.DelayedEventsCapability.Unstable]
		if !versions.Supports(msc.DelayedEventsStableFeature) {
			api = DelayedEventsUnstable
		}
	}
	if !ok {
		if versions.Supports(msc.DelayedEventsFeature) && !versions.Supports(msc.DelayedEventsStableFeature) {
			return DelayedEventsSupport{API: DelayedEventsLegacy}
		}
		return DelayedEventsSupport{}
	}
	var limits delayedEventsLimits
	data, err := json.Marshal(raw)
	if err != nil || json.Unmarshal(data, &limits) != nil {
		return DelayedEventsSupport{}
	}
	if limits.MaxDelayMS == nil || limits.MaxScheduled == nil || *limits.MaxDelayMS <= 0 || *limits.MaxScheduled <= 0 {
		return DelayedEventsSupport{}
	}
	return DelayedEventsSupport{
		API:          api,
		MaxDelay:     time.Duration(*limits.MaxDelayMS) * time.Millisecond,
		MaxScheduled: int(*limits.MaxScheduled),
	}
}
