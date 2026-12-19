// Copyright (c) 2024 Tulir Asokan
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this
// file, You can obtain one at http://mozilla.org/MPL/2.0/.

package hicli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/rs/zerolog"
	"go.mau.fi/util/jsontime"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/id"
	"maunium.net/go/mautrix/oauth"

	"crychic/internal/hicli/database"
	"crychic/internal/hicli/jsoncmd"
)

var DefaultInitialDeviceDisplayName = "mautrix hiclient"

var ErrInsecureHomeserver = errors.New("server-provided homeserver URL must use HTTPS")

func checkHomeserverRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return errors.New("stopped after 10 redirects")
	}
	prev := via[len(via)-1].URL
	if req.URL.Scheme != "https" && (prev.Scheme != "http" || req.URL.Scheme != "http" || req.URL.Host != prev.Host) {
		return ErrInsecureHomeserver
	}
	return nil
}

func secureHomeserverURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
		return nil, ErrInsecureHomeserver
	}
	return u, nil
}

func DiscoverClientAPI(ctx context.Context, serverName string) (*mautrix.ClientWellKnown, error) {
	client := &http.Client{Timeout: 30 * time.Second, CheckRedirect: checkHomeserverRedirect}
	wk, err := mautrix.DiscoverClientAPIWithClient(ctx, client, serverName)
	if err == nil && wk != nil && wk.Homeserver.BaseURL != "" {
		if _, err = secureHomeserverURL(wk.Homeserver.BaseURL); err != nil {
			return nil, err
		}
	}
	return wk, err
}

func (h *HiClient) LoginPassword(ctx context.Context, homeserverURL, username, password string) error {
	if err := h.ensureHomeserverURL(homeserverURL); err != nil {
		return err
	}
	return h.Login(ctx, &mautrix.ReqLogin{
		Type: mautrix.AuthTypePassword,
		Identifier: mautrix.UserIdentifier{
			Type: mautrix.IdentifierTypeUser,
			User: username,
		},
		Password: password,
	})
}

func (h *HiClient) ensureHomeserverURL(homeserverURL string) error {
	if homeserverURL == "" {
		if h.Client.HomeserverURL == nil {
			return fmt.Errorf("no homeserver URL provided")
		}
		return nil
	}
	newURL, err := url.Parse(homeserverURL)
	if err != nil {
		return err
	} else if h.Client.HomeserverURL == nil || *newURL != *h.Client.HomeserverURL {
		h.Client.HomeserverURL = newURL
		h.Client.OAuthSetServerMetadata(nil)
	}
	return nil
}

func loginOAuthPrepare[T any](
	h *HiClient,
	homeserverURL string,
	stepUpAuth bool,
	cb func() (*T, error),
) (*T, error) {
	if stepUpAuth && homeserverURL != "" {
		return nil, fmt.Errorf("can't specify new homeserver URL when using step-up auth")
	}
	if err := h.ensureHomeserverURL(homeserverURL); err != nil {
		return nil, err
	}
	h.loginLock.Lock()
	defer h.loginLock.Unlock()
	if stepUpAuth && !h.IsLoggedIn() {
		return nil, fmt.Errorf("not logged in")
	} else if !stepUpAuth && h.IsLoggedIn() {
		return nil, fmt.Errorf("already logged in")
	}
	return cb()
}

func (h *HiClient) loginOAuth(
	ctx context.Context,
	homeserverURL,
	clientID string,
	stepUpAuth bool,
	cb func() (*oauth.TokenResponse, error),
) error {
	if stepUpAuth && homeserverURL != "" {
		return fmt.Errorf("can't specify new homeserver URL when using step-up auth")
	}
	h.loginLock.Lock()
	defer h.loginLock.Unlock()
	if stepUpAuth && !h.IsLoggedIn() {
		return fmt.Errorf("not logged in")
	} else if !stepUpAuth && h.IsLoggedIn() {
		return fmt.Errorf("already logged in")
	}
	if err := h.ensureHomeserverURL(homeserverURL); err != nil {
		return err
	}
	if !stepUpAuth {
		err := h.CheckServerVersions(ctx)
		if err != nil {
			return err
		}
	}
	start := time.Now()
	resp, err := cb()
	if err != nil {
		return err
	} else if stepUpAuth {
		return nil
	}
	exp := start.Add(resp.ExpiresIn.Duration)
	whoamiResp, err := h.Client.Whoami(ctx)
	if err != nil {
		return err
	}
	if whoamiResp == nil {
		return fmt.Errorf("whoami returned empty response")
	}
	return h.postLogin(ctx, &database.Account{
		UserID:        whoamiResp.UserID,
		DeviceID:      whoamiResp.DeviceID,
		AccessToken:   resp.AccessToken,
		HomeserverURL: homeserverURL,
		ClientID:      clientID,
		RefreshToken:  resp.RefreshToken,
		Expiry:        jsontime.UM(exp),
	})
}

func (h *HiClient) Login(ctx context.Context, req *mautrix.ReqLogin) error {
	h.loginLock.Lock()
	defer h.loginLock.Unlock()
	if h.IsLoggedIn() {
		return fmt.Errorf("already logged in")
	}

	err := h.CheckServerVersions(ctx)
	if err != nil {
		return err
	}
	req.InitialDeviceDisplayName = h.InitialDeviceDisplayName
	req.StoreCredentials = true
	// Validate the optional replacement before sending credentials to it.
	req.StoreHomeserverURL = false
	resp, err := h.Client.Login(ctx, req)
	if err != nil {
		return err
	}
	if resp.WellKnown != nil {
		if u, err := secureHomeserverURL(resp.WellKnown.Homeserver.BaseURL); err == nil {
			h.Client.HomeserverURL = u
		}
	}
	return h.postLogin(ctx, &database.Account{
		UserID:        resp.UserID,
		DeviceID:      resp.DeviceID,
		AccessToken:   resp.AccessToken,
		HomeserverURL: h.Client.HomeserverURL.String(),
	})
}

// CompleteRegister stores the credentials returned by /_matrix/client/v3/register
// and runs the same post-login initialization as Login.
func (h *HiClient) CompleteRegister(ctx context.Context, homeserverURL string, resp *mautrix.RespRegister) error {
	return h.completeRegistration(ctx, homeserverURL, resp, false)
}
func (h *HiClient) IsGuest() bool { return h != nil && h.Account != nil && h.Account.IsGuest }
func (h *HiClient) CompleteGuestRegister(ctx context.Context, homeserverURL string, resp *mautrix.RespRegister) error {
	return h.completeRegistration(ctx, homeserverURL, resp, true)
}
func (h *HiClient) completeRegistration(ctx context.Context, homeserverURL string, resp *mautrix.RespRegister, guest bool) error {
	h.loginLock.Lock()
	defer h.loginLock.Unlock()
	if h.IsLoggedIn() {
		return fmt.Errorf("already logged in")
	}
	if resp == nil || resp.UserID == "" || resp.AccessToken == "" {
		return fmt.Errorf("incomplete registration response")
	}
	if err := h.ensureHomeserverURL(homeserverURL); err != nil {
		return err
	}
	if err := h.CheckServerVersions(ctx); err != nil {
		return err
	}
	return h.finishRegistration(ctx, resp, guest)
}
func (h *HiClient) CompleteGuestUpgrade(ctx context.Context, resp *mautrix.RespRegister) error {
	h.loginLock.Lock()
	defer h.loginLock.Unlock()
	if !h.IsGuest() {
		return fmt.Errorf("not a guest account")
	}
	if resp == nil || resp.UserID == "" || resp.AccessToken == "" {
		return fmt.Errorf("incomplete registration response")
	}
	if resp.UserID != h.Account.UserID {
		return fmt.Errorf("guest upgrade returned a different user ID")
	}
	old := h.Account
	h.PauseSync()
	h.syncLock.Lock()
	defer h.syncLock.Unlock()
	err := h.finishRegistration(ctx, resp, false)
	if h.Account == old {
		h.Client.SetCredentials(old.UserID, old.AccessToken)
		h.Client.DeviceID = old.DeviceID
	}
	h.ResumeSync()
	return err
}
func (h *HiClient) finishRegistration(ctx context.Context, resp *mautrix.RespRegister, guest bool) error {
	h.Client.SetCredentials(resp.UserID, resp.AccessToken)
	deviceID := resp.DeviceID
	if deviceID == "" {
		whoami, err := h.Client.Whoami(ctx)
		if err != nil && !guest {
			h.Client.ClearCredentials()
			return fmt.Errorf("whoami after register: %w", err)
		}
		if !guest && (whoami == nil || whoami.DeviceID == "") {
			h.Client.ClearCredentials()
			return fmt.Errorf("registration response missing device_id")
		}
		if whoami != nil {
			deviceID = whoami.DeviceID
		}
	}
	h.Client.DeviceID = deviceID
	acc := &database.Account{
		UserID:        resp.UserID,
		DeviceID:      deviceID,
		AccessToken:   resp.AccessToken,
		HomeserverURL: h.Client.HomeserverURL.String(),
		RefreshToken:  resp.RefreshToken,
	}
	if resp.ExpiresInMS > 0 {
		acc.Expiry = jsontime.UM(time.Now().Add(time.Duration(resp.ExpiresInMS) * time.Millisecond))
	}
	if guest {
		acc.IsGuest = true
		return h.postGuestLogin(ctx, acc)
	}
	if h.IsGuest() && h.Account.UserID == acc.UserID {
		acc.NextBatch = h.Account.NextBatch
	}
	return h.postLogin(ctx, acc)
}
func (h *HiClient) postGuestLogin(ctx context.Context, acc *database.Account) error {
	if err := h.DB.Account.Put(ctx, acc); err != nil {
		h.Client.ClearCredentials()
		return err
	}
	h.Account = acc
	h.VerificationState = jsoncmd.VerificationState{IsVerified: true, StateChecked: true}
	h.dispatchCurrentState()
	return nil
}
func (h *HiClient) postLogin(ctx context.Context, acc *database.Account) error {
	if err := h.DB.Account.Put(ctx, acc); err != nil {
		return err
	}
	h.VerificationState = jsoncmd.VerificationState{}
	defer h.dispatchCurrentState()
	h.Account = acc
	h.Client.UserID = acc.UserID
	h.Client.DeviceID = acc.DeviceID
	h.CryptoStore.AccountID = acc.UserID.String()
	h.CryptoStore.DeviceID = acc.DeviceID
	log := zerolog.Ctx(ctx)
	var err error
	if acc.ClientID != "" {
		// There's no initial_device_display_name in OAuth, so need to set it manually
		err = h.Client.SetDeviceInfo(ctx, acc.DeviceID, &mautrix.ReqDeviceInfo{DisplayName: h.InitialDeviceDisplayName})
		if err != nil {
			log.Warn().Err(err).Msg("Failed to update device displayname for OAuth login")
		}
	}
	log.Debug().Msg("Creating Olm account instance")
	err = h.Crypto.Load(ctx)
	if err != nil {
		return fmt.Errorf("failed to load olm machine: %w", err)
	}
	// FIXME if this fails, the login still appears to go through
	log.Debug().Msg("Generating and uploading e2ee device keys to server")
	err = h.Crypto.ShareKeys(ctx, 0)
	if err != nil {
		return err
	}
	log.Debug().Msg("Fetching own device list from server")
	_, err = h.Crypto.FetchKeys(ctx, []id.UserID{h.Account.UserID}, true)
	if err != nil {
		return fmt.Errorf("failed to fetch own devices: %w", err)
	}
	h.VerificationState, err = h.checkIsCurrentDeviceVerified(ctx, false)
	if err != nil {
		return err
	}
	h.VerificationState.StateChecked = true
	return nil
}

func (h *HiClient) LoginAndVerify(ctx context.Context, homeserverURL, username, password, recoveryKey string) error {
	err := h.LoginPassword(ctx, homeserverURL, username, password)
	if err != nil {
		return err
	}
	err = h.Verify(ctx, recoveryKey)
	if err != nil {
		return err
	}
	return nil
}
