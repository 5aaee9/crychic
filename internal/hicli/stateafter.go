// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package hicli

import (
	"context"
	"net/http"
	"strings"
)

type stateAfterContextKey struct{}

// withStateAfter marks the requests of the /sync loop. mautrix builds them
// itself and has no option to ask for state_after, so addStateAfterParam adds
// it on the way out.
func withStateAfter(ctx context.Context) context.Context {
	return context.WithValue(ctx, stateAfterContextKey{}, true)
}

// addStateAfterParam asks for state_after (MSC4222) on a marked /sync request.
// A server without support ignores the parameter and sends state as before;
// processStateAndTimeline handles either answer per room.
func addStateAfterParam(req *http.Request) {
	if req.Method != http.MethodGet || !strings.HasSuffix(req.URL.Path, "/v3/sync") {
		return
	}
	if on, _ := req.Context().Value(stateAfterContextKey{}).(bool); !on {
		return
	}
	query := req.URL.Query()
	query.Set("use_state_after", "true")
	req.URL.RawQuery = query.Encode()
}
