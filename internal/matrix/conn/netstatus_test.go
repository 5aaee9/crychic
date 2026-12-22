// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package conn

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"maunium.net/go/mautrix"

	"crychic/internal/backoff"
	"crychic/internal/connstate"
	"crychic/internal/hicli"
	"crychic/internal/state"
)

func TestNetMeterCountsTraffic(t *testing.T) {
	body := strings.Repeat("x", 10_000)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		_, _ = io.WriteString(w, body)
	}))
	defer srv.Close()

	m := newNetMeter()
	c := &http.Client{}
	m.meterClient(c)
	resp, err := c.Post(srv.URL, "text/plain", strings.NewReader(strings.Repeat("y", 5_000)))
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()

	if rx := m.rx.Load(); rx < 10_000 {
		t.Errorf("rx = %d, want at least the body", rx)
	}
	if tx := m.tx.Load(); tx < 5_000 {
		t.Errorf("tx = %d, want at least the body", tx)
	}
	// A clone of a metered transport stays metered, as hicli's reset makes.
	clone := c.Transport.(*http.Transport).Clone()
	before := m.rx.Load()
	resp, err = (&http.Client{Transport: clone}).Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	if m.rx.Load()-before < 10_000 {
		t.Error("cloned transport is not metered")
	}
}

func TestStoppedNetMeterRefusesConnections(t *testing.T) {
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { requests.Add(1) }))
	defer srv.Close()

	m := newNetMeter()
	c := &http.Client{}
	m.meterClient(c)
	m.stop()
	if resp, err := c.Get(srv.URL); err == nil {
		_ = resp.Body.Close()
	}
	if n := requests.Load(); n != 0 {
		t.Fatalf("server got %d requests from a stopped client", n)
	}
}

func TestNetMeterSampleAndLatency(t *testing.T) {
	m := newNetMeter()
	start := m.lastSample
	m.rx.Add(2000)
	m.sample(start.Add(2 * time.Second))
	if got := m.rxRate[0]; got != 1000 {
		t.Errorf("rx rate = %v, want 1000", got)
	}
	if len(m.latency) != 0 {
		t.Error("latency sampled before any measurement")
	}
	m.observeLatency(100 * time.Millisecond)
	m.observeLatency(200 * time.Millisecond)
	if m.smoothed <= 100 || m.smoothed >= 200 {
		t.Errorf("smoothed latency = %v, want between the samples", m.smoothed)
	}
	for i := range netHistoryLen + 5 {
		m.sample(start.Add(time.Duration(3+i) * time.Second))
	}
	if len(m.rxRate) != netHistoryLen || len(m.latency) != netHistoryLen {
		t.Errorf("history = %d, %d; want %d", len(m.rxRate), len(m.latency), netHistoryLen)
	}
}

func TestNetMeterWaitRetry(t *testing.T) {
	m := newNetMeter()
	m.wake <- struct{}{} // a stale wake from before the failure
	done := make(chan struct{})
	go func() {
		m.waitRetry(time.Minute, nil)
		close(done)
	}()
	select {
	case <-done:
		t.Fatal("a stale wake ended the wait")
	case <-time.After(50 * time.Millisecond):
	}
	m.wake <- struct{}{}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("retry did not end the wait")
	}

	start := time.Now()
	var stopped atomic.Bool
	go func() {
		time.Sleep(50 * time.Millisecond)
		stopped.Store(true)
	}()
	m.waitRetry(time.Minute, func() bool { return !stopped.Load() })
	if time.Since(start) > time.Second {
		t.Error("stopping sync did not end the wait")
	}
}

func TestNetMeterDialCounts(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		c, err := ln.Accept()
		if err == nil {
			_, _ = c.Write([]byte("hello"))
			_ = c.Close()
		}
	}()
	m := newNetMeter()
	conn, err := m.wrapDial(nil)(context.Background(), "tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	_, _ = conn.Write([]byte("abc"))
	_, _ = io.ReadAll(conn)
	_ = conn.Close()
	if m.tx.Load() != 3 || m.rx.Load() != 5 {
		t.Errorf("tx, rx = %d, %d; want 3, 5", m.tx.Load(), m.rx.Load())
	}
}

func TestNetMeterSyncDeadline(t *testing.T) {
	m := newNetMeter()
	notified := make(chan struct{}, 1)
	notify := func() { notified <- struct{}{} }

	initial := httptest.NewRequest(http.MethodGet, "https://example.org/_matrix/client/v3/sync?timeout=0", nil)
	m.syncStarted(initial, notify)
	if m.syncDue.Load() != 0 {
		t.Fatal("a sync without a timeout got a deadline")
	}

	poll := httptest.NewRequest(http.MethodGet, "https://example.org/_matrix/client/v3/sync?timeout=30000", nil)
	m.syncStarted(poll, notify)
	if m.syncOverdue() {
		t.Fatal("a fresh long poll is overdue")
	}
	m.syncDue.Store(time.Now().Add(-time.Second).UnixNano())
	if !m.syncOverdue() {
		t.Fatal("a long poll past its deadline is not overdue")
	}
	m.syncDue.Store(0)
	if m.syncOverdue() {
		t.Fatal("an answered long poll is overdue")
	}
	select {
	case <-notified:
		t.Fatal("notified before the deadline")
	default:
	}
}

// The first failure waits the base delay, not twice it.
func TestRetryDelayStartsAtBase(t *testing.T) {
	first, base := retryDelay(1), backoff.Background.Min
	if first < base*8/10 || first > base*12/10 {
		t.Fatalf("retryDelay(1) = %v, want about %v", first, base)
	}
}

type networkTestHost struct{ Host }

func (networkTestHost) Notify()                            {}
func (networkTestHost) SessionEnded() bool                 { return false }
func (networkTestHost) RoomListProgress() (int, int, bool) { return 0, 0, false }

func TestNetworkChangeAndResume(t *testing.T) {
	store := state.NewStore()
	store.WithLock(func(st *state.Store) {
		st.Account.Initialized, st.Account.LoggedIn, st.Account.SyncStatus = true, true, "ok"
	})
	hc := &hicli.HiClient{Client: &mautrix.Client{}}
	s := New(networkTestHost{}, func() *hicli.HiClient { return hc }, store, zerolog.Nop())
	s.net = newNetMeter()
	t.Cleanup(s.Stop)

	s.net.failures.Store(4)
	s.net.syncDue.Store(time.Now().Add(-time.Second).UnixNano())
	if got, problem := s.ConnState(); got != connstate.Offline || problem != connstate.ProblemTimeout {
		t.Fatalf("overdue sync: %v, %v", got, problem)
	}
	s.NetworkChanged(false, false)
	if got, problem := s.ConnState(); got != connstate.Offline || problem != connstate.ProblemNone {
		t.Fatalf("no route should take precedence over timeout: %v, %v", got, problem)
	}
	s.net.syncDue.Store(0)
	s.NetworkChanged(true, false)
	if state, _ := s.ConnState(); state != connstate.Online {
		t.Fatalf("route back: %v, want online", state)
	}
	if s.net.failures.Load() != 0 {
		t.Error("a network change did not start the backoff over")
	}

	s.net.failures.Store(4)
	s.net.lastAnswer.Store(time.Now().UnixNano())
	s.Resume(false)
	if s.net.failures.Load() != 4 {
		t.Error("a fresh connection was retried on resume")
	}
	s.net.lastAnswer.Store(time.Now().Add(-2 * resumeStaleAfter).UnixNano())
	s.Resume(false)
	if s.net.failures.Load() != 0 {
		t.Error("a stale connection was not retried on resume")
	}
}

func TestNoteSyncOKReportsRecovery(t *testing.T) {
	t.Parallel()
	m := newNetMeter()
	defer m.stop()
	if m.noteSyncOK() {
		t.Error("a sync answer with no failures before it counted as a recovery")
	}
	m.failed()
	if !m.noteSyncOK() {
		t.Error("the first answer after a failed sync did not count as a recovery")
	}
	m.mu.Lock()
	m.startErr = connstate.Failure{State: connstate.Offline, Problem: connstate.ProblemNoNetwork}
	m.mu.Unlock()
	if !m.noteSyncOK() {
		t.Error("the first answer after a failed start did not count as a recovery")
	}
}
