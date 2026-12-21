// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package netfault

import (
	"context"
	"errors"
	"io"
	"net"
	"syscall"
	"testing"
	"testing/synctest"
	"time"
)

// tcpPair returns the two ends of a real local TCP connection.
func tcpPair(t *testing.T) (net.Conn, net.Conn) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()
	accepted := make(chan net.Conn, 1)
	go func() {
		c, _ := ln.Accept()
		accepted <- c
	}()
	client, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	server := <-accepted
	t.Cleanup(func() { client.Close(); server.Close() })
	return client, server
}

// pipeDial returns a dial whose connections are one end of a fresh TCP pair.
func pipeDial(t *testing.T) DialFunc {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		client, server := tcpPair(t)
		go func() { io.Copy(io.Discard, server) }()
		return client, nil
	}
}

func TestWrapDialAppliesLink(t *testing.T) {
	store := NewStore()
	base := pipeDial(t)
	dial := store.WrapDial(base)

	conn, err := dial(t.Context(), "tcp", "example.org:443")
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()
	if _, ok := conn.(*impairConn); ok {
		t.Fatal("off link still wraps the connection")
	}

	store.Set(Config{Connection: ConnectionSlow})
	conn2, err := dial(t.Context(), "tcp", "example.org:443")
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn2.Close()
	if _, ok := conn2.(*impairConn); !ok {
		t.Fatalf("slow link returned %T, want *impairConn", conn2)
	}
}

func TestWrapDialIsIdempotent(t *testing.T) {
	store := NewStore()
	store.Set(Config{Connection: ConnectionSlow})
	dial := store.WrapDial(store.WrapDial(pipeDial(t)))
	conn, err := dial(t.Context(), "tcp", "example.org:443")
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()
	impaired, ok := conn.(*impairConn)
	if !ok {
		t.Fatalf("got %T, want *impairConn", conn)
	}
	if _, nested := impaired.Conn.(*impairConn); nested {
		t.Fatal("dial is wrapped twice")
	}
}

func TestImpairConnThrottlesWrites(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client, server := net.Pipe()
		defer server.Close()
		go io.Copy(io.Discard, server)
		conn := newImpairConn(client, linkProfile{txRate: 64 << 10})
		defer conn.Close()

		payload := make([]byte, 16<<10)
		start := time.Now()
		if _, err := conn.Write(payload); err != nil {
			t.Fatalf("write: %v", err)
		}
		elapsed := time.Since(start)
		want := 16 << 10 * time.Second / (64 << 10)
		if elapsed != want {
			t.Fatalf("write of 16 KiB at 64 KiB/s took %v, want %v", elapsed, want)
		}
	})
}

func TestImpairConnThrottlesReads(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client, server := net.Pipe()
		defer server.Close()
		conn := newImpairConn(client, linkProfile{rxRate: 128 << 10})
		defer conn.Close()
		go func() {
			payload := make([]byte, 8<<10)
			_, _ = server.Write(payload)
		}()

		buf := make([]byte, 8<<10)
		start := time.Now()
		n := 0
		for n < len(buf) {
			got, err := conn.Read(buf[n:])
			if err != nil {
				t.Fatalf("read: %v", err)
			}
			n += got
		}
		elapsed := time.Since(start)
		want := 8 << 10 * time.Second / (128 << 10)
		if elapsed != want {
			t.Fatalf("read of 8 KiB at 128 KiB/s took %v, want %v", elapsed, want)
		}
	})
}

func TestImpairConnResetsOnLoss(t *testing.T) {
	client, server := tcpPair(t)
	go io.Copy(io.Discard, server)
	conn := newImpairConn(client, linkProfile{lossRate: 1e9})
	defer conn.Close()

	_, err := conn.Write([]byte("hello"))
	if !errors.Is(err, syscall.ECONNRESET) {
		t.Fatalf("lossy write error = %v, want ECONNRESET", err)
	}
}

func TestLossyDialFailsSometimes(t *testing.T) {
	store := NewStore()
	store.Set(Config{Connection: ConnectionLossy})
	base := func(ctx context.Context, network, addr string) (net.Conn, error) {
		c, s := net.Pipe()
		_ = s.Close()
		return c, nil
	}
	dial := store.WrapDial(base)
	var failures, ok int
	for range 400 {
		conn, err := dial(t.Context(), "tcp", "example.org:443")
		if err != nil {
			if !errors.Is(err, syscall.ECONNRESET) {
				t.Fatalf("dial error = %v, want ECONNRESET", err)
			}
			failures++
			continue
		}
		ok++
		conn.Close()
	}
	if failures == 0 || ok == 0 {
		t.Fatalf("lossy dial: %d failures, %d successes, want both", failures, ok)
	}
}
