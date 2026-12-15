// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package hicli

import (
	"errors"
	"fmt"
	"net/http"
	"testing"

	"maunium.net/go/mautrix"
)

func TestIsTransientRequestError(t *testing.T) {
	status := func(code int) error {
		return fmt.Errorf("failed to fetch key from server: %w", mautrix.HTTPError{Response: &http.Response{StatusCode: code}})
	}
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{"network", mautrix.HTTPError{WrappedError: errors.New("connection refused")}, true},
		{"unknown", errors.New("database is locked"), true},
		{"rate limited", status(http.StatusTooManyRequests), true},
		{"server error", status(http.StatusBadGateway), true},
		{"not in backup", status(http.StatusNotFound), false},
		{"forbidden", status(http.StatusForbidden), false},
		{"bad backup entry", fmt.Errorf("%w: failed to decrypt key: %w", errBackupKeyUnusable, errors.New("bad mac")), false},
	} {
		if got := isTransientRequestError(tc.err); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}
