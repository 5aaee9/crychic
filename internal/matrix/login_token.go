// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"crychic/internal/matrix/uia"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/id"

	"crychic/internal/matrix/mxerr"
)

var (
	// ErrLoginTokenUnavailable means the server does not let this account
	// create login tokens.
	ErrLoginTokenUnavailable = errors.New("this account cannot create login codes")
	// ErrLoginTokenRateLimited means the server refused another login token
	// so soon after the last one.
	ErrLoginTokenRateLimited = errors.New("too many login codes requested, try again later")
	// ErrLoginTokenUnsupported means the homeserver does not offer logging in
	// with a token created on another device.
	ErrLoginTokenUnsupported = errors.New("this homeserver does not support login codes")
	// ErrLoginTokenEmpty means no login token was entered.
	ErrLoginTokenEmpty = errors.New("enter a login code")
	// ErrLoginTokenInvalid means the server refused the token: it was
	// mistyped, already used, or expired.
	ErrLoginTokenInvalid = errors.New("the login code is wrong, used, or expired")
)

// LoginToken is a single-use m.login.token that signs another device in to
// this account until ExpiresAt.
type LoginToken struct {
	Token     string
	ExpiresAt time.Time
}

// Remaining returns how long the token is still accepted at now, never
// less than zero.
func (t LoginToken) Remaining(now time.Time) time.Duration {
	return max(t.ExpiresAt.Sub(now), 0)
}

// Expired reports whether the server no longer accepts the token at now.
func (t LoginToken) Expired(now time.Time) bool {
	return t.Token == "" || !now.Before(t.ExpiresAt)
}

type reqGetLoginToken struct {
	Auth any `json:"auth,omitempty"`
}

type respGetLoginToken struct {
	LoginToken  string `json:"login_token"`
	ExpiresInMS int64  `json:"expires_in_ms"`
}

// GenerateLoginToken asks the server for a token another device signs in
// with (POST /login/get_token). The server asks for authentication every
// time, so without auth, or when auth is not enough, it returns a
// *uia.RequiredError.
func (s *Service) GenerateLoginToken(ctx context.Context, auth *uia.Auth) (LoginToken, error) {
	if s.client == nil || s.client.Client == nil || s.client.Account == nil {
		return LoginToken{}, mxerr.ErrClientUnavailable
	}
	return generateLoginToken(ctx, s.client.Client, s.client.Account.UserID, auth, time.Now)
}

func generateLoginToken(ctx context.Context, cli *mautrix.Client, userID id.UserID, auth *uia.Auth, now func() time.Time) (LoginToken, error) {
	// The expiry counts from before the request, so a slow answer never
	// makes the token look valid for longer than the server allows.
	start := now()
	var resp respGetLoginToken
	err := uia.Request(ctx, cli, userID, cli.BuildClientURL("v1", "login", "get_token"), auth, func(authData any) any {
		return &reqGetLoginToken{Auth: authData}
	}, &resp)
	if err != nil {
		return LoginToken{}, classifyLoginTokenError(err)
	}
	if resp.LoginToken == "" || resp.ExpiresInMS <= 0 {
		return LoginToken{}, errors.New("server returned an incomplete login token")
	}
	return LoginToken{
		Token:     resp.LoginToken,
		ExpiresAt: start.Add(time.Duration(resp.ExpiresInMS) * time.Millisecond),
	}, nil
}

func classifyLoginTokenError(err error) error {
	var uia *uia.RequiredError
	if errors.As(err, &uia) {
		return err
	}
	if errors.Is(err, mautrix.MLimitExceeded) {
		return ErrLoginTokenRateLimited
	}
	// The spec answers 400 when the user may not create tokens; servers
	// without the endpoint answer 404 or M_UNRECOGNIZED.
	var httpErr mautrix.HTTPError
	if errors.Is(err, mautrix.MForbidden) || mxerr.IsEndpointUnsupported(err) ||
		(errors.As(err, &httpErr) && httpErr.IsStatus(http.StatusBadRequest)) {
		return ErrLoginTokenUnavailable
	}
	return err
}

// LoginWithToken signs in to a new session with a token another device
// created (the m.login.token flow).
func (s *Service) LoginWithToken(ctx context.Context, info *LoginInfo, token string) error {
	if info == nil || !info.SupportsLoginToken {
		return ErrLoginTokenUnsupported
	}
	token = strings.TrimSpace(token)
	if token == "" {
		return ErrLoginTokenEmpty
	}
	target := newSessionTarget{s}
	if err := target.loginToken(s.log.WithContext(ctx), info.HomeserverURL, token); err != nil {
		// The spec answers 403 M_FORBIDDEN for a token it does not accept.
		if errors.Is(err, mautrix.MForbidden) {
			return ErrLoginTokenInvalid
		}
		return err
	}
	target.finish(ctx)
	return nil
}
