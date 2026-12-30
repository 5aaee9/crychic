// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtc

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/audio/voice"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/rs/zerolog"
	"maunium.net/go/mautrix/id"

	"crychic/internal/matrix"
	"crychic/internal/matrix/calls"
	"crychic/internal/state"
)

func TestOpenVoiceDoesNotDeadlock(t *testing.T) {
	if _, err := openVoice(t.Context(), nil, voice.Config{}); !errors.Is(err, voice.ErrClosed) {
		t.Fatalf("nil scope: got %v, want %v", err, voice.ErrClosed)
	}

	var show *core.Signal[bool]
	var childCx *core.Scope
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		show = core.NewSignal(cx, true)
		return core.Show{
			When: show.Get,
			Then: func(sub *core.Scope) core.Node {
				childCx = sub
				return core.View{}
			},
		}
	})
	app.Settle()
	if childCx == nil {
		t.Fatal("child scope not created")
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := openVoice(ctx, childCx, voice.Config{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled ctx: got %v, want %v", err, context.Canceled)
	}

	app.Post(func() { show.Set(false) })
	app.Settle()
	if !childCx.Disposed() {
		t.Fatal("child scope not disposed")
	}

	done := make(chan error, 1)
	go func() {
		_, err := openVoice(t.Context(), childCx, voice.Config{})
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, voice.ErrClosed) {
			t.Fatalf("disposed scope: got %v, want %v", err, voice.ErrClosed)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("openVoice deadlocked on disposed scope")
	}
}

func TestRetainStreamPreservesKeyRingAcrossSync(t *testing.T) {
	k := &call{
		rings:       map[string]*keyRing{},
		streamCount: map[string]int{},
		members:     map[string]calls.CallMember{},
	}
	const peerID = "peer-identity"
	r := k.retainStream(peerID, true)
	if r == nil {
		t.Fatal("expected keyRing")
	}

	// Simulate sync() running before peerID is present in k.members.
	k.mu.Lock()
	k.pruneRingsLocked(map[string]calls.CallMember{})
	k.mu.Unlock()

	if got := k.ring(peerID); got != r {
		t.Fatal("keyRing was replaced while remote stream was still active")
	}
	if err := k.ring(peerID).set(0, newMediaKey(32)); err != nil {
		t.Fatal(err)
	}
	if !r.hasKey(0) || !r.hasAny() {
		t.Fatal("pinned keyRing did not receive later key update")
	}

	// Once the track ends and peerID is not a member, the ring is reclaimed.
	k.releaseStream(peerID)
	k.mu.Lock()
	_, kept := k.rings[peerID]
	k.mu.Unlock()
	if kept {
		t.Fatal("released non-member keyRing was not cleaned up")
	}
}

func TestShareKeyRetriesUntilDelivered(t *testing.T) {
	saved := keyRetryBackoff
	keyRetryBackoff = []time.Duration{time.Millisecond}
	t.Cleanup(func() { keyRetryBackoff = saved })

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	attempts := 0
	k := &call{ctl: &Controller{log: zerolog.Nop()}, ctx: ctx, cancel: cancel}
	k.sendKeyFn = func(ctx context.Context, key []byte, index int) error {
		attempts++
		if attempts < 3 {
			return context.DeadlineExceeded
		}
		return nil
	}
	k.shareKey(newMediaKey(16), 0)
	if attempts != 3 {
		t.Fatalf("attempts = %d, want 3", attempts)
	}
}

func TestShareKeyStops(t *testing.T) {
	saved := keyRetryBackoff
	keyRetryBackoff = []time.Duration{time.Millisecond}
	t.Cleanup(func() { keyRetryBackoff = saved })

	for name, tc := range map[string]struct {
		err   error
		after func(k *call)
	}{
		"no recipients": {err: calls.ErrNoCallKeyRecipients},
		"superseded":    {err: context.DeadlineExceeded, after: func(k *call) { k.ownIndex = 1 }},
		"call ended":    {err: context.DeadlineExceeded, after: func(k *call) { k.cancel() }},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			attempts := 0
			k := &call{ctl: &Controller{log: zerolog.Nop()}, ctx: ctx, cancel: cancel}
			k.sendKeyFn = func(context.Context, []byte, int) error {
				attempts++
				if tc.after != nil {
					k.mu.Lock()
					tc.after(k)
					k.mu.Unlock()
				}
				return tc.err
			}
			done := make(chan struct{})
			go func() { k.shareKey(newMediaKey(16), 0); close(done) }()
			select {
			case <-done:
			case <-time.After(2 * time.Second):
				t.Fatal("shareKey kept retrying")
			}
			if attempts != 1 {
				t.Fatalf("attempts = %d, want 1", attempts)
			}
		})
	}
}

func TestResumeVoiceRetriesUntilAllowed(t *testing.T) {
	saved := voiceResumeEvery
	voiceResumeEvery = time.Millisecond
	t.Cleanup(func() { voiceResumeEvery = saved })

	for name, tc := range map[string]struct {
		err  error
		stop func(k *call)
		want int
	}{
		"allowed again": {err: nil, want: 3},
		"audio closed":  {err: voice.ErrClosed, want: 3},
		"call ended":    {err: voice.ErrUnavailable, stop: func(k *call) { k.cancel() }, want: 3},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			attempts := 0
			k := &call{ctl: &Controller{log: zerolog.Nop()}, ctx: ctx, cancel: cancel}
			k.startVoiceFn = func() error {
				attempts++
				if attempts < tc.want {
					return voice.ErrUnavailable
				}
				if tc.stop != nil {
					tc.stop(k)
				}
				return tc.err
			}
			done := make(chan struct{})
			go func() { k.resumeVoice(); close(done) }()
			select {
			case <-done:
			case <-time.After(2 * time.Second):
				t.Fatal("resumeVoice kept retrying")
			}
			if attempts != tc.want {
				t.Fatalf("attempts = %d, want %d", attempts, tc.want)
			}
		})
	}
}

func TestConcurrentJoinRejectsSecondRoom(t *testing.T) {
	const first, second = id.RoomID("!first:example.org"), id.RoomID("!second:example.org")
	var scope *core.Scope
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		scope = cx
		return core.View{}
	})
	app.Settle()
	if scope == nil {
		t.Fatal("call scope not created")
	}
	c := NewController(zerolog.Nop())
	svc := matrix.NewLocalService(state.NewStore()).Calls()
	connecting := make(chan struct{})
	resume := make(chan struct{})
	c.OnChange(func(st state.ActiveCall) {
		if st.RoomID == first && st.Phase == state.CallConnecting {
			close(connecting)
			<-resume
		}
	})

	// Hold the first join at its connecting notification, before the local
	// service reports that the homeserver does not support calls.
	done := make(chan error, 1)
	go func() { done <- c.Join(scope, svc, "alice", first, "First", AudioPrefs{}) }()
	select {
	case <-connecting:
	case err := <-done:
		t.Fatalf("first join ended before connecting: %v", err)
	case <-time.After(2 * time.Second):
		t.Fatal("first join never entered connecting")
	}
	err := c.Join(scope, svc, "alice", second, "Second", AudioPrefs{})
	st := c.State()
	close(resume)
	if !errors.Is(err, calls.ErrAlreadyInCall) {
		t.Errorf("second join = %v, want %v", err, calls.ErrAlreadyInCall)
	}
	if st.RoomID != first || st.Phase != state.CallConnecting {
		t.Errorf("during the first join: room = %s, phase = %v", st.RoomID, st.Phase)
	}
	if err := <-done; !errors.Is(err, calls.ErrRTCUnsupported) {
		t.Fatalf("first join = %v, want %v", err, calls.ErrRTCUnsupported)
	}
}

func TestWaitLeaves(t *testing.T) {
	c := &Controller{log: zerolog.Nop()}
	if !c.waitLeaves(time.Millisecond) {
		t.Fatal("nothing leaving, but waitLeaves timed out")
	}
	outer := c.trackLeave()
	inner := c.trackLeave()
	inner()
	if c.waitLeaves(10 * time.Millisecond) {
		t.Fatal("waitLeaves returned while a leave was still running")
	}
	go func() { time.Sleep(10 * time.Millisecond); outer() }()
	if !c.waitLeaves(2 * time.Second) {
		t.Fatal("waitLeaves did not see the leave finish")
	}
	// A later teardown starts a fresh wait.
	done := c.trackLeave()
	if c.waitLeaves(10 * time.Millisecond) {
		t.Fatal("new leave not waited for")
	}
	done()
}

func TestDirectCallEndsWhenOthersLeave(t *testing.T) {
	const self, peer = id.UserID("@me:example.org"), id.UserID("@peer:example.org")
	members := func(users ...id.UserID) map[string]calls.CallMember {
		out := map[string]calls.CallMember{}
		for i, u := range users {
			out[string(rune('a'+i))] = calls.CallMember{UserID: u}
		}
		return out
	}
	steps := func(dm bool, seq ...map[string]calls.CallMember) []bool {
		k := &call{self: self, dm: dm}
		var got []bool
		for _, m := range seq {
			k.members = m
			got = append(got, k.othersLeftLocked())
		}
		return got
	}
	for name, tc := range map[string]struct {
		got, want []bool
	}{
		"peer leaves":           {steps(true, members(), members(peer), members(self), members()), []bool{false, false, true, false}},
		"never joined":          {steps(true, members(), members(self)), []bool{false, false}},
		"group call stays":      {steps(false, members(peer), members()), []bool{false, false}},
		"own other device only": {steps(true, members(self, peer), members(self)), []bool{false, true}},
	} {
		if !slices.Equal(tc.got, tc.want) {
			t.Errorf("%s: got %v, want %v", name, tc.got, tc.want)
		}
	}
}

func TestUnknownParticipantsNeedGrace(t *testing.T) {
	k := &call{}
	start := time.Now()
	if n, fresh := k.settledUnknownLocked([]string{"ghost"}, start); n != 0 || !fresh {
		t.Fatalf("first sighting: n=%d fresh=%v", n, fresh)
	}
	if n, fresh := k.settledUnknownLocked([]string{"ghost"}, start.Add(unknownGrace/2)); n != 0 || fresh {
		t.Fatalf("within grace: n=%d fresh=%v", n, fresh)
	}
	if n, _ := k.settledUnknownLocked([]string{"ghost"}, start.Add(unknownGrace)); n != 1 {
		t.Fatalf("after grace: n=%d, want 1", n)
	}
	// Once it matches a member or leaves, it is forgotten and a return starts over.
	if n, _ := k.settledUnknownLocked(nil, start.Add(2*unknownGrace)); n != 0 {
		t.Fatalf("gone: n=%d", n)
	}
	if n, fresh := k.settledUnknownLocked([]string{"ghost"}, start.Add(3*unknownGrace)); n != 0 || !fresh {
		t.Fatalf("returned: n=%d fresh=%v", n, fresh)
	}
}

func TestLeavingPushToTalkKeepsMicrophoneMuted(t *testing.T) {
	c := &Controller{call: &call{}}
	c.SetPushToTalk(true)
	c.SetTalking(true)
	c.SetPushToTalk(false)
	if st := c.State(); st.PushToTalk || st.Talking || !st.Muted || !c.call.muted {
		t.Fatal("leaving push to talk did not mute the microphone")
	}
	c.SetMuted(false)
	if c.State().Muted || c.call.muted {
		t.Fatal("manual unmute failed")
	}
}

func TestLogoutEndsCall(t *testing.T) {
	c := NewController(zerolog.Nop())
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	svc := calls.New(nil, nil, state.NewStore(), nil, zerolog.Nop(), nil, nil)
	k := &call{ctl: c, svc: svc, ctx: ctx, cancel: cancel, session: &calls.CallSession{LoggedOut: make(chan struct{})}}
	c.call = k
	c.st = state.ActiveCall{RoomID: "!r:x", Phase: state.CallConnected}
	done := make(chan struct{})
	go func() { defer close(done); k.statusLoop() }()
	close(k.session.LoggedOut)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("the call went on after the logout")
	}
	if c.State().Active() || c.current() != nil || ctx.Err() == nil {
		t.Fatalf("state after logout = %+v", c.State())
	}
}
