// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"errors"
	"net/http"
	"time"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/id"
)

var (
	// ErrLoginTokenUnavailable means the server does not let this account
	// create login tokens.
	ErrLoginTokenUnavailable = errors.New("this account cannot create login codes")
	// ErrLoginTokenRateLimited means the server refused another login token
	// so soon after the last one.
	ErrLoginTokenRateLimited = errors.New("too many login codes requested, try again later")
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
// *UIARequiredError.
func (s *Service) GenerateLoginToken(ctx context.Context, auth *UIAuth) (LoginToken, error) {
	if s.client == nil || s.client.Client == nil || s.client.Account == nil {
		return LoginToken{}, ErrClientUnavailable
	}
	return generateLoginToken(ctx, s.client.Client, s.client.Account.UserID, auth, time.Now)
}

func generateLoginToken(ctx context.Context, cli *mautrix.Client, userID id.UserID, auth *UIAuth, now func() time.Time) (LoginToken, error) {
	// The expiry counts from before the request, so a slow answer never
	// makes the token look valid for longer than the server allows.
	start := now()
	var resp respGetLoginToken
	err := uiaRequest(ctx, cli, userID, cli.BuildClientURL("v1", "login", "get_token"), auth, func(authData any) any {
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
	var uia *UIARequiredError
	if errors.As(err, &uia) {
		return err
	}
	if errors.Is(err, mautrix.MLimitExceeded) {
		return ErrLoginTokenRateLimited
	}
	// The spec answers 400 when the user may not create tokens; servers
	// without the endpoint answer 404 or M_UNRECOGNIZED.
	var httpErr mautrix.HTTPError
	if errors.Is(err, mautrix.MForbidden) || isEndpointUnsupported(err) ||
		(errors.As(err, &httpErr) && httpErr.IsStatus(http.StatusBadRequest)) {
		return ErrLoginTokenUnavailable
	}
	return err
}
