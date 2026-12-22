// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"slices"
	"testing"

	"crychic/internal/matrix/calls"
	"crychic/internal/matrix/delayed"
)

func TestDiagnoseServer(t *testing.T) {
	t.Parallel()
	endpoints := []ServerEndpoint{
		{Path: "/_matrix/client/versions"},
		{Path: "/_matrix/client/v3/capabilities"},
		{Path: "/_matrix/client/unstable/org.matrix.msc4143/rtc/transports"},
	}
	healthyRTC := ServerRTC{
		Support:      calls.RTCSupport{API: calls.RTCStable, Delayed: delayed.Support{API: delayed.Stable}},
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
		want []got
	}{
		{
			name: "healthy",
			info: ServerInfo{Versions: &ServerVersions{SlidingSync: true}, Capabilities: &ServerCapabilityInfo{}, RTC: healthyRTC, Endpoints: endpoints},
		},
		{
			name: "unanswered parts prove nothing",
			info: ServerInfo{},
		},
		{
			name: "no calls and no sliding sync",
			info: ServerInfo{
				Versions:  &ServerVersions{},
				RTC:       ServerRTC{Support: calls.RTCSupport{Missing: []calls.RTCFeature{calls.RTCFeatureMatrixRTC, calls.RTCFeatureStickyEvents}}},
				Endpoints: endpoints,
			},
			want: []got{{CauseNoCallSignaling, 0}, {CauseNoSlidingSync, 0}},
		},
		{
			name: "every missing call feature is unavailable",
			info: ServerInfo{
				Versions:     &ServerVersions{SlidingSync: true},
				Capabilities: &ServerCapabilityInfo{},
				RTC: ServerRTC{
					Support:      calls.RTCSupport{API: calls.RTCUnstable, Missing: []calls.RTCFeature{calls.RTCFeatureStickyEvents, calls.RTCFeatureDelayedEvents}},
					MediaChecked: true,
				},
				Endpoints: endpoints,
			},
			want: []got{{CauseNoCallMedia, 2}, {CauseNoStickyEvents, 0}, {CauseNoDelayedEvents, 1}},
		},
		{
			name: "remote skips account-only checks",
			info: ServerInfo{
				Remote:   true,
				Versions: &ServerVersions{SlidingSync: true},
				RTC:      ServerRTC{Support: calls.RTCSupport{API: calls.RTCStable, Missing: []calls.RTCFeature{calls.RTCFeatureDelayedEvents}}},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var gotList []got
			for _, f := range DiagnoseServer(&tt.info) {
				gotList = append(gotList, got{f.Cause, f.Endpoint})
			}
			if !slices.Equal(gotList, tt.want) {
				t.Fatalf("got %v, want %v", gotList, tt.want)
			}
		})
	}
}
