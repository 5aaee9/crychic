// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package media

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"crychic/internal/mediacodec"
)

type mediaFetchResult struct {
	data     []byte
	mimeType string
	status   int
	noStore  bool
	backoff  time.Duration
	// hasRetryAfter is set when a 429 response carried a valid Retry-After header.
	hasRetryAfter bool
	// network is set when the connection failed rather than the server
	// answering, so the failure may pass once the connection returns.
	network bool
}

// fetchMediaURL downloads reqURL into memory. expectedSize and
// onProgress serve the file-download path (Content-Length mostly
// unknown); pass 0 and nil for plain media fetches.
func (m *Manager) fetchMediaURL(ctx context.Context, client *http.Client, reqURL, token string, maxBytes, expectedSize int64, onProgress func(downloaded, total int64)) mediaFetchResult {
	for attempt := 0; attempt < 2; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
		if err != nil {
			return mediaFetchResult{backoff: transientBackoff}
		}
		req.Header.Set("Authorization", "Bearer "+token)

		resp, err := client.Do(req)
		if err != nil || resp == nil {
			return mediaFetchResult{backoff: transientBackoff, network: true}
		}

		if resp.StatusCode == http.StatusUnauthorized && attempt == 0 {
			_ = resp.Body.Close()
			if newToken, ok := m.refreshToken(ctx, token); ok && newToken != "" && newToken != token {
				token = newToken
				continue
			}
			return mediaFetchResult{
				status:  resp.StatusCode,
				backoff: backoffForHTTPStatus(resp.StatusCode, resp.Header.Get("Retry-After")),
			}
		}

		defer func() { _ = resp.Body.Close() }()

		if resp.StatusCode != http.StatusOK {
			ra := resp.Header.Get("Retry-After")
			_, hasRA := parseRetryAfter(ra)
			return mediaFetchResult{
				status:        resp.StatusCode,
				backoff:       backoffForHTTPStatus(resp.StatusCode, ra),
				hasRetryAfter: resp.StatusCode == http.StatusTooManyRequests && hasRA,
			}
		}

		total := resp.ContentLength
		if total <= 0 {
			total = expectedSize
		}
		var buf bytes.Buffer
		if total > 0 && total <= maxBytes {
			buf.Grow(int(total))
		}
		counter := &progressWriter{w: &buf, total: max(total, 0), onProgress: onProgress}
		if _, err := io.Copy(counter, io.LimitReader(resp.Body, maxBytes)); err != nil || counter.written == 0 {
			return mediaFetchResult{status: resp.StatusCode, backoff: transientBackoff, network: err != nil}
		}
		counter.finish()
		data := buf.Bytes()
		mime := resp.Header.Get("Content-Type")
		if mime == "" {
			mime = mediacodec.SniffMIME(data)
		}
		cc := strings.ToLower(resp.Header.Get("Cache-Control"))
		return mediaFetchResult{
			data:     data,
			mimeType: mime,
			status:   resp.StatusCode,
			noStore:  strings.Contains(cc, "no-store"),
		}
	}
	return mediaFetchResult{backoff: transientBackoff}
}

func backoffForHTTPStatus(status int, retryAfterHeader string) time.Duration {
	switch status {
	case http.StatusNotFound, http.StatusGone, http.StatusForbidden:
		return permanentBackoff
	case http.StatusTooManyRequests:
		if d, ok := parseRetryAfter(retryAfterHeader); ok {
			if d < 5*time.Second {
				d = 5 * time.Second
			}
			if d > 5*time.Minute {
				d = 5 * time.Minute
			}
			return d
		}
		return transientBackoff
	default:
		return transientBackoff
	}
}

// parseRetryAfter parses a Retry-After header value, either delay-seconds
// or an HTTP-date, per RFC 9110 section 10.2.3.
func parseRetryAfter(v string) (time.Duration, bool) {
	v = strings.TrimSpace(v)
	if secs, err := strconv.Atoi(v); err == nil {
		if secs <= 0 {
			return 0, false
		}
		return time.Duration(secs) * time.Second, true
	}
	if t, err := http.ParseTime(v); err == nil {
		if d := time.Until(t); d > 0 {
			return d, true
		}
	}
	return 0, false
}

func (f failedFetch) error() error {
	if f.err != nil {
		return f.err
	}
	return ErrMediaBackoff
}

func transientRetryDelay(attempts int) time.Duration {
	if attempts <= 1 {
		return transientRetryBackoffs[0]
	}
	idx := attempts - 1
	if idx >= len(transientRetryBackoffs) {
		idx = len(transientRetryBackoffs) - 1
	}
	return transientRetryBackoffs[idx]
}

func (m *Manager) markFailed(key string, backoff time.Duration) {
	m.setFailed(key, backoff, nil, false, false)
}

func (m *Manager) markFailedWithErr(key string, backoff time.Duration, err error) {
	m.setFailed(key, backoff, err, false, false)
}

// markNetworkFailed records a failure of the connection itself, which
// ClearTransientFailures drops once the connection returns.
func (m *Manager) markNetworkFailed(key string, backoff time.Duration) {
	m.setFailed(key, backoff, nil, true, true)
}

// recordDownloadFailure classifies an empty media download result and records
// an escalating backoff for recoverable failures (network errors, 5xx, 429).
func (m *Manager) recordDownloadFailure(key string, res mediaFetchResult) {
	switch {
	case res.network || (res.status >= http.StatusInternalServerError && res.status <= 599):
		attempts := m.nextFailAttempt(key)
		m.setFailed(key, transientRetryDelay(attempts), nil, true, true)
	case res.status == http.StatusTooManyRequests:
		attempts := m.nextFailAttempt(key)
		delay := transientRetryDelay(attempts)
		if res.hasRetryAfter && res.backoff > 0 {
			delay = res.backoff
		}
		m.setFailed(key, delay, nil, false, true)
	case res.status == http.StatusNotFound || res.status == http.StatusGone || res.status == http.StatusForbidden || res.status == http.StatusBadRequest:
		m.setFailed(key, permanentBackoff, nil, false, false)
	default:
		m.setFailed(key, res.backoff, nil, false, false)
	}
}

func (m *Manager) nextFailAttempt(key string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failAttempts == nil {
		m.failAttempts = make(map[string]int)
	}
	if len(m.failAttempts) >= maxFailedEntries {
		clear(m.failAttempts)
	}
	m.failAttempts[key]++
	return m.failAttempts[key]
}

func (m *Manager) setFailed(key string, backoff time.Duration, err error, transient, retryable bool) {
	if backoff <= 0 {
		backoff = transientBackoff
	}
	now := time.Now()
	m.mu.Lock()
	if len(m.failed) >= maxFailedEntries {
		// Prune expired entries first; if still at cap, clear the table.
		for k, v := range m.failed {
			if now.After(v.retryAfter) {
				delete(m.failed, k)
				delete(m.failAttempts, k)
			}
		}
		if len(m.failed) >= maxFailedEntries {
			clear(m.failed)
			clear(m.failAttempts)
		}
	}
	m.failed[key] = failedFetch{retryAfter: now.Add(backoff), err: err, transient: transient, retryable: retryable}
	m.mu.Unlock()
}

// ClearTransientFailures lets media that failed for a passing reason load
// again at once. The connection calls it when it recovers, so pictures that
// failed while offline or hit a transient 5xx do not wait out their backoff.
func (m *Manager) ClearTransientFailures() {
	if m == nil {
		return
	}
	m.mu.Lock()
	for k, v := range m.failed {
		if v.transient {
			delete(m.failed, k)
			delete(m.failAttempts, k)
		}
	}
	m.mu.Unlock()
	m.retryGen.Add(1)
}
