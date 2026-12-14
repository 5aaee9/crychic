// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package providers

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"

	"crychic/internal/netproxy"
	"crychic/internal/translation"
)

const maxResponseBytes = 4 << 20

func providerClient(client *http.Client) *http.Client {
	if client == nil {
		client = http.DefaultClient
	}
	copy := *client
	if copy.Timeout == 0 {
		copy.Timeout = 15 * time.Second
	}
	// Redirect responses are surfaced as failures so request text stays on the selected endpoint.
	copy.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &copy
}

func (provider *httpProvider) openResponse(request *http.Request) (*http.Response, error) {
	response, err := provider.client.Do(request)
	if err != nil {
		if ctxErr := request.Context().Err(); ctxErr != nil {
			return nil, ctxErr
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, context.DeadlineExceeded
		}
		if netproxy.IsProxyError(err) {
			return nil, &translation.Error{Kind: translation.ErrorTemporary, ProviderID: provider.id, Err: errors.New("proxy connection failed")}
		}
		// net/http errors can contain request URLs and server diagnostics.
		return nil, &translation.Error{Kind: translation.ErrorTemporary, ProviderID: provider.id, Err: errors.New("translation transport failed")}
	}
	if response == nil {
		return nil, &translation.Error{Kind: translation.ErrorTemporary, ProviderID: provider.id, Err: errors.New("empty translation response")}
	}
	if response.StatusCode != http.StatusOK {
		defer response.Body.Close()
		if response.StatusCode == http.StatusProxyAuthRequired {
			return nil, &translation.Error{Kind: translation.ErrorTemporary, ProviderID: provider.id, StatusCode: response.StatusCode, Err: errors.New("proxy authentication failed")}
		}
		kind := translation.ErrorResponse
		switch {
		case response.StatusCode == http.StatusTooManyRequests:
			kind = translation.ErrorRateLimited
		case response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden:
			kind = translation.ErrorUnavailable
		case response.StatusCode >= 500:
			kind = translation.ErrorTemporary
		}
		if provider.requiresCredentials() || provider.kind() == DeepLXID || isLLMKind(provider.kind()) {
			if response.StatusCode == 401 || response.StatusCode == 403 {
				kind = translation.ErrorCredentials
			}
			if response.StatusCode == 456 {
				kind = translation.ErrorQuota
			}
			if response.StatusCode == 400 {
				kind = translation.ErrorInvalidRequest
			}
			body, _ := io.ReadAll(io.LimitReader(response.Body, 64<<10))
			kind = provider.cloudErrorKind(body, kind)
		}
		return nil, &translation.Error{Kind: kind, ProviderID: provider.id, StatusCode: response.StatusCode, RetryAfter: parseRetryAfter(response.Header.Get("Retry-After"), time.Now())}
	}
	return response, nil
}

func (provider *httpProvider) send(request *http.Request) ([]byte, error) {
	response, err := provider.openResponse(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes+1))
	if err != nil {
		if ctxErr := request.Context().Err(); ctxErr != nil {
			return nil, ctxErr
		}
		return nil, &translation.Error{Kind: translation.ErrorTemporary, ProviderID: provider.id, Err: errors.New("read translation response failed")}
	}
	if len(body) > maxResponseBytes {
		return nil, provider.responseError("translation response exceeds size limit")
	}
	return body, nil
}

func parseRetryAfter(value string, now time.Time) time.Duration {
	if seconds, err := strconv.ParseInt(value, 10, 64); err == nil {
		// Clamp before multiplication to avoid overflow from untrusted headers.
		return time.Duration(min(max(seconds, 0), 24*60*60)) * time.Second
	}
	if deadline, err := http.ParseTime(value); err == nil {
		return min(max(deadline.Sub(now), 0), 24*time.Hour)
	}
	return 0
}

func (provider *httpProvider) responseError(message string) error {
	return &translation.Error{Kind: translation.ErrorResponse, ProviderID: provider.id, Err: errors.New(message)}
}
