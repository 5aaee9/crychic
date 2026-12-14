// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package netfault

import (
	"context"
	"math/rand/v2"
	"net"
	"net/http"
	"reflect"
	"sync"
	"syscall"
	"time"
)

// DialFunc dials a new connection, as net.Dialer.DialContext does.
type DialFunc func(ctx context.Context, network, addr string) (net.Conn, error)

// linkProfile is what a connection preset does to a link. Latency is charged
// per request by the transport, because HTTP/2 multiplexes many requests
// over one connection and a per-turn delay would charge the round trip for
// every interleaved frame.
type linkProfile struct {
	rtt      time.Duration
	jitter   time.Duration
	txRate   float64 // bytes per second from the client
	rxRate   float64 // bytes per second to the client
	lossRate float64 // chance per lossUnit bytes that the connection resets
	dialFail float64 // chance that a dial fails outright
}

// lossUnit is the traffic the loss chance is measured over, so loss does
// not depend on how the stream happens to be chunked.
const (
	lossUnit      = 32 << 10
	maxWriteChunk = 32 << 10
)

func linkFor(c Connection) linkProfile {
	switch c {
	case ConnectionSlow:
		return linkProfile{rtt: 300 * time.Millisecond, jitter: 80 * time.Millisecond, txRate: 96 << 10, rxRate: 384 << 10}
	case ConnectionVerySlow:
		return linkProfile{rtt: 900 * time.Millisecond, jitter: 200 * time.Millisecond, txRate: 16 << 10, rxRate: 48 << 10}
	case ConnectionLossy:
		return linkProfile{rtt: 120 * time.Millisecond, jitter: 80 * time.Millisecond, txRate: 256 << 10, rxRate: 1 << 20, lossRate: 0.02, dialFail: 0.1}
	}
	return linkProfile{}
}

// dialFault is the dialer the Store wraps a base dial with.
type dialFault struct {
	store *Store
	base  DialFunc
}

func (d *dialFault) dial(ctx context.Context, network, addr string) (net.Conn, error) {
	prof := linkFor(d.store.Get().Connection)
	if prof == (linkProfile{}) {
		return d.base(ctx, network, addr)
	}
	if prof.dialFail > 0 && rand.Float64() < prof.dialFail {
		return nil, &net.OpError{Op: "dial", Net: network, Addr: nil, Err: syscall.ECONNRESET}
	}
	conn, err := d.base(ctx, network, addr)
	if err != nil {
		return nil, err
	}
	return newImpairConn(conn, prof), nil
}

// WrapDial returns dial carrying the link impairments of s on every
// connection it makes. A nil dial dials as net.Dialer does. A dial that is
// already impaired is returned unchanged.
func (s *Store) WrapDial(dial DialFunc) DialFunc {
	if dial == nil {
		d := &net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}
		dial = d.DialContext
	}
	if isImpairedDial(dial) {
		return dial
	}
	return (&dialFault{store: s, base: dial}).dial
}

var dialFaultCode = reflect.ValueOf((&dialFault{}).dial).Pointer()

// isImpairedDial reports whether dial is a dialFault's method value, which
// keeps a transport cloned from an impaired one from paying twice.
func isImpairedDial(dial DialFunc) bool {
	return reflect.ValueOf(dial).Pointer() == dialFaultCode
}

// WrapDial returns dial carrying the active simulation's link impairments.
func WrapDial(dial DialFunc) DialFunc { return defaultStore.WrapDial(dial) }

// WrapTransport impairs every connection tp makes. Transports cloned from
// tp inherit the impaired dial.
func (s *Store) WrapTransport(tp *http.Transport) {
	if tp == nil {
		return
	}
	tp.DialContext = s.WrapDial(tp.DialContext)
}

// impairConn throttles a connection to a link's bandwidth and resets it
// where the link loses packets.
type impairConn struct {
	net.Conn
	prof linkProfile
	rnd  *rand.Rand

	tx, rx    throttle
	mu        sync.Mutex
	closed    chan struct{}
	closeOnce sync.Once
}

// throttle is a virtual finish time: the moment the link will have carried
// everything asked of it so far.
type throttle struct {
	rate float64 // bytes per second
	free time.Time
}

func newImpairConn(conn net.Conn, prof linkProfile) net.Conn {
	return &impairConn{
		Conn:   conn,
		prof:   prof,
		rnd:    rand.New(rand.NewPCG(rand.Uint64(), rand.Uint64())),
		tx:     throttle{rate: prof.txRate},
		rx:     throttle{rate: prof.rxRate},
		closed: make(chan struct{}),
	}
}

func (c *impairConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if n > 0 {
		if cerr := c.charge(&c.rx, n); cerr != nil {
			return n, err
		}
		if c.lost(n) {
			return 0, c.reset()
		}
	}
	return n, err
}

func (c *impairConn) Write(p []byte) (int, error) {
	total := 0
	for len(p) > 0 {
		chunk := p
		if len(chunk) > maxWriteChunk {
			chunk = chunk[:maxWriteChunk]
		}
		if c.lost(len(chunk)) {
			return total, c.reset()
		}
		if err := c.charge(&c.tx, len(chunk)); err != nil {
			return total, err
		}
		n, err := c.Conn.Write(chunk)
		total += n
		if err != nil {
			return total, err
		}
		p = p[n:]
	}
	return total, nil
}

func (c *impairConn) Close() error {
	c.closeOnce.Do(func() { close(c.closed) })
	return c.Conn.Close()
}

// charge waits until the link has carried n more bytes.
func (c *impairConn) charge(t *throttle, n int) error {
	if t.rate <= 0 {
		return nil
	}
	c.mu.Lock()
	now := time.Now()
	if t.free.Before(now) {
		t.free = now
	}
	t.free = t.free.Add(time.Duration(float64(n) / t.rate * float64(time.Second)))
	wait := t.free.Sub(now)
	c.mu.Unlock()
	return c.sleep(wait)
}

// lost reports whether the link drops the connection over n bytes.
func (c *impairConn) lost(n int) bool {
	if c.prof.lossRate <= 0 {
		return false
	}
	c.mu.Lock()
	v := c.rnd.Float64()
	c.mu.Unlock()
	return v < c.prof.lossRate*float64(n)/lossUnit
}

// reset drops the connection the way a broken link would.
func (c *impairConn) reset() error {
	_ = c.Close()
	return &net.OpError{Op: "read", Net: "tcp", Err: syscall.ECONNRESET}
}

func (c *impairConn) sleep(d time.Duration) error {
	if d <= 0 {
		return nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-c.closed:
		return net.ErrClosed
	}
}
