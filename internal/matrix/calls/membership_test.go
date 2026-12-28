// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package calls

import (
	"crychic/internal/matrix/delayed"
	"crychic/internal/matrix/rtcwire"
	"crychic/internal/matrix/sticky"

	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

type fakeSignaler struct {
	log         []string
	delegateErr error
	restartErr  error
	sendErr     error
	delays      int
	// leaveFails fails leaves for these member IDs.
	leaveFails map[string]bool
}

func (f *fakeSignaler) sendMember(_ context.Context, _ id.RoomID, c rtcwire.Membership) error {
	f.log = append(f.log, "member "+string(c.Member.Membership))
	if c.Member.Membership == event.RTCMembershipLeave && c.Member.ID != "m1" {
		f.log[len(f.log)-1] += " " + c.Member.ID
		if f.leaveFails[c.Member.ID] {
			return errors.New("offline")
		}
		return nil
	}
	if c.Member.Membership == event.RTCMembershipLeave {
		return f.sendErr
	}
	return nil
}

func (f *fakeSignaler) scheduleLeave(_ context.Context, _ id.RoomID, c rtcwire.Membership, delay time.Duration) (id.DelayID, error) {
	f.delays++
	f.log = append(f.log, fmt.Sprintf("schedule %s %s", c.LeaveReason.Code, delay))
	return id.DelayID(fmt.Sprintf("d%d", f.delays)), nil
}

func (f *fakeSignaler) updateLeave(_ context.Context, delayID id.DelayID, action event.DelayAction) error {
	f.log = append(f.log, fmt.Sprintf("%s %s", action, delayID))
	if action == event.DelayActionRestart {
		return f.restartErr
	}
	return nil
}

func (f *fakeSignaler) delegateLeave(_ context.Context, req *mautrix.ReqRTCLivekitDelegateDelayedLeave) error {
	f.log = append(f.log, "delegate "+string(req.DelayID))
	return f.delegateErr
}

func newTestCall(sig *fakeSignaler, sfu CallSFU, now *time.Time) *CallSession {
	return &CallSession{slot: callSlotState{id: rtcwire.ElementSlot}, RoomID: "!r:x", MemberID: "m1", SFU: sfu, sig: sig, delayedLeave: true, now: func() time.Time { return *now }}
}

func TestCallMembershipDelegated(t *testing.T) {
	t.Parallel()
	now := stickyNow
	sig := &fakeSignaler{}
	c := newTestCall(sig, CallSFU{URL: "wss://own"}, &now)
	if err := c.announceLocked(t.Context()); err != nil {
		t.Fatal(err)
	}
	c.tickLocked(t.Context())
	if err := c.Leave(t.Context(), event.RTCLeaveCodeLeave); err != nil {
		t.Fatal(err)
	}
	want := []string{"schedule delayed_leave 1h0m0s", "delegate d1", "member join", "member leave", "cancel d1"}
	if !slices.Equal(sig.log, want) {
		t.Fatalf("got %q\nwant %q", sig.log, want)
	}
}

func TestCallMembershipClientRestarts(t *testing.T) {
	t.Parallel()
	now := stickyNow
	sig := &fakeSignaler{delegateErr: errors.New("M_UNRECOGNIZED")}
	c := newTestCall(sig, CallSFU{URL: "wss://own"}, &now)
	if err := c.announceLocked(t.Context()); err != nil {
		t.Fatal(err)
	}
	c.tickLocked(t.Context())
	now = now.Add(callMemberSticky - callMemberRenewEarly)
	c.tickLocked(t.Context())
	want := []string{
		"schedule delayed_leave 1h0m0s", "delegate d1", "cancel d1",
		"schedule delayed_leave 20s", "member join",
		"restart d2",
		"restart d2", "member join",
	}
	if !slices.Equal(sig.log, want) {
		t.Fatalf("got %q\nwant %q", sig.log, want)
	}
}

func TestCallMembershipRemoteSFUAndRejoin(t *testing.T) {
	t.Parallel()
	now := stickyNow
	sig := &fakeSignaler{}
	c := newTestCall(sig, CallSFU{URL: "wss://remote", ServerName: "other.example"}, &now)
	if err := c.announceLocked(t.Context()); err != nil {
		t.Fatal(err)
	}
	// The leave already went out, so the session joins again.
	sig.restartErr = delayed.ErrNotFound
	c.tickLocked(t.Context())
	want := []string{"schedule delayed_leave 20s", "member join", "restart d1", "schedule delayed_leave 20s", "member join"}
	if !slices.Equal(sig.log, want) {
		t.Fatalf("got %q\nwant %q", sig.log, want)
	}
}

func TestCallMembershipWithoutDelayedEvents(t *testing.T) {
	t.Parallel()
	now := stickyNow
	sig := &fakeSignaler{}
	c := newTestCall(sig, CallSFU{URL: "wss://own"}, &now)
	c.delayedLeave = false
	if err := c.announceLocked(t.Context()); err != nil {
		t.Fatal(err)
	}
	c.tickLocked(t.Context())
	now = now.Add(callMemberSticky - callMemberRenewEarly)
	c.tickLocked(t.Context())
	if err := c.Leave(t.Context(), event.RTCLeaveCodeLeave); err != nil {
		t.Fatal(err)
	}
	want := []string{"member join", "member join", "member leave"}
	if !slices.Equal(sig.log, want) {
		t.Fatalf("got %q\nwant %q", sig.log, want)
	}
}

func TestCallLeaveFallsBackToDelayedLeave(t *testing.T) {
	t.Parallel()
	now := stickyNow
	sig := &fakeSignaler{sendErr: errors.New("offline")}
	c := newTestCall(sig, CallSFU{URL: "wss://remote", ServerName: "o"}, &now)
	_ = c.announceLocked(t.Context())
	if err := c.Leave(t.Context(), event.RTCLeaveCodeLeave); err == nil {
		t.Fatal("leave error swallowed")
	}
	if got := sig.log[len(sig.log)-1]; got != "send d1" {
		t.Fatalf("last %q", got)
	}
}

func TestCallLeavesSupersededMembers(t *testing.T) {
	t.Parallel()
	now := stickyNow
	sig := &fakeSignaler{leaveFails: map[string]bool{"old2": true}}
	c := newTestCall(sig, CallSFU{URL: "wss://remote", ServerName: "o"}, &now)
	c.superseded = []string{"old1", "old2"}
	if err := c.announceLocked(t.Context()); err != nil {
		t.Fatal(err)
	}
	sig.leaveFails = nil
	c.tickLocked(t.Context())
	c.tickLocked(t.Context())
	want := []string{
		"schedule delayed_leave 20s", "member join", "member leave old1", "member leave old2",
		"restart d1", "member leave old2",
		"restart d1",
	}
	if !slices.Equal(sig.log, want) {
		t.Fatalf("got %q\nwant %q", sig.log, want)
	}
}

func TestDeviceMembersMatchesOnlyThisDevice(t *testing.T) {
	t.Parallel()
	member := func(sender id.UserID, memberID string, device id.DeviceID, session id.SessionID) rtcMember {
		return rtcMember{
			Event:   sticky.Event{Sender: sender, MegolmSessionID: session},
			Content: rtcwire.Membership{Member: rtcwire.IdentityClaim{ID: memberID, DeviceID: device}},
		}
	}
	members := []rtcMember{
		member("@a:x", "plain-same", "DEV", ""),
		member("@a:x", "plain-other", "OTHER", ""),
		member("@b:x", "other-user", "DEV", ""),
		member("@a:x", "enc-same", "", "s-own"),
		// An encrypted claim is ignored in favour of the Megolm sender.
		member("@a:x", "enc-other", "DEV", "s-other"),
	}
	got := deviceMembers(members, "@a:x", "DEV", func(m rtcMember) bool { return m.Event.MegolmSessionID == "s-own" })
	if want := []string{"plain-same", "enc-same"}; !slices.Equal(got, want) {
		t.Fatalf("got %q want %q", got, want)
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestCallMemberContent(t *testing.T) {
	t.Parallel()
	c := &CallSession{slot: callSlotState{id: event.RTCCallSlotID}, MemberID: "m1", SFU: CallSFU{URL: "wss://sfu", ServerName: "o.example"}}
	j := c.joinContent()
	if _, ok := rtcwire.ParseMember(mustJSON(t, j)); !ok || j.SlotID != event.RTCCallSlotID || j.Transports.Published[0].ServerName != "o.example" {
		t.Fatalf("join content invalid: %+v", j)
	}
	l := c.leaveContent(event.RTCLeaveCodeDelayedLeave)
	if p, ok := rtcwire.ParseMember(mustJSON(t, l)); !ok || p.SlotID != j.SlotID || p.Member.Membership != event.RTCMembershipLeave || p.LeaveReason.Code != "delayed_leave" {
		t.Fatalf("leave content invalid: %+v", l)
	}
	if got := memberSFU("@bob:b.example", rtcwire.PublishedTransport{URL: "wss://b"}); got.ServerName != "b.example" {
		t.Fatalf("server name %+v", got)
	}
}

func TestFirstUsableSFUSkipsRefusingServers(t *testing.T) {
	t.Parallel()
	cands := []CallSFU{{URL: "wss://a", ServerName: "a.example"}, {URL: "wss://b", ServerName: "b.example"}}
	var asked []string
	sfu, token, err := firstUsableSFU(t.Context(), cands, func(c CallSFU) (string, error) {
		asked = append(asked, c.ServerName)
		if c.ServerName == "a.example" {
			return "", mautrix.MForbidden
		}
		return "jwt-b", nil
	})
	if err != nil || sfu != cands[1] || token != "jwt-b" || !slices.Equal(asked, []string{"a.example", "b.example"}) {
		t.Fatalf("got %v %q %v, asked %q", sfu, token, err, asked)
	}
}

func TestFirstUsableSFUStopsWhenCanceled(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	cands := []CallSFU{{URL: "wss://a", ServerName: "a.example"}, {URL: "wss://b", ServerName: "b.example"}}
	calls := 0
	_, _, err := firstUsableSFU(ctx, cands, func(CallSFU) (string, error) {
		calls++
		cancel()
		return "", context.Canceled
	})
	if err == nil || calls != 1 {
		t.Fatalf("got %v after %d calls", err, calls)
	}
}

type stalledSignaler struct {
	fakeSignaler
	release chan struct{}
}

func (f *stalledSignaler) sendMember(context.Context, id.RoomID, rtcwire.Membership) error {
	<-f.release
	return errors.New("stalled")
}

func TestLeaveOnLogoutIsBounded(t *testing.T) {
	t.Parallel()
	s, _ := newTestCalls(t)
	now := stickyNow
	sig := &stalledSignaler{release: make(chan struct{})}
	c := newTestCall(&sig.fakeSignaler, CallSFU{}, &now)
	c.sig, c.announced, c.LoggedOut = sig, true, make(chan struct{})
	s.call = c
	began := time.Now()
	s.LeaveOnLogout()
	close(sig.release)
	if took := time.Since(began); took > callLeaveOnExitTimeout+2*time.Second {
		t.Fatalf("logout waited %v for a stalled leave", took)
	}
	if s.ActiveCall() != nil {
		t.Fatal("call kept after logout")
	}
	if err := c.Announce(t.Context()); !errors.Is(err, context.Canceled) {
		t.Fatalf("Announce after logout = %v, want context.Canceled", err)
	}
}
