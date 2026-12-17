// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/rtc"
	"crychic/internal/state"
)

func sampleSFUCallStats() rtc.CallStats {
	return rtc.CallStats{
		Active:    true,
		SampledAt: time.Now(),
		Network: rtc.CallNetworkStats{
			HasRTT:           true,
			RTTMs:            32,
			AvgRTTMs:         35,
			MaxRTTMs:         54,
			HasJitter:        true,
			JitterMs:         4,
			HasRxLoss:        true,
			RxLossPct:        0.5,
			HasTxLoss:        true,
			TxLossPct:        0.2,
			RxBitrateBps:     42_000,
			TxBitrateBps:     36_000,
			RxBytes:          1_500_000,
			TxBytes:          1_100_000,
			RTTHistoryMs:     []float64{28, 30, 32, 35, 32},
			RxBitrateHistory: []float64{40_000, 41_000, 42_000},
			TxBitrateHistory: []float64{34_000, 35_000, 36_000},
			RxLossHistoryPct: []float64{0, 0.2, 0.5},
			TxLossHistoryPct: []float64{0, 0.1, 0.2},
		},
		Connection: rtc.CallConnectionStats{
			Topology:        rtc.CallTopologySFU,
			Signaling:       rtc.CallSignalingSticky,
			Encryption:      rtc.CallEncryptionE2EE,
			LocalKeyIndex:   2,
			ProxyActive:     true,
			Protocol:        rtc.TransportProtocolUDP,
			LocalCandidate:  rtc.ICECandidateServerReflexive,
			RemoteCandidate: rtc.ICECandidateHost,
			DTLSCipher:      "TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256",
			SRTPCipher:      "SRTP_AEAD_AES_128_GCM",
			SFUs: []rtc.SFUConnStats{
				{
					Host:            "sfu.example.org",
					Region:          "us-west",
					Publishing:      true,
					State:           rtc.PeerTransportConnected,
					HasRTT:          true,
					RTTMs:           32,
					Protocol:        rtc.TransportProtocolUDP,
					LocalCandidate:  rtc.ICECandidateServerReflexive,
					RemoteCandidate: rtc.ICECandidateHost,
					RemoteStreams:   1,
				},
			},
		},
		Audio: rtc.CallAudioStats{
			Backend:            "linux-pulse-raw",
			SampleRate:         48000,
			Channels:           1,
			FrameMs:            20,
			Codec:              "Opus",
			TargetBitrateBps:   32000,
			FECEnabled:         true,
			DTXEnabled:         true,
			EchoCancellation:   true,
			NoiseSuppression:   true,
			AutoGainControl:    false,
			InputDevice:        "USB Mic",
			OutputDevice:       "Studio Headphones",
			LatencyMs:          18,
			CaptureFrames:      500,
			RenderFrames:       500,
			CaptureDrops:       2,
			RenderUnderruns:    1,
			FECRecoveredFrames: 3,
			PLCConcealedFrames: 1,
			JitterResets:       0,
		},
		Peers: []rtc.CallPeerStreamStats{
			{
				MemberID:        "a1",
				UserID:          "@a:example.org",
				Identity:        "@a:example.org:DEV1",
				SFUHost:         "sfu.example.org",
				State:           rtc.PeerTransportConnected,
				Protocol:        rtc.TransportProtocolUDP,
				LocalCandidate:  rtc.ICECandidateServerReflexive,
				RemoteCandidate: rtc.ICECandidateHost,
				RxBitrateBps:    42_000,
				HasLoss:         true,
				RxLossPct:       0.5,
				HasJitter:       true,
				JitterMs:        4,
				HasRTT:          true,
				RTTMs:           32,
				JitterBufferMs:  60,
				PacketsReceived: 250,
				FECRecovered:    3,
				PLCConcealed:    1,
				Encrypted:       true,
				HasKey:          true,
				KeyIndex:        4,
				DecryptOK:       true,
			},
		},
	}
}

func TestCallStatsPopoverStageAndDock(t *testing.T) {
	a, app := newCallTestApp(t, func(s *state.Store) {
		s.Calls["!call:example.org"] = state.RoomCall{
			Slot: state.CallSlotOpen,
			Participants: []state.CallParticipant{
				{UserID: "@me:example.org", MemberID: "me1", Name: "Me", Own: true, JoinedAt: time.Now()},
				{UserID: "@a:example.org", MemberID: "a1", Name: "Alice", JoinedAt: time.Now()},
			},
		}
	})
	a.callStatsOverride = sampleSFUCallStats

	app.Post(func() {
		a.activeCall.Set(state.ActiveCall{
			RoomID:           "!call:example.org",
			RoomName:         "Standup",
			LocalMemberID:    "me1",
			Phase:            state.CallConnected,
			StartedAt:        time.Now(),
			Quality:          state.CallQualityGood,
			EchoCancellation: true,
			Capabilities:     state.CallCapabilities{Audio: true},
		})
	})
	app.Settle()

	// Signal button is permanently mounted even when call quality is Good.
	if !app.Exists("id:call-stage-stats") {
		t.Fatal("call stage header lacks permanent call-stage-stats button")
	}

	app.Press("id:call-stage-stats")
	app.Settle()
	for _, sel := range []string{
		"id:call-stats-popover",
		"text:Good connection",
		"text:Call server · UDP · End-to-end encrypted",
		"text:32 ms",
		"text:Jitter 4 ms",
		"text:↓ 42 kbps  ↑ 36 kbps",
		"text:↓ 0.5%  ↑ 0.2%",
		"text:sfu.example.org (us-west)",
		"text:NAT -> Direct · UDP · Via proxy",
		"text:48 kHz · Opus",
		"text:AEC / NS · 2 drops · 1 underrun",
	} {
		if !app.Exists(sel) {
			t.Fatalf("call stats popover missing %s", sel)
		}
	}

	// Collapsing stage exposes sidebar dock stats trigger independently from open-room click.
	app.Press("id:call-stage-collapse")
	app.Settle()
	if !app.Exists("id:call-dock-stats") {
		t.Fatal("collapsed call dock lacks call-dock-stats trigger")
	}
	app.Press("id:call-dock-stats")
	app.Settle()
	if !app.Exists("id:call-stats-popover") || !app.Exists("text:sfu.example.org (us-west)") {
		t.Fatal("dock stats trigger did not open live stats popover")
	}
}

func TestCallStatsPopoverCompactAndRelayedMesh(t *testing.T) {
	rid := id.RoomID("!call:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account = state.AccountState{Initialized: true, LoggedIn: true, Verified: true, UserID: "@me:example.org"}
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Standup"}
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	a.callStatsOverride = func() rtc.CallStats {
		return rtc.CallStats{
			Active: true,
			Network: rtc.CallNetworkStats{
				HasRTT: true,
				RTTMs:  48,
			},
			Connection: rtc.CallConnectionStats{
				Topology:        rtc.CallTopologyFullMesh,
				Signaling:       rtc.CallSignalingSticky,
				Encryption:      rtc.CallEncryptionDTLS,
				LocalKeyIndex:   -1,
				RelayOnly:       true,
				Protocol:        rtc.TransportProtocolUDP,
				LocalCandidate:  rtc.ICECandidateRelay,
				RemoteCandidate: rtc.ICECandidateRelay,
			},
			Audio: rtc.CallAudioStats{
				SampleRate: 48000,
				Channels:   1,
				FrameMs:    20,
				Codec:      "Opus",
			},
		}
	}

	app := nsgotest.Start(t, a.Root, nsgotest.Size(500, 700), nsgotest.Environment(core.Environment{Locale: "en-US", OS: core.OSLinux}))
	app.Post(func() {
		a.selectRoom(rid)
		a.activeCall.Set(state.ActiveCall{
			RoomID:     rid,
			RoomName:   "Standup",
			Phase:      state.CallConnected,
			StartedAt:  time.Now(),
			DirectCall: state.DirectCallRelayed,
		})
	})
	app.Settle()

	app.Press("id:call-stage-collapse")
	app.Settle()
	if !app.Exists("id:call-compact-stats") {
		t.Fatal("compact call strip lacks call-compact-stats button")
	}
	app.Press("id:call-compact-stats")
	app.Settle()
	for _, sel := range []string{
		"text:Peer-to-peer (Relayed) · UDP · Encrypted transport",
		"text:48 ms",
		"text:Relay · UDP",
	} {
		if !app.Exists(sel) {
			t.Fatalf("compact relayed mesh popover missing %s", sel)
		}
	}
}

func TestCallStatsPopoverFailedHidesNetworkMetrics(t *testing.T) {
	a, app := newCallTestApp(t, nil)
	app.Post(func() {
		a.activeCall.Set(state.ActiveCall{
			RoomID:   "!call:example.org",
			RoomName: "Standup",
			Phase:    state.CallFailed,
			Failure:  state.CallFailureNoSFU,
		})
	})
	app.Settle()

	app.Press("id:call-dock-stats")
	app.Settle()
	want := locales.In("en").CallFailedNoSFU()
	if !app.Exists("id:call-stats-popover") || !app.Exists("text:"+want) {
		t.Fatalf("failed stats popover missing %q", want)
	}
	if app.Exists("text:Bitrate") {
		t.Fatal("failed stats popover should hide stale network metrics")
	}
}
