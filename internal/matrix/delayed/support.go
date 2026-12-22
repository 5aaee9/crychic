// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package delayed

import (
	"encoding/json/v2"
	"time"

	"maunium.net/go/mautrix"

	"crychic/internal/msc"
)

// API is the dialect of MSC4140 delayed events a homeserver speaks.
type API uint8

const (
	// Unsupported means the homeserver cannot schedule events,
	// or has turned the feature off.
	Unsupported API = iota
	// Legacy is the draft MSC4140 that predates its acceptance:
	// a delay query parameter on the send endpoint, the management action in
	// the request body, and no capability.
	Legacy
	// Unstable is the accepted MSC4140 under its unstable prefix.
	Unstable
	// Stable is the accepted MSC4140 on its stable endpoints.
	Stable
)

// Support is whether, and within which limits, the homeserver
// lets this account schedule events to be sent later.
type Support struct {
	API API
	// MaxDelay is the longest delay the server accepts, or 0 when the
	// server does not say (legacy servers).
	MaxDelay time.Duration
	// MaxScheduled is how many events the account may have scheduled at
	// once, or 0 when the server does not say (legacy servers).
	MaxScheduled int
}

// Available reports whether events can be scheduled at all.
func (d Support) Available() bool {
	return d.API != Unsupported
}

// AllowsDelay reports whether a delay of d is within the server's limit.
func (d Support) AllowsDelay(delay time.Duration) bool {
	if !d.Available() || delay <= 0 {
		return false
	}
	return d.MaxDelay == 0 || delay <= d.MaxDelay
}

type capabilityLimits struct {
	MaxDelayMS   *int64 `json:"max_delay_ms"`
	MaxScheduled *int64 `json:"max_scheduled"`
}

// ParseSupport picks the MSC4140 dialect from the capability
// (stable name first) and the /versions flags. Per MSC4140 an absent
// capability, or a zero or missing limit, means the feature is off; only a
// server that advertises the bare unstable flag without any capability is
// taken to speak the pre-acceptance draft.
func ParseSupport(custom map[string]any, versions *mautrix.RespVersions) Support {
	api := Stable
	raw, ok := custom[msc.DelayedEventsCapability.Stable]
	if !ok {
		raw, ok = custom[msc.DelayedEventsCapability.Unstable]
		if !versions.Supports(msc.DelayedEventsStableFeature) {
			api = Unstable
		}
	}
	if !ok {
		if versions.Supports(msc.DelayedEventsFeature) && !versions.Supports(msc.DelayedEventsStableFeature) {
			return Support{API: Legacy}
		}
		return Support{}
	}
	var limits capabilityLimits
	data, err := json.Marshal(raw)
	if err != nil || json.Unmarshal(data, &limits) != nil {
		return Support{}
	}
	if limits.MaxDelayMS == nil || limits.MaxScheduled == nil || *limits.MaxDelayMS <= 0 || *limits.MaxScheduled <= 0 {
		return Support{}
	}
	return Support{
		API:          api,
		MaxDelay:     time.Duration(*limits.MaxDelayMS) * time.Millisecond,
		MaxScheduled: int(*limits.MaxScheduled),
	}
}
