// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"errors"
	"time"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/oauth"

	"crychic/internal/hicli"
	"crychic/internal/hicli/jsoncmd"
)

// Relogin errors exposed to the UI.
var (
	// ErrReloginUnavailable means the account holds no stored session to sign
	// in to again, so a normal sign-in is needed.
	ErrReloginUnavailable = errors.New("no stored session to sign in to again")
	// ErrReloginOtherUser means the new token belongs to another account.
	ErrReloginOtherUser = hicli.ErrReloginOtherUser
	// ErrReloginOtherDevice means the server opened a different device.
	ErrReloginOtherDevice = hicli.ErrReloginOtherDevice
)

// signInTarget is where a browser sign-in's result goes: a new session, or a
// fresh token for the device this account already has.
type signInTarget interface {
	scopes() oauth.ScopeList
	registerClient(ctx context.Context, homeserverURL string, meta oauth.ClientMetadata) (*oauth.ClientMetadata, error)
	authorizationURL(ctx context.Context, homeserverURL string, params oauth.GetAuthorizationURLParams) (*oauth.AuthorizationCodeResponse, error)
	exchange(ctx context.Context, homeserverURL string, params oauth.ExchangeTokenParams) error
	loginToken(ctx context.Context, homeserverURL, token string) error
	finish(ctx context.Context)
}

// newSessionTarget signs in to an empty client and creates a device.
type newSessionTarget struct{ s *Service }

func (t newSessionTarget) scopes() oauth.ScopeList { return newDeviceScopes() }

func (t newSessionTarget) registerClient(ctx context.Context, hs string, meta oauth.ClientMetadata) (*oauth.ClientMetadata, error) {
	return t.s.client.API.OAuthRegisterClient(ctx, &jsoncmd.OAuthRegisterClientParams{HomeserverURL: hs, ClientMetadata: meta})
}

func (t newSessionTarget) authorizationURL(ctx context.Context, hs string, params oauth.GetAuthorizationURLParams) (*oauth.AuthorizationCodeResponse, error) {
	return t.s.client.API.OAuthGetAuthorizationURL(ctx, &jsoncmd.OAuthGetAuthorizationURLParams{HomeserverURL: hs, GetAuthorizationURLParams: params})
}

func (t newSessionTarget) exchange(ctx context.Context, hs string, params oauth.ExchangeTokenParams) error {
	params.StoreCredentials = true
	return t.s.client.API.OAuthExchangeToken(ctx, &jsoncmd.OAuthExchangeTokenParams{HomeserverURL: hs, ExchangeTokenParams: params})
}

func (t newSessionTarget) loginToken(ctx context.Context, hs, token string) error {
	return t.s.client.API.LoginCustom(ctx, &jsoncmd.LoginCustomParams{
		HomeserverURL: hs,
		Request:       &mautrix.ReqLogin{Type: mautrix.AuthTypeToken, Token: token},
	})
}

func (t newSessionTarget) finish(context.Context) { t.s.finishLogin() }

// existingSessionTarget asks for a token on the device the stored account
// already has, so its keys and history stay valid. Its OAuth steps run on
// oauth, a client without the session, so a cancelled sign-in or a token
// for another device leaves the account's client untouched.
type existingSessionTarget struct {
	s     *Service
	oauth *mautrix.Client
}

func (t existingSessionTarget) scopes() oauth.ScopeList {
	return oauth.ScopeList{oauth.ScopeClientAPI, oauth.ScopeDevice(t.s.client.Account.DeviceID)}
}

func (t existingSessionTarget) registerClient(ctx context.Context, _ string, meta oauth.ClientMetadata) (*oauth.ClientMetadata, error) {
	return t.oauth.OAuthRegisterClient(ctx, &meta)
}

func (t existingSessionTarget) authorizationURL(ctx context.Context, _ string, params oauth.GetAuthorizationURLParams) (*oauth.AuthorizationCodeResponse, error) {
	return t.oauth.OAuthGetAuthorizationURL(ctx, params)
}

func (t existingSessionTarget) exchange(ctx context.Context, _ string, params oauth.ExchangeTokenParams) error {
	// Not stored yet: hicli checks the token is for this device first.
	params.StoreCredentials = false
	start := time.Now()
	resp, err := t.oauth.OAuthExchangeToken(ctx, params)
	if err != nil {
		return err
	}
	return t.s.client.Relogin(ctx, hicli.OAuthReloginToken(params.ClientID, start, resp))
}

func (t existingSessionTarget) loginToken(ctx context.Context, _ string, token string) error {
	return t.s.client.ReloginLoginToken(ctx, token)
}

func (t existingSessionTarget) finish(ctx context.Context) { t.s.finishRelogin(ctx) }

// SessionEnded reports whether the server ended this account's session. The
// local data stays until the user signs in again or removes the account.
func (s *Service) SessionEnded() bool {
	return s != nil && s.sessionEnded.Load()
}

func (s *Service) canRelogin() bool {
	return s != nil && s.client != nil && s.client.Account != nil
}

// ReloginInfo returns the sign-in methods for signing this account in
// again, with its homeserver and user already filled in.
func (s *Service) ReloginInfo(ctx context.Context) (*LoginInfo, error) {
	if !s.canRelogin() {
		return nil, ErrReloginUnavailable
	}
	acc := s.client.Account
	info, err := s.DiscoverAndGetFlows(ctx, acc.HomeserverURL)
	if err != nil {
		return nil, err
	}
	local, server, err := acc.UserID.Parse()
	if err == nil {
		info.PrefillUser, info.ServerName = local, server
	}
	return info, nil
}

// ReloginPassword signs this account in again with its password, on the
// device it already has.
func (s *Service) ReloginPassword(ctx context.Context, password string) error {
	if !s.canRelogin() {
		return ErrReloginUnavailable
	}
	if err := s.client.ReloginPassword(s.log.WithContext(ctx), password); err != nil {
		return err
	}
	s.finishRelogin(ctx)
	return nil
}

// ReloginBrowser signs this account in again in the browser (OAuth 2.0 or
// SSO), on the device it already has.
func (s *Service) ReloginBrowser(ctx context.Context, info *LoginInfo, copyFn func(acceptLang string) AuthCallbackCopy, openURL func(string)) error {
	if !s.canRelogin() {
		return ErrReloginUnavailable
	}
	if info == nil {
		return errors.New("missing homeserver info")
	}
	cli, err := s.client.ReloginClient()
	if err != nil {
		return err
	}
	return s.browserSignIn(s.log.WithContext(ctx), info, copyFn, openURL, existingSessionTarget{s: s, oauth: cli})
}

// finishRelogin clears the ended session and starts the account again.
func (s *Service) finishRelogin(ctx context.Context) {
	s.sessionEnded.Store(false)
	s.log.Info().Bool("verified", s.client.VerificationState.IsVerified).Msg("Signed in again on the same device")
	if s.onSessionState != nil {
		s.onSessionState(s.client.State())
	}
	s.notify()
	s.mu.Lock()
	restart := s.onRestart
	s.mu.Unlock()
	if restart != nil {
		restart()
		return
	}
	go func() {
		if err := s.onSessionStart(context.WithoutCancel(ctx)); err != nil {
			s.log.Warn().Err(err).Msg("Failed to start after signing in again")
		}
	}()
}
