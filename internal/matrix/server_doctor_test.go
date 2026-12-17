// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"slices"
	"testing"

	"crychic/internal/msc"
)

func TestDiagnoseServer(t *testing.T) {
	sliding := []string{msc.SlidingSyncFeature.UnstableFlag}
	endpoints := []ServerEndpoint{
		{Path: "/_matrix/client/versions"},
		{Path: "/_matrix/client/v3/capabilities"},
		{Path: "/_matrix/client/unstable/org.matrix.msc4143/rtc/transports"},
	}
	healthyRTC := ServerRTC{
		Support:      RTCSupport{API: RTCStable, Delayed: DelayedEventsSupport{API: DelayedEventsStable}},
		Media:        []string{"wss://sfu"},
		MediaChecked: true,
	}
	type got struct {
		Cause    ServerFindingCause
		Endpoint int
	}
	tests := []struct {
		name string
		info ServerInfo
		conn HomeserverTLSStatus
		want []got
	}{
		{
			name: "healthy",
			info: ServerInfo{Versions: &ServerVersions{UnstableFeatures: sliding}, Capabilities: &ServerCapabilityInfo{}, RTC: healthyRTC, Endpoints: endpoints},
			conn: HomeserverTLSVerified,
		},
		{
			name: "unanswered parts prove nothing",
			info: ServerInfo{},
		},
		{
			name: "no calls and no sliding sync",
			info: ServerInfo{
				Versions:  &ServerVersions{},
				RTC:       ServerRTC{Support: RTCSupport{Missing: []RTCFeature{RTCFeatureMatrixRTC, RTCFeatureStickyEvents}}},
				Endpoints: endpoints,
			},
			want: []got{{CauseNoCallSignaling, 0}, {CauseNoSlidingSync, 0}},
		},
		{
			name: "calls degraded, unavailable first",
			info: ServerInfo{
				Versions:     &ServerVersions{UnstableFeatures: sliding},
				Capabilities: &ServerCapabilityInfo{},
				RTC: ServerRTC{
					Support:      RTCSupport{API: RTCUnstable, Missing: []RTCFeature{RTCFeatureStickyEvents, RTCFeatureDelayedEvents}},
					MediaChecked: true,
				},
				Endpoints: endpoints,
			},
			conn: HomeserverPlainHTTP,
			want: []got{{CauseNoCallMedia, 2}, {CausePlainHTTP, -1}, {CauseNoStickyEvents, 0}, {CauseNoDelayedEvents, 1}},
		},
		{
			name: "legacy media counts as media",
			info: ServerInfo{
				Versions:     &ServerVersions{UnstableFeatures: sliding},
				Capabilities: &ServerCapabilityInfo{},
				RTC:          ServerRTC{Support: healthyRTC.Support, MediaChecked: true, Legacy: []string{"https://jwt"}},
			},
		},
		{
			name: "remote skips account-only checks",
			info: ServerInfo{
				Remote:   true,
				Versions: &ServerVersions{UnstableFeatures: sliding},
				RTC:      ServerRTC{Support: RTCSupport{API: RTCStable, Missing: []RTCFeature{RTCFeatureDelayedEvents}}},
			},
			conn: HomeserverTLSCertificateError,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var gotList []got
			for _, f := range DiagnoseServer(&tt.info, tt.conn) {
				gotList = append(gotList, got{f.Cause, f.Endpoint})
			}
			if !slices.Equal(gotList, tt.want) {
				t.Fatalf("got %v, want %v", gotList, tt.want)
			}
		})
	}
}
