// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package netproxy

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"sync/atomic"
	"time"

	"crychic/internal/config"
)

type TestErrorKind string

const (
	TestErrNone          TestErrorKind = ""
	TestErrInvalidConfig TestErrorKind = "invalid configuration"
	TestErrProxyAuth     TestErrorKind = "proxy authentication failed"
	TestErrProxyConnect  TestErrorKind = "proxy connection failed"
	TestErrTimeout       TestErrorKind = "connection timed out"
	TestErrTLS           TestErrorKind = "TLS failed"
	TestErrUnreachable   TestErrorKind = "target unreachable"
)

type TestResult struct {
	OK         bool
	StatusCode int
	Latency    time.Duration
	Route      EffectiveRoute
	Err        error
	ErrKind    TestErrorKind
}

func TestConnection(ctx context.Context, prefs config.ProxyPrefs, password, targetURL string, opts ...Option) TestResult {
	if err := prefs.Validate(); err != nil {
		return TestResult{ErrKind: TestErrInvalidConfig, Err: err}
	}
	if targetURL == "" {
		targetURL = "https://matrix.org/_matrix/client/versions"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil || req.URL.Hostname() == "" || (req.URL.Scheme != "http" && req.URL.Scheme != "https") {
		return TestResult{ErrKind: TestErrInvalidConfig, Err: errors.New("invalid target URL")}
	}
	r := NewRouter(opts...)
	r.Apply(prefs, password)
	result := TestResult{Route: r.EffectiveRoute(targetURL)}
	tp := CloneDefaultTransport()
	tp.Proxy = r.Proxy
	tp.DisableKeepAlives = true
	// Transport drops the CONNECT status code when it returns a tunnel error.
	var tunnelFailure atomic.Int32
	tp.OnProxyConnectResponse = func(_ context.Context, _ *url.URL, _ *http.Request, resp *http.Response) error {
		if resp.StatusCode != http.StatusOK {
			tunnelFailure.Store(int32(resp.StatusCode))
		}
		return nil
	}
	defer tp.CloseIdleConnections()
	client := &http.Client{Transport: tp, Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	start := time.Now()
	resp, err := client.Do(req)
	result.Latency = time.Since(start)
	if err != nil {
		result.StatusCode = int(tunnelFailure.Load())
		switch result.StatusCode {
		case http.StatusProxyAuthRequired:
			result.ErrKind = TestErrProxyAuth
		case 0:
			result.ErrKind = classify(err)
		default:
			result.ErrKind = TestErrProxyConnect
		}
	} else if resp == nil {
		result.ErrKind = TestErrUnreachable
	} else {
		resp.Body.Close()
		result.StatusCode = resp.StatusCode
		switch {
		case resp.StatusCode >= 200 && resp.StatusCode < 400:
			result.OK = true
			return result
		case resp.StatusCode == 407:
			result.ErrKind = TestErrProxyAuth
		default:
			result.ErrKind = TestErrUnreachable
		}
	}
	// Transport errors can include credentials or arbitrary proxy response text.
	result.Err = errors.New(string(result.ErrKind))
	return result
}
