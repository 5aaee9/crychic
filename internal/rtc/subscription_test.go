// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtc

import (
	"crychic/internal/matrix/calls"
	"crychic/internal/state"
	"github.com/pion/webrtc/v4"
	"github.com/rs/zerolog"
	"testing"
)

func TestLateUnsubscribeAfterAudioReplacement(t *testing.T) {
	e, err := newEngine(48000, 1, make(chan []byte, 1))
	if err != nil {
		t.Fatal(err)
	}
	defer e.enc.Close()
	k := call{eng: e, ctl: NewController(zerolog.Nop())}
	old, next := new(webrtc.TrackRemote), new(webrtc.TrackRemote)
	for _, track := range []*webrtc.TrackRemote{old, next} {
		s, err := newRemoteStream("alice", nil)
		if err != nil {
			t.Fatal(err)
		}
		s.track = track
		k.installAudio(s)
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

func TestVideoFeedCancellation(t *testing.T) {
	k := &call{ctx: t.Context(), ctl: NewController(zerolog.Nop()), members: map[string]calls.CallMember{}}
	register := func(v *videoFeed, add bool) {
		k.video.Lock()
		k.registerVideoLocked(v)
		if add {
			k.addVideoLocked(v)
		}
		k.video.Unlock()
	}

	old := &videoFeed{CallStream: state.CallStream{MemberID: "alice", Kind: state.CallStreamScreen}, track: new(webrtc.TrackRemote)}
	next := &videoFeed{CallStream: state.CallStream{MemberID: "alice", Kind: state.CallStreamScreen}, track: new(webrtc.TrackRemote)}
	register(old, true)
	register(next, true)
	if old.ctx.Err() == nil {
		t.Fatal("replaced video feed was not cancelled")
	}
	if next.ctx.Err() != nil {
		t.Fatal("replacement video feed was cancelled")
	}
	k.trackUnsubscribed(old.track)
	if next.ctx.Err() != nil {
		t.Fatal("late unsubscribe cancelled replacement video feed")
	}

	pending := &videoFeed{CallStream: state.CallStream{Kind: state.CallStreamCamera}, identity: "bob", track: new(webrtc.TrackRemote)}
	register(pending, false)
	k.removeVideo(func(v *videoFeed) bool { return v.MemberID != "" && v.track != nil && k.videoMember(v) == "" })
	if pending.ctx.Err() != nil {
		t.Fatal("pending video feed without member was cancelled")
	}
	if next.ctx.Err() == nil {
		t.Fatal("video feed whose member left was not cancelled")
	}

	k.trackUnsubscribed(pending.track)
	if pending.ctx.Err() == nil {
		t.Fatal("unsubscribed pending video feed was not cancelled")
	}
}
