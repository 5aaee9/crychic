// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"slices"
	"strings"

	"crychic/internal/matrix/calls"
)

// ServerFeature is a Crychic feature a server problem affects.
type ServerFeature uint8

const (
	ServerFeatureCalls ServerFeature = iota + 1
	ServerFeatureSync
)

// ServerFindingCause is why a feature is affected.
type ServerFindingCause uint8

const (
	// CauseNoCallSignaling: /versions advertises no MatrixRTC.
	CauseNoCallSignaling ServerFindingCause = iota + 1
	// CauseNoCallMedia: the transports endpoint names no media service.
	CauseNoCallMedia
	// CauseNoStickyEvents: call memberships need sticky events.
	CauseNoStickyEvents
	// CauseNoDelayedEvents: a device that drops out of a call stays listed
	// until its membership expires.
	CauseNoDelayedEvents
	// CauseNoSlidingSync: sync falls back to the slower full sync.
	CauseNoSlidingSync
)

// ServerFindingSeverity orders findings: an unavailable feature before a
// degraded one.
type ServerFindingSeverity uint8

const (
	ServerFindingUnavailable ServerFindingSeverity = iota + 1
	ServerFindingDegraded
)

// ServerFinding is one likely missing feature or problem on a server.
type ServerFinding struct {
	Feature  ServerFeature
	Severity ServerFindingSeverity
	Cause    ServerFindingCause
	// Endpoint indexes the ServerInfo.Endpoints response the finding rests
	// on, or is -1 when none applies.
	Endpoint int
}

// DiagnoseServer lists what info shows will be missing or unreliable,
// unavailable features first. A part the server did not answer yields no
// finding, since its absence proves nothing.
func DiagnoseServer(info *ServerInfo) []ServerFinding {
	if info == nil {
		return nil
	}
	versionsEP := info.endpointIndex("/versions")
	var out []ServerFinding
	add := func(f ServerFeature, s ServerFindingSeverity, c ServerFindingCause, ep int) {
		out = append(out, ServerFinding{Feature: f, Severity: s, Cause: c, Endpoint: ep})
	}
	if info.Versions != nil {
		rtc := info.RTC.Support
		if rtc.API == calls.RTCUnsupported {
			add(ServerFeatureCalls, ServerFindingUnavailable, CauseNoCallSignaling, versionsEP)
		} else {
			if !info.Remote && info.RTC.MediaChecked && len(info.RTC.Media) == 0 {
				add(ServerFeatureCalls, ServerFindingUnavailable, CauseNoCallMedia, info.endpointIndex("/transports"))
			}
			if slices.Contains(rtc.Missing, calls.RTCFeatureStickyEvents) {
				add(ServerFeatureCalls, ServerFindingUnavailable, CauseNoStickyEvents, versionsEP)
			}
			if !info.Remote && info.Capabilities != nil && !rtc.Delayed.Available() {
				add(ServerFeatureCalls, ServerFindingDegraded, CauseNoDelayedEvents, info.endpointIndex("/capabilities"))
			}
		}
		if !info.Versions.SlidingSync {
			add(ServerFeatureSync, ServerFindingDegraded, CauseNoSlidingSync, versionsEP)
		}
	}
	slices.SortStableFunc(out, func(a, b ServerFinding) int { return int(a.Severity) - int(b.Severity) })
	return out
}

func (info *ServerInfo) endpointIndex(suffix string) int {
	return slices.IndexFunc(info.Endpoints, func(e ServerEndpoint) bool { return strings.HasSuffix(e.Path, suffix) })
}
