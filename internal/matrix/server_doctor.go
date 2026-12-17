// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"slices"
	"strings"

	"crychic/internal/msc"
)

// ServerFeature is a Crychic feature a server problem affects.
type ServerFeature uint8

const (
	ServerFeatureCalls ServerFeature = iota + 1
	ServerFeatureSync
	ServerFeatureConnection
)

// ServerFindingCause is why a feature is affected.
type ServerFindingCause uint8

const (
	// CauseNoCallSignaling: /versions advertises no MatrixRTC.
	CauseNoCallSignaling ServerFindingCause = iota + 1
	// CauseNoCallMedia: neither the transports endpoint nor discovery names
	// a media service.
	CauseNoCallMedia
	// CauseNoStickyEvents: call memberships go out as plain state, which
	// some other clients do not read.
	CauseNoStickyEvents
	// CauseNoDelayedEvents: a membership is not withdrawn when this device
	// drops off without leaving.
	CauseNoDelayedEvents
	// CauseNoSlidingSync: sync falls back to the slower full sync.
	CauseNoSlidingSync
	CausePlainHTTP
	CauseCertificateError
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
// finding, since its absence proves nothing. conn applies only to the
// account's own server.
func DiagnoseServer(info *ServerInfo, conn HomeserverTLSStatus) []ServerFinding {
	if info == nil {
		return nil
	}
	versionsEP := info.endpointIndex("/versions")
	var out []ServerFinding
	add := func(f ServerFeature, s ServerFindingSeverity, c ServerFindingCause, ep int) {
		out = append(out, ServerFinding{Feature: f, Severity: s, Cause: c, Endpoint: ep})
	}
	if !info.Remote {
		switch conn {
		case HomeserverPlainHTTP:
			add(ServerFeatureConnection, ServerFindingDegraded, CausePlainHTTP, -1)
		case HomeserverTLSCertificateError:
			add(ServerFeatureConnection, ServerFindingUnavailable, CauseCertificateError, -1)
		}
	}
	if info.Versions != nil {
		rtc := info.RTC.Support
		if rtc.API == RTCUnsupported {
			add(ServerFeatureCalls, ServerFindingUnavailable, CauseNoCallSignaling, versionsEP)
		} else {
			if !info.Remote && info.RTC.MediaChecked && len(info.RTC.Media) == 0 && len(info.RTC.Legacy) == 0 {
				add(ServerFeatureCalls, ServerFindingUnavailable, CauseNoCallMedia, info.endpointIndex("/transports"))
			}
			if slices.Contains(rtc.Missing, RTCFeatureStickyEvents) {
				add(ServerFeatureCalls, ServerFindingDegraded, CauseNoStickyEvents, versionsEP)
			}
			if !info.Remote && info.Capabilities != nil && !rtc.Delayed.Available() {
				add(ServerFeatureCalls, ServerFindingDegraded, CauseNoDelayedEvents, info.endpointIndex("/capabilities"))
			}
		}
		if !slices.Contains(info.Versions.UnstableFeatures, msc.SlidingSyncFeature.UnstableFlag) {
			add(ServerFeatureSync, ServerFindingDegraded, CauseNoSlidingSync, versionsEP)
		}
	}
	slices.SortStableFunc(out, func(a, b ServerFinding) int { return int(a.Severity) - int(b.Severity) })
	return out
}

func (info *ServerInfo) endpointIndex(suffix string) int {
	return slices.IndexFunc(info.Endpoints, func(e ServerEndpoint) bool { return strings.HasSuffix(e.Path, suffix) })
}
