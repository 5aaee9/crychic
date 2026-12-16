// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"errors"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"go.mau.fi/util/exsync"
	"maunium.net/go/mautrix"

	"crychic/internal/netfault"
	"crychic/internal/netproxy"
	"crychic/internal/state"
)

// ConnState is the account's connection as the user sees it.
type ConnState uint8

const (
	ConnInitializing ConnState = iota
	ConnConnecting
	ConnCatchingUp
	ConnOnline
	ConnOffline
	ConnServerError
	ConnAccountError
)

// Trouble reports whether the state needs the user's attention.
func (c ConnState) Trouble() bool {
	return c == ConnOffline || c == ConnServerError || c == ConnAccountError
}

// ConnProblem narrows a failing state down to its cause.
type ConnProblem uint8

const (
	ProblemNone ConnProblem = iota
	ProblemNoNetwork
	ProblemTimeout
	ProblemCertificate
	ProblemRateLimited
	ProblemServerDown
	ProblemSessionEnded
	ProblemAccountLocked
	ProblemAccountSuspended
	ProblemUnknown
	// ProblemCaptivePortal: the network wants the user to sign in first.
	ProblemCaptivePortal
	ProblemProxy
)

// classifySyncError maps a sync error to the state and cause the user cares
// about. The sync status event carries the error only as text, so the
// error codes and the standard library's messages are matched in it.
func classifySyncError(text string) (ConnState, ConnProblem) {
	has := func(subs ...string) bool {
		for _, sub := range subs {
			if strings.Contains(text, sub) {
				return true
			}
		}
		return false
	}
	switch {
	case has("M_UNKNOWN_TOKEN", "M_MISSING_TOKEN", "invalid_grant"):
		return ConnAccountError, ProblemSessionEnded
	case has("M_USER_LOCKED"):
		return ConnAccountError, ProblemAccountLocked
	case has("M_USER_SUSPENDED", "M_USER_DEACTIVATED"):
		return ConnAccountError, ProblemAccountSuspended
	case has("M_LIMIT_EXCEEDED", "HTTP 429"):
		return ConnServerError, ProblemRateLimited
	case netproxy.IsProxyErrorText(text):
		return ConnOffline, ProblemProxy
	case has("x509:", "tls: failed to verify", "certificate"):
		return ConnServerError, ProblemCertificate
	case has("Client.Timeout", "timeout awaiting", "i/o timeout", "deadline exceeded", "TLS handshake timeout"):
		return ConnOffline, ProblemTimeout
	case has("no such host", "connection refused", "network is unreachable", "no route to host",
		"connection reset", "dial tcp", "dial udp", "EOF", "server misbehaving", "broken pipe"):
		return ConnOffline, ProblemNoNetwork
	case has("HTTP 5", "M_UNKNOWN", "invalid character", "failed to parse", "unexpected end of JSON"):
		return ConnServerError, ProblemServerDown
	}
	return ConnServerError, ProblemUnknown
}

const (
	// netSampleEvery is how often throughput and latency are sampled into
	// the history the status pane graphs, netHistoryLen how many samples
	// it keeps.
	netSampleEvery = time.Second
	netHistoryLen  = 60
	// latencyAlpha smooths latency over requests.
	latencyAlpha = 0.3
	// catchUpMinRooms is how many rooms a sync response touches before
	// processing it counts as catching up.
	catchUpMinRooms = 30
	// syncGrace is how long past its timeout a long poll may take to answer
	// before the server counts as not answering.
	syncGrace = 15 * time.Second
	// startGrace is how long starting may take before the server counts as
	// not answering.
	startGrace = 20 * time.Second
)

// netMeter counts the bytes on the client's connections and keeps a short
// history of throughput and latency. It is safe for concurrent use.
type netMeter struct {
	rx, tx atomic.Int64

	mu         sync.Mutex
	lastRx     int64
	lastTx     int64
	lastSample time.Time
	rxRate     []float64 // bytes per second, oldest first
	txRate     []float64
	latency    []float64 // milliseconds, holding the last value between requests
	smoothed   float64   // smoothed latency in milliseconds
	measured   bool
	nextRetry  time.Time
	retryWait  time.Duration
	// startErr is why the client could not start, until it does.
	startErr string

	// failures counts failed attempts in a row, starting and syncing alike,
	// for the backoff; success, Retry and a network change reset it.
	failures atomic.Int32
	// systemOffline is set while the system reports no network route.
	systemOffline atomic.Bool
	// lastAnswer is when the server last answered a sync, in Unix
	// nanoseconds of the wall clock, which keeps running while asleep.
	lastAnswer   atomic.Int64
	catchingUp   atomic.Bool
	catchUpRooms atomic.Int64
	// syncDue is when the long poll in flight should have been answered, in
	// Unix nanoseconds; 0 when none is.
	syncDue atomic.Int64
	// internet is what the last connectivity check found, while the server
	// is unreachable; checking guards against overlapping checks.
	internet    atomic.Uint32
	checking    atomic.Bool
	probeClient *http.Client
	// wake cuts short the wait before the next sync attempt; done ends it
	// when the client stops.
	wake     chan struct{}
	done     chan struct{}
	doneOnce sync.Once
}

func newNetMeter() *netMeter {
	m := &netMeter{lastSample: time.Now(), wake: make(chan struct{}, 1), done: make(chan struct{})}
	// A redirect is the portal's answer, not one to follow.
	m.probeClient = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	m.meterClient(m.probeClient)
	return m
}

func (m *netMeter) stop() { m.doneOnce.Do(func() { close(m.done) }) }

// observeLatency folds a round trip into the smoothed latency.
func (m *netMeter) observeLatency(d time.Duration) {
	ms := float64(d) / float64(time.Millisecond)
	if ms <= 0 {
		return
	}
	m.mu.Lock()
	if !m.measured {
		m.smoothed, m.measured = ms, true
	} else {
		m.smoothed += latencyAlpha * (ms - m.smoothed)
	}
	m.mu.Unlock()
}

// sample appends one point of throughput and latency to the history.
func (m *netMeter) sample(now time.Time) {
	rx, tx := m.rx.Load(), m.tx.Load()
	m.mu.Lock()
	defer m.mu.Unlock()
	dt := now.Sub(m.lastSample).Seconds()
	if dt <= 0 {
		return
	}
	push := func(s []float64, v float64) []float64 {
		s = append(s, v)
		if len(s) > netHistoryLen {
			s = s[len(s)-netHistoryLen:]
		}
		return s
	}
	m.rxRate = push(m.rxRate, float64(rx-m.lastRx)/dt)
	m.txRate = push(m.txRate, float64(tx-m.lastTx)/dt)
	if m.measured {
		m.latency = push(m.latency, m.smoothed)
	}
	m.lastRx, m.lastTx, m.lastSample = rx, tx, now
}

// waitRetry sleeps until the next sync attempt is due, the user asks to
// retry, the meter stops or alive turns false. The sync loop gives its
// syncer no context, so alive is checked every step to let a stopping
// client go at once.
func (m *netMeter) waitRetry(d time.Duration, alive func() bool) {
	select {
	case <-m.wake:
	default:
	}
	deadline := time.NewTimer(d)
	defer deadline.Stop()
	step := time.NewTicker(100 * time.Millisecond)
	defer step.Stop()
	for {
		select {
		case <-deadline.C:
			return
		case <-m.wake:
			return
		case <-m.done:
			return
		case <-step.C:
			if alive != nil && !alive() {
				return
			}
		}
	}
}

// failed counts a failed attempt and returns the wait before the next.
func (m *netMeter) failed() time.Duration {
	delay := retryDelay(int(m.failures.Add(1)))
	m.mu.Lock()
	m.nextRetry, m.retryWait = time.Now().Add(delay), delay
	m.mu.Unlock()
	m.catchingUp.Store(false)
	return delay
}

// beginBatch marks a sync response as catching up while it is processed:
// the first one, or one that touches many rooms after a long time away.
func (m *netMeter) beginBatch(rooms int, initial bool) {
	if initial || rooms >= catchUpMinRooms {
		m.catchUpRooms.Store(int64(rooms))
		m.catchingUp.Store(true)
	}
}

// noteSyncOK records a sync answer and reports whether it ends a run of
// failures, meaning the connection just recovered.
func (m *netMeter) noteSyncOK() (recovered bool) {
	m.mu.Lock()
	recovered = m.startErr != ""
	m.startErr = ""
	m.nextRetry, m.retryWait = time.Time{}, 0
	m.mu.Unlock()
	m.catchingUp.Store(false)
	m.catchUpRooms.Store(0)
	if m.failures.Swap(0) > 0 {
		recovered = true
	}
	m.internet.Store(uint32(internetUnknown))
	return recovered
}

// countingConn counts the bytes read from and written to a connection,
// TLS records and headers included, as the network sees them.
type countingConn struct {
	net.Conn
	meter *netMeter
}

func (c *countingConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	c.meter.rx.Add(int64(n))
	return n, err
}

func (c *countingConn) Write(p []byte) (int, error) {
	n, err := c.Conn.Write(p)
	c.meter.tx.Add(int64(n))
	return n, err
}

type dialFunc = func(ctx context.Context, network, addr string) (net.Conn, error)

func (m *netMeter) wrapDial(dial dialFunc) dialFunc {
	if dial == nil {
		dial = (&net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	}
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		conn, err := dial(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		return &countingConn{Conn: conn, meter: m}, nil
	}
}

// meterClient counts the traffic of c at the connection level, so its
// transport stays an *http.Transport the client may tune or clone; a clone
// keeps the counting dialer.
func (m *netMeter) meterClient(c *http.Client) {
	if m == nil || c == nil {
		return
	}
	if tp := netfault.BaseTransport(c); tp != nil {
		tp.DialContext = m.wrapDial(tp.DialContext)
		return
	}
	if c.Transport == nil {
		tp := netproxy.CloneDefaultTransport()
		tp.DialContext = m.wrapDial(tp.DialContext)
		c.Transport = tp
	}
}

// NetStatus is a snapshot of the connection for the status pane.
type NetStatus struct {
	State     ConnState
	Problem   ConnProblem
	NextRetry time.Time
	// RetryWait is the whole wait NextRetry ends.
	RetryWait time.Duration
	TLS       HomeserverTLSStatus

	// Latency is the smoothed round trip in milliseconds, 0 before the
	// first measurement.
	Latency float64
	RxRate  float64
	TxRate  float64
	RxTotal int64
	TxTotal int64
	// The last minute, oldest first, one point per second.
	LatencyHistory []float64
	RxHistory      []float64
	TxHistory      []float64

	CatchUpRooms int
}

// NetStatus reports the connection and its traffic.
func (s *Service) NetStatus() NetStatus {
	var out NetStatus
	if s == nil || s.store == nil {
		return out
	}
	var acc state.AccountState
	s.store.WithRLock(func(st *state.Store) { acc = st.Account })
	out.TLS = s.HomeserverConnectionStatus(acc.HomeserverURL)

	m := s.net
	if m != nil {
		m.mu.Lock()
		out.Latency = m.smoothed
		if n := len(m.rxRate); n > 0 {
			out.RxRate, out.TxRate = m.rxRate[n-1], m.txRate[n-1]
		}
		out.LatencyHistory = append([]float64(nil), m.latency...)
		out.RxHistory = append([]float64(nil), m.rxRate...)
		out.TxHistory = append([]float64(nil), m.txRate...)
		out.NextRetry, out.RetryWait = m.nextRetry, m.retryWait
		m.mu.Unlock()
		out.RxTotal, out.TxTotal = m.rx.Load(), m.tx.Load()
		out.CatchUpRooms = int(m.catchUpRooms.Load())
	}

	out.State, out.Problem = s.connState(acc)
	if acc.SyncStatus == "permanently-failed" {
		out.NextRetry = time.Time{}
	}
	return out
}

// ConnState reports the connection's state and cause without the figures,
// cheap enough for the always visible indicator.
func (s *Service) ConnState() (ConnState, ConnProblem) {
	if s == nil || s.store == nil {
		return ConnInitializing, ProblemNone
	}
	var acc state.AccountState
	s.store.WithRLock(func(st *state.Store) { acc = st.Account })
	return s.connState(acc)
}

func (s *Service) connState(acc state.AccountState) (ConnState, ConnProblem) {
	switch {
	case s.sessionEnded.Load():
		return ConnAccountError, ProblemSessionEnded
	case s.net != nil && s.net.systemOffline.Load():
		return ConnOffline, ProblemNone
	case s.net != nil && s.net.startFailure() != "":
		return s.net.locate(classifySyncError(s.net.startFailure()))
	case s.net != nil && s.net.syncOverdue():
		return s.net.locate(ConnOffline, ProblemTimeout)
	case !acc.Initialized:
		return ConnInitializing, ProblemNone
	case !acc.LoggedIn:
		return ConnAccountError, ProblemSessionEnded
	case acc.SyncStatus == "erroring" || acc.SyncStatus == "permanently-failed":
		return s.net.locate(classifySyncError(acc.SyncError))
	case s.net != nil && s.net.catchingUp.Load():
		return ConnCatchingUp, ProblemNone
	case acc.SyncStatus == "ok":
		// Sliding sync answers in batches; the account is not caught up
		// until the whole room list has arrived.
		if _, _, loading := s.RoomListProgress(); loading {
			return ConnCatchingUp, ProblemNone
		}
		return ConnOnline, ProblemNone
	case s.client != nil && s.client.Account != nil && s.client.Account.NextBatch == "" && acc.Verified:
		// The first sync downloads the whole account before it answers.
		return ConnCatchingUp, ProblemNone
	default:
		return ConnConnecting, ProblemNone
	}
}

// RetryNow tries again at once, drops connections that may have gone stale
// and starts the backoff over.
func (s *Service) RetryNow() {
	if s == nil || s.client == nil {
		return
	}
	if s.net != nil {
		s.net.failures.Store(0)
	}
	var status string
	s.store.WithRLock(func(st *state.Store) { status = st.Account.SyncStatus })
	if status == "permanently-failed" {
		if s.client.IsLoggedIn() && !s.client.IsSyncing() {
			go s.client.Sync()
		}
		return
	}
	if s.client.Client.RequestRetryTrigger != nil {
		s.client.ResetNetworkConnections()
	}
	if s.net != nil {
		select {
		case s.net.wake <- struct{}{}:
		default:
		}
	}
}

// probeLatency measures a round trip to the homeserver with a small,
// unauthenticated request.
func (s *Service) probeLatency(ctx context.Context) {
	if s == nil || s.client == nil || s.client.Client == nil || s.client.Client.HomeserverURL == nil || s.net == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.client.Client.BuildClientURL("versions"), nil)
	if err != nil {
		return
	}
	start := time.Now()
	resp, err := s.client.Client.Client.Do(req)
	if err != nil || resp == nil {
		return
	}
	elapsed := time.Since(start)
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64*1024))
	_ = resp.Body.Close()
	s.net.observeLatency(elapsed)
}

// runNetSampler samples the meter every second until the meter stops,
// notifying while the status pane is open so its graphs advance.
func (s *Service) runNetSampler(m *netMeter) {
	t := time.NewTicker(netSampleEvery)
	defer t.Stop()
	for {
		select {
		case <-m.done:
			return
		case now := <-t.C:
			m.sample(now)
			if s.netWatchers.Load() > 0 {
				s.notify()
			}
		}
	}
}

// WatchNet keeps the status pane's figures live: the history advances every
// second and latency is probed every few. The returned func stops watching.
func (s *Service) WatchNet() func() {
	if s == nil || s.net == nil {
		return func() {}
	}
	s.netWatchers.Add(1)
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		t := time.NewTicker(5 * time.Second)
		defer t.Stop()
		for {
			s.probeLatency(ctx)
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
	var once sync.Once
	return func() {
		once.Do(func() {
			cancel()
			s.netWatchers.Add(-1)
		})
	}
}

// observeRequest feeds the timings of ordinary requests into the latency
// estimate. Long polls, transfers and failures say nothing about the round
// trip and are skipped.
func (s *Service) observeRequest(req *http.Request, resp *http.Response, err error, d time.Duration) {
	if s.net == nil || err != nil || resp == nil || req == nil || resp.StatusCode >= 500 {
		return
	}
	p := req.URL.Path
	if strings.HasSuffix(p, "/sync") || strings.Contains(p, "/media/") || strings.Contains(p, "/upload") ||
		strings.Contains(p, "/keys/query") || strings.Contains(p, "/messages") || strings.Contains(p, "/room_keys/") ||
		req.ContentLength > 16*1024 || resp.ContentLength > 64*1024 {
		return
	}
	s.net.observeLatency(d)
}

func (s *Service) beginSyncBatch(rooms int, initial bool) {
	s.net.beginBatch(rooms, initial)
	if s.net.catchingUp.Load() {
		s.notify()
	}
}

func (s *Service) endSyncBatch() {
	if s.net.noteSyncOK() {
		s.media.ClearTransientFailures()
	}
	s.notify()
}

func (s *Service) syncFailed(fatal bool) {
	if fatal {
		s.net.catchingUp.Store(false)
		return
	}
	delay := s.net.failed()
	s.notify()
	s.net.checkInternet(s.notify)
	// Wait here instead of in the sync loop, so Retry now can end it.
	s.net.waitRetry(delay, s.client.IsSyncing)
}

// startNetMeter meters the new client's connections and times its requests.
// A client opened again after logging out gets a fresh meter.
func (s *Service) startNetMeter() {
	if s.net != nil {
		s.net.stop()
	}
	m := newNetMeter()
	bindClientProxy(m.probeClient, netproxy.Default().Proxy)
	s.net = m
	cli := s.client.Client
	m.meterClient(cli.Client)
	if tp := netfault.BaseTransport(cli.Client); tp != nil {
		// Ping idle HTTP/2 connections so a dead one fails in seconds, not
		// at the next request timeout. Clones keep it.
		tp.HTTP2 = &http.HTTP2Config{SendPingTimeout: 15 * time.Second, PingTimeout: 10 * time.Second}
	}
	if cli.RequestRetryTrigger == nil {
		cli.RequestRetryTrigger = exsync.NewEvent()
	}
	prevReq := cli.RequestHook
	cli.RequestHook = func(req *http.Request) {
		if prevReq != nil {
			prevReq(req)
		}
		m.syncStarted(req, s.notify)
	}
	prev := cli.ResponseHook
	cli.ResponseHook = func(req *http.Request, resp *http.Response, err error, d time.Duration) {
		if prev != nil {
			prev(req, resp, err, d)
		}
		if isSync(req) {
			m.syncDue.Store(0)
			if resp != nil {
				m.lastAnswer.Store(time.Now().UnixNano())
			}
		}
		s.observeRequest(req, resp, err, d)
	}
	go s.runNetSampler(m)
}

func isSync(req *http.Request) bool {
	return req != nil && strings.HasSuffix(req.URL.Path, "/sync")
}

// syncStarted sets the deadline of a long poll: the server must answer one
// within its timeout even when nothing happened, which makes it Matrix's
// heartbeat. A sync without a timeout, such as the first one, may rightly
// take long to build and gets none. notify runs if the deadline passes.
func (m *netMeter) syncStarted(req *http.Request, notify func()) {
	if !isSync(req) {
		return
	}
	ms, _ := strconv.Atoi(req.URL.Query().Get("timeout"))
	if ms <= 0 {
		m.syncDue.Store(0)
		return
	}
	m.expect(time.Duration(ms)*time.Millisecond+syncGrace, notify)
}

// expect sets a deadline for the server to answer by, notifying if it
// passes first.
func (m *netMeter) expect(wait time.Duration, notify func()) {
	due := time.Now().Add(wait).UnixNano()
	m.syncDue.Store(due)
	time.AfterFunc(wait, func() {
		if m.syncDue.Load() == due {
			notify()
			m.checkInternet(notify)
		}
	})
}

// syncOverdue reports whether the long poll in flight missed its deadline.
func (m *netMeter) syncOverdue() bool {
	due := m.syncDue.Load()
	return due != 0 && time.Now().UnixNano() > due
}

// internetState is what a connectivity check found.
type internetState uint32

const (
	internetUnknown internetState = iota
	internetUp
	internetDown
	internetPortal
)

// connectivityURL is GNOME's connectivity check, the one NetworkManager
// uses. It is plain HTTP on purpose: a captive portal can only intercept
// that.
const (
	connectivityURL  = "http://nmcheck.gnome.org/check_network_status.txt"
	connectivityBody = "NetworkManager is online\n"
)

// checkInternet asks whether the internet is reachable, when the server is
// not, and notifies with the answer.
func (m *netMeter) checkInternet(notify func()) {
	if !m.checking.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer m.checking.Store(false)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		found := probeInternet(ctx, m.probeClient, connectivityURL)
		if internetState(m.internet.Swap(uint32(found))) != found {
			notify()
		}
	}()
}

func probeInternet(ctx context.Context, c *http.Client, url string) internetState {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return internetUnknown
	}
	resp, err := c.Do(req)
	if err != nil || resp == nil {
		return internetDown
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
	if resp.StatusCode != http.StatusOK || string(body) != connectivityBody {
		return internetPortal
	}
	return internetUp
}

// locate narrows down a failure to reach the server with the last
// connectivity check: with the internet up, it is the server's problem.
func (m *netMeter) locate(state ConnState, problem ConnProblem) (ConnState, ConnProblem) {
	if m == nil || state != ConnOffline || problem == ProblemProxy {
		return state, problem
	}
	switch internetState(m.internet.Load()) {
	case internetUp:
		return ConnServerError, problem
	case internetPortal:
		return ConnOffline, ProblemCaptivePortal
	}
	return state, problem
}

func (m *netMeter) startFailure() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.startErr
}

// startClient starts the client, retrying until it starts or the meter
// stops with the client. Starting is the first contact with the server, so it is held to
// a deadline as a long poll is, and a failure shows as the sync's would.
func (s *Service) startClient(ctx context.Context) error {
	m := s.net
	m.expect(startGrace, s.notify)
	// The loop below retries on a schedule it can show; mautrix's own
	// retries would hide it for minutes.
	ctx = mautrix.WithMaxRetries(ctx, 0)
	err := s.client.Start(ctx)
	if err == nil || errors.Is(err, mautrix.MUnknownToken) || errors.Is(err, mautrix.ErrOAuthInvalidGrant) || s.client.Account != nil && s.awaitingSecrets(ctx) {
		m.syncDue.Store(0)
		return err
	}
	ctx = context.WithoutCancel(ctx)
	go func() {
		for attempt := 1; ; attempt++ {
			s.log.Warn().Err(err).Int("attempt", attempt).Msg("Client failed to start, retrying")
			m.mu.Lock()
			m.startErr = err.Error()
			m.mu.Unlock()
			delay := m.failed()
			m.syncDue.Store(0)
			s.notify()
			m.checkInternet(s.notify)
			// A new client or stopping closes done.
			m.waitRetry(delay, nil)
			select {
			case <-m.done:
				return
			default:
			}
			m.expect(startGrace, s.notify)
			if err = s.client.Start(ctx); err == nil {
				m.syncDue.Store(0)
				m.mu.Lock()
				m.startErr, m.nextRetry, m.retryWait = "", time.Time{}, 0
				m.mu.Unlock()
				s.notify()
				go s.startPresence(ctx)
				go s.fetchServerCapabilities(ctx)
				return
			}
			if errors.Is(err, mautrix.MUnknownToken) || errors.Is(err, mautrix.ErrOAuthInvalidGrant) {
				_ = s.handleSessionExpired(ctx)
				return
			}
		}
	}()
	return nil
}

// retryDelay is the wait before the attempt after the nth failure in a row:
// doubling from a second up to half a minute, spread by a fifth either way
// so clients do not all return at once after an outage.
func retryDelay(n int) time.Duration {
	d := retryMax
	if n < 6 {
		d = time.Second << (n - 1)
	}
	return time.Duration(float64(d) * (0.8 + 0.4*rand.Float64()))
}

const retryMax = 30 * time.Second

// SetNetworkOnline takes the system's word on whether a network route
// exists: without one the account is offline at once, and with one again it
// retries at once instead of waiting out the backoff.
func (s *Service) SetNetworkOnline(online bool) {
	if s == nil || s.net == nil {
		return
	}
	changed := online && netproxy.Default().RefreshSystem(context.Background())
	s.setNetworkOnline(online, changed)
}

func (s *Service) setNetworkOnline(online, proxyChanged bool) {
	if s == nil || s.net == nil {
		return
	}
	if s.net.systemOffline.Swap(!online) == !online && !proxyChanged {
		return
	}
	if proxyChanged {
		s.ApplyNetworkProxy()
		return
	}
	s.notify()
	if online {
		s.net.internet.Store(uint32(internetUnknown))
		s.RetryNow()
	}
}

// resumeStaleAfter is how long without a sync answer makes the connection
// suspect when the app comes back, such as after the computer slept.
const resumeStaleAfter = time.Minute

// Resumed checks the connection as the app becomes active: if the system proxy
// changed or the server has not answered a sync for a minute, it resets stale
// connections and retries at once.
func (s *Service) Resumed() {
	if s == nil || s.net == nil {
		return
	}
	changed := netproxy.Default().RefreshSystem(context.Background())
	s.resumed(changed)
}

func (s *Service) resumed(proxyChanged bool) {
	if s == nil {
		return
	}
	s.maybePruneHistoryOnResume()
	if s.net == nil {
		return
	}
	if proxyChanged {
		s.ApplyNetworkProxy()
		return
	}
	last := s.net.lastAnswer.Load()
	if last != 0 && time.Now().UnixNano()-last > int64(resumeStaleAfter) {
		s.RetryNow()
	}
}
