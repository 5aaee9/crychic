// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"

	"github.com/nsgo-dev/nsgo/core"

	"crychic/internal/matrix"
)

// authBrowser returns how cx's platform shows a server's sign-in page: in the
// user's browser, or on iOS in the system's sign-in session. iOS suspends
// Crychic while a browser is in front, so nothing would answer on the loopback
// address the browser comes back to.
func (a *App) authBrowser(cx *core.Scope) matrix.AuthBrowser {
	if cx.Env().OS() == core.OSIOS {
		return matrix.AuthBrowser{Session: a.signInSession}
	}
	return matrix.AuthBrowser{Open: func(pageURL string) {
		cx.Post(func() { cx.OpenURL(pageURL, nil) })
	}}
}

// signInSession implements matrix.AuthBrowser's Session. It runs under the root
// scope, so a sign-in cancelled by leaving its view still closes the session.
func (a *App) signInSession(ctx context.Context, pageURL, path string) (string, error) {
	type result struct {
		callback string
		err      error
	}
	done := make(chan result, 1)
	var closeSession func()
	a.postToRoot(func(cx *core.Scope) {
		if ctx.Err() != nil {
			return
		}
		closeSession = cx.AuthSession(
			func(string) string { return pageURL },
			core.AuthSessionOptions{Scheme: matrix.AuthRedirectScheme, Path: path},
			func(callback string, err error) { done <- result{callback, err} },
		)
	})
	select {
	case res := <-done:
		if errors.Is(res.err, core.AuthCancelled) {
			return "", context.Canceled
		}
		return res.callback, res.err
	case <-ctx.Done():
		a.postToRoot(func(*core.Scope) {
			if closeSession != nil {
				closeSession()
			}
		})
		return "", ctx.Err()
	}
}
