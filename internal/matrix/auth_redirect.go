// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"time"

	"maunium.net/go/mautrix/oauth"
)

// AuthRedirectScheme is the URI scheme of the redirects a system sign-in
// session catches, and the mobile apps' ID. Servers only accept one that starts
// with the reversed host of the client's ClientURI, and no authority after it.
const AuthRedirectScheme = "moe.crychic.app"

// AuthBrowser shows a server's sign-in page to the user. One field is set.
type AuthBrowser struct {
	// Open shows the page in the user's browser, which the server then sends to
	// a loopback address.
	Open func(pageURL string)
	// Session shows the page in the system's sign-in session and returns the
	// AuthRedirectScheme address with this path that the server redirects to.
	// It returns context.Canceled when the user closes the session.
	Session func(ctx context.Context, pageURL, path string) (callback string, err error)
}

// authAnswer is how the server ended a sign-in: with an authorization code or
// login token, or with an error.
type authAnswer struct {
	value string
	err   error
}

// authAnswerReader reads the server's answer from a redirect's query. problem
// says why the redirect does not answer this sign-in.
type authAnswerReader func(q url.Values, cb AuthCallbackCopy) (answer authAnswer, problem string)

// authRedirect catches the server's redirect at the end of a browser sign-in.
type authRedirect interface {
	// uri is the address the server redirects to.
	uri() string
	// client describes Crychic as an OAuth client with this redirect.
	client() oauth.ClientMetadata
	// wait shows pageURL and returns the value the server answers with.
	wait(ctx context.Context, pageURL string, read authAnswerReader) (string, error)
	close()
}

func newAuthRedirect(browser AuthBrowser, path string, copyFn func(acceptLang string) AuthCallbackCopy) (authRedirect, error) {
	if browser.Session != nil {
		return sessionRedirect{session: browser.Session, path: path, copyFn: copyFn}, nil
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("start local callback server: %w", err)
	}
	return loopbackRedirect{ln: ln, open: browser.Open, path: path, copyFn: copyFn}, nil
}

// loopbackRedirect serves the page the user's browser ends up on.
type loopbackRedirect struct {
	ln     net.Listener
	open   func(pageURL string)
	path   string
	copyFn func(acceptLang string) AuthCallbackCopy
}

func (r loopbackRedirect) uri() string { return "http://" + r.ln.Addr().String() + r.path }
func (r loopbackRedirect) close()      { _ = r.ln.Close() }

func (r loopbackRedirect) client() oauth.ClientMetadata {
	meta := crychicClientMetadata()
	meta.RedirectURIs = []string{loopbackRedirectURI}
	return meta
}

func (r loopbackRedirect) wait(ctx context.Context, pageURL string, read authAnswerReader) (string, error) {
	answers := make(chan authAnswer, 1)
	mux := http.NewServeMux()
	mux.HandleFunc(r.path, func(w http.ResponseWriter, req *http.Request) {
		cb := resolveAuthCallbackCopy(r.copyFn, req)
		answer, problem := read(req.URL.Query(), cb)
		switch {
		case problem != "":
			// Any page can send the browser here, so keep waiting for the server.
			writeCallbackHTML(w, cb, false, problem)
			return
		case answer.err != nil:
			writeCallbackHTML(w, cb, false, cb.Cancelled(answer.err.Error()))
		default:
			writeCallbackHTML(w, cb, true, cb.Success)
		}
		select {
		case answers <- answer:
		default:
		}
	})

	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(r.ln) }()
	r.open(pageURL)

	select {
	case <-ctx.Done():
		_ = srv.Close()
		return "", ctx.Err()
	case answer := <-answers:
		// Give the browser a moment to finish reading the page.
		time.AfterFunc(150*time.Millisecond, func() { _ = srv.Close() })
		return answer.value, answer.err
	}
}

// sessionRedirect hears the redirect from the system's sign-in session.
type sessionRedirect struct {
	session func(ctx context.Context, pageURL, path string) (string, error)
	path    string
	copyFn  func(acceptLang string) AuthCallbackCopy
}

func (r sessionRedirect) uri() string { return AuthRedirectScheme + ":" + r.path }
func (r sessionRedirect) close()      {}

// client gives Crychic's own site as its home page, which AuthRedirectScheme
// follows from. It leaves the logo out: servers refuse one that is on neither
// that host nor a subdomain of it, and Crychic's is on GitHub.
func (r sessionRedirect) client() oauth.ClientMetadata {
	meta := crychicClientMetadata()
	meta.RedirectURIs = []string{r.uri()}
	meta.ClientURI, meta.LogoURI = "https://crychic.moe", ""
	return meta
}

func (r sessionRedirect) wait(ctx context.Context, pageURL string, read authAnswerReader) (string, error) {
	callback, err := r.session(ctx, pageURL, r.path)
	if err != nil {
		return "", err
	}
	cb := resolveAuthCallbackCopy(r.copyFn, nil)
	u, err := url.Parse(callback)
	if err != nil || u.Scheme != AuthRedirectScheme || u.Path != r.path {
		// The address may hold a code or token, so keep it out of the error.
		return "", errors.New(cb.StateMismatch)
	}
	answer, problem := read(u.Query(), cb)
	if problem != "" {
		// The session has closed, so no other redirect can follow.
		return "", errors.New(problem)
	}
	return answer.value, answer.err
}
