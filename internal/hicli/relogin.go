// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package hicli

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/rs/zerolog"
	"go.mau.fi/util/jsontime"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/oauth"
)

var (
	// ErrReloginNoAccount means there is no stored session to sign back in to.
	ErrReloginNoAccount = errors.New("no stored session to sign in to again")
	// ErrReloginOtherUser means the new token belongs to another account.
	ErrReloginOtherUser = errors.New("signed in as a different account")
	// ErrReloginOtherDevice means the server gave the new token to another
	// device, so the local keys and history would not match it.
	ErrReloginOtherDevice = errors.New("server did not sign in to the existing device")
)

// ReloginToken is a fresh credential for the session this client already
// holds. ClientID and RefreshToken are empty for a password or SSO sign-in.
type ReloginToken struct {
	AccessToken  string
	RefreshToken string
	ClientID     string
	Expiry       time.Time
}

// OAuthReloginToken builds a ReloginToken from an OAuth token response
// requested at start.
func OAuthReloginToken(clientID string, start time.Time, resp *oauth.TokenResponse) ReloginToken {
	tok := ReloginToken{AccessToken: resp.AccessToken, RefreshToken: resp.RefreshToken, ClientID: clientID}
	if resp.ExpiresIn.Duration > 0 {
		tok.Expiry = start.Add(resp.ExpiresIn.Duration)
	}
	return tok
}

// ReloginPassword signs the stored account in again with its password,
// asking the server to reuse the existing device.
func (h *HiClient) ReloginPassword(ctx context.Context, password string) error {
	return h.reloginWith(ctx, &mautrix.ReqLogin{Type: mautrix.AuthTypePassword, Password: password})
}

// ReloginLoginToken finishes an SSO sign-in for the stored account with the
// login token the server handed to the browser.
func (h *HiClient) ReloginLoginToken(ctx context.Context, token string) error {
	return h.reloginWith(ctx, &mautrix.ReqLogin{Type: mautrix.AuthTypeToken, Token: token})
}

func (h *HiClient) reloginWith(ctx context.Context, req *mautrix.ReqLogin) error {
	acc := h.Account
	if acc == nil {
		return ErrReloginNoAccount
	}
	if req.Type == mautrix.AuthTypePassword {
		req.Identifier = mautrix.UserIdentifier{Type: mautrix.IdentifierTypeUser, User: acc.UserID.String()}
	}
	req.DeviceID = acc.DeviceID
	// A fresh client, so the dead token is neither sent nor refreshed.
	cli, err := h.tempClient(acc.HomeserverURL)
	if err != nil {
		return err
	}
	resp, err := cli.Login(ctx, req)
	if err != nil {
		return err
	}
	return h.Relogin(ctx, ReloginToken{AccessToken: resp.AccessToken})
}

// ReloginClient returns a client without a session for the stored account's
// homeserver. The OAuth steps of signing in again run on it, so registering
// a client does not replace this client's OAuth client ID before Relogin
// accepts the new token.
func (h *HiClient) ReloginClient() (*mautrix.Client, error) {
	acc := h.Account
	if acc == nil {
		return nil, ErrReloginNoAccount
	}
	return h.tempClient(acc.HomeserverURL)
}

// Relogin puts a fresh token on the stored session and keeps its device,
// keys and local history. A token for another user or device is revoked and
// refused. Starting sync again is left to the caller.
func (h *HiClient) Relogin(ctx context.Context, tok ReloginToken) error {
	h.loginLock.Lock()
	defer h.loginLock.Unlock()
	if err := h.installReloginToken(ctx, tok); err != nil {
		return err
	}
	defer h.dispatchCurrentState()
	log := zerolog.Ctx(ctx)
	if err := h.ensureOwnDeviceKeys(ctx); err != nil {
		log.Warn().Err(err).Msg("Failed to check device keys after signing in again")
	}
	state, err := h.checkIsCurrentDeviceVerified(ctx, false)
	if err != nil {
		return err
	}
	state.StateChecked = true
	h.VerificationState = state
	h.syncRestarts.Store(0)
	return nil
}

// installReloginToken checks that tok belongs to the stored user and device,
// then stores it and hands it to the client.
func (h *HiClient) installReloginToken(ctx context.Context, tok ReloginToken) error {
	cur := h.Account
	if cur == nil {
		return ErrReloginNoAccount
	}
	if tok.AccessToken == "" {
		return errors.New("server returned no access token")
	}
	probe, err := h.tempClient(cur.HomeserverURL)
	if err != nil {
		return err
	}
	probe.AccessToken = tok.AccessToken
	who, err := probe.Whoami(ctx)
	if err != nil {
		return fmt.Errorf("check new session: %w", err)
	} else if who == nil {
		return errors.New("whoami returned empty response")
	}
	var mismatch error
	switch {
	case who.UserID != cur.UserID:
		mismatch = ErrReloginOtherUser
	case who.DeviceID != cur.DeviceID:
		mismatch = ErrReloginOtherDevice
	}
	if mismatch != nil {
		// The session is useless here, so do not leave it on the account.
		if _, err := probe.Logout(context.WithoutCancel(ctx)); err != nil {
			zerolog.Ctx(ctx).Warn().Err(err).Msg("Failed to revoke unusable session")
		}
		return mismatch
	}
	next := *cur
	next.AccessToken = tok.AccessToken
	next.RefreshToken = tok.RefreshToken
	next.ClientID = tok.ClientID
	next.Expiry = jsontime.UM(tok.Expiry)
	if err := h.DB.Account.Put(ctx, &next); err != nil {
		return fmt.Errorf("save new session: %w", err)
	}
	h.Account = &next
	h.Client.OAuthSetTokens(next.ClientID, next.RefreshToken, next.AccessToken, tok.Expiry)
	return nil
}

// ensureOwnDeviceKeys uploads the device keys again when the server dropped
// them, which it does when the old session was fully logged out, and signs
// the device again when this client holds the self-signing key.
func (h *HiClient) ensureOwnDeviceKeys(ctx context.Context) error {
	acc := h.Account
	resp, err := h.Client.QueryKeys(ctx, &mautrix.ReqQueryKeys{
		DeviceKeys: mautrix.DeviceKeysRequest{acc.UserID: {acc.DeviceID}},
	})
	if err != nil {
		return err
	}
	if _, ok := resp.DeviceKeys[acc.UserID][acc.DeviceID]; ok {
		return nil
	}
	zerolog.Ctx(ctx).Info().Msg("Server lost this device's keys, uploading them again")
	h.Crypto.GetAccount().Shared = false
	if err := h.Crypto.ShareKeys(ctx, 0); err != nil {
		return fmt.Errorf("upload device keys: %w", err)
	}
	if h.Crypto.GetCrossSigningKeys() != nil {
		if err := h.Crypto.SignOwnDevice(ctx, h.Crypto.OwnIdentity()); err != nil {
			return fmt.Errorf("sign own device: %w", err)
		}
	}
	return nil
}
