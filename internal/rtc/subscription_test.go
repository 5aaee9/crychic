// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtc

import (
	"github.com/pion/webrtc/v4"
	"testing"
)

func TestLateUnsubscribeAfterAudioReplacement(t *testing.T) {
	e, err := newEngine(48000, 1, make(chan []byte, 1))
	if err != nil {
		t.Fatal(err)
	}
	k := call{eng: e}
	old, next := new(webrtc.TrackRemote), new(webrtc.TrackRemote)
	for _, track := range []*webrtc.TrackRemote{old, next} {
		k.installAudio(&remoteStream{identity: "alice", track: track})
	}
	k.trackUnsubscribed(old)
	k.trackUnsubscribed(new(webrtc.TrackRemote))
	if got := *e.streams.Load(); len(got) != 1 || got[0].track != next {
		t.Fatal("unrelated cancellation removed the current microphone")
	}
	k.trackUnsubscribed(next)
	if len(*e.streams.Load()) != 0 {
		t.Fatal("stale microphone")
	}
}
