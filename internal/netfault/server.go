// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package netfault

import (
	"io"
	"math/rand/v2"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// faultTransport charges a link's latency on each request and, when the
// server preset asks, answers the request itself instead of the server.
type faultTransport struct {
	store *Store
	base  http.RoundTripper
}

// WrapClient applies the simulation of s to c: link impairments on its
// connections and latency on its requests, and server faults on its
// responses. Call it only on clients that talk to the homeserver, so the
// connectivity probe still tells a bad server from a missing network. It is
// idempotent.
func (s *Store) WrapClient(c *http.Client) {
	if c == nil {
		return
	}
	if ft, ok := c.Transport.(*faultTransport); ok {
		ft.store = s
		if base := BaseTransport(c); base != nil {
			s.WrapTransport(base)
		}
		return
	}
	base := c.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	if tp, ok := base.(*http.Transport); ok {
		s.WrapTransport(tp)
	}
	c.Transport = &faultTransport{store: s, base: base}
}

func (t *faultTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	cfg := t.store.Get()
	prof := linkFor(cfg.Connection)
	if prof.rtt > 0 {
		wait := prof.rtt
		if prof.jitter > 0 {
			wait += time.Duration(rand.Int64N(int64(prof.jitter) + 1))
		}
		timer := time.NewTimer(wait)
		select {
		case <-timer.C:
		case <-req.Context().Done():
			timer.Stop()
			return nil, req.Context().Err()
		}
	}
	switch cfg.Server {
	case ServerRateLimited:
		return syntheticResponse(req, http.StatusTooManyRequests, "Too Many Requests",
			map[string]string{"Retry-After": "30"},
			`{"errcode":"M_LIMIT_EXCEEDED","error":"Too Many Requests","retry_after_ms":30000}`), nil
	case ServerFailing:
		return syntheticResponse(req, http.StatusServiceUnavailable, "Service Unavailable", nil,
			`{"errcode":"M_UNKNOWN","error":"Service Unavailable"}`), nil
	case ServerGarbled:
		return syntheticResponse(req, http.StatusOK, "OK", nil,
			`{"next_batch":"simulated","rooms":{"join":`), nil
	case ServerSilent:
		return t.silence(req)
	}
	return t.real(req)
}

func (t *faultTransport) real(req *http.Request) (*http.Response, error) {
	if t.base == nil {
		return http.DefaultTransport.RoundTrip(req)
	}
	return t.base.RoundTrip(req)
}

// silence leaves the request unanswered, which is how an unresponsive
// server looks, until the request is cancelled or the simulation ends. The
// body stays unread so the real request can still be made afterwards.
func (t *faultTransport) silence(req *http.Request) (*http.Response, error) {
	for {
		select {
		case <-req.Context().Done():
			return nil, req.Context().Err()
		case <-t.store.Changed():
			if t.store.Get().Server != ServerSilent {
				return t.real(req)
			}
		}
	}
}

func (t *faultTransport) CloseIdleConnections() {
	if c, ok := t.base.(interface{ CloseIdleConnections() }); ok {
		c.CloseIdleConnections()
	}
}

// syntheticResponse answers req the way a misbehaving server would, without
// sending it anywhere.
func syntheticResponse(req *http.Request, code int, status string, header map[string]string, body string) *http.Response {
	if req.Body != nil {
		_ = req.Body.Close()
	}
	h := make(http.Header, len(header)+1)
	for k, v := range header {
		h.Set(k, v)
	}
	h.Set("Content-Type", "application/json")
	return &http.Response{
		Status:        strconv.Itoa(code) + " " + status,
		StatusCode:    code,
		Proto:         "HTTP/1.1",
		ProtoMajor:    1,
		ProtoMinor:    1,
		Header:        h,
		Body:          io.NopCloser(strings.NewReader(body)),
		ContentLength: int64(len(body)),
		Request:       req,
	}
}

// BaseTransport returns the *http.Transport carrying c's requests, looking
// through the simulation wrapper, or nil when c's transport is not one.
func BaseTransport(c *http.Client) *http.Transport {
	if c == nil {
		return nil
	}
	if ft, ok := c.Transport.(*faultTransport); ok {
		tp, _ := ft.base.(*http.Transport)
		return tp
	}
	tp, _ := c.Transport.(*http.Transport)
	return tp
}

// WrapTransport impairs every connection tp makes with the active
// simulation. Transports cloned from tp inherit the impaired dial.
func WrapTransport(tp *http.Transport) { defaultStore.WrapTransport(tp) }

// WrapDefaultTransport impairs connections that leave http.DefaultTransport
// as their transport, which clients with a nil Transport use.
func WrapDefaultTransport() {
	if tp, ok := http.DefaultTransport.(*http.Transport); ok {
		defaultStore.WrapTransport(tp)
	}
}

// WrapClient applies the active simulation to c.
func WrapClient(c *http.Client) { defaultStore.WrapClient(c) }
