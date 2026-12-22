// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"errors"
	"net/http"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/id"

	"crychic/internal/matrix/mxerr"
	"crychic/internal/msc"
)

// AccountModeration is whether a server administrator has locked or
// suspended an account (MSC4323). A locked account is signed out and cannot
// sign in; a suspended one stays signed in but can only read.
type AccountModeration struct {
	Locked    bool
	Suspended bool
}

type accountModerationAction string

const (
	accountLock    accountModerationAction = "lock"
	accountSuspend accountModerationAction = "suspend"
)

type accountModerationBody struct {
	Locked    *bool `json:"locked,omitempty"`
	Suspended *bool `json:"suspended,omitempty"`
}

// accountModerationURL is the lock or suspend endpoint for userID, or empty
// when the homeserver advertises neither form of MSC4323.
func accountModerationURL(cli *mautrix.Client, action accountModerationAction, userID id.UserID) string {
	versions := cli.SpecVersions
	switch {
	case versions == nil:
		return ""
	case versions.Supports(msc.AccountModerationStableFeature):
		return cli.BuildClientURL("v1", "admin", string(action), userID)
	case versions.Supports(msc.AccountModerationFeature):
		return cli.BuildClientURL("unstable", msc.AccountModerationUnstable.Unstable, "admin", string(action), userID)
	}
	return ""
}

// GetAccountModeration reads whether userID's account is locked or
// suspended. ok is false when the homeserver does not offer the endpoints,
// the account is not one it hosts, or the signed-in user is not one of its
// administrators, so callers offer the controls only when ok.
func (s *Service) GetAccountModeration(ctx context.Context, userID id.UserID) (status AccountModeration, ok bool, err error) {
	if s.client == nil || s.client.Client == nil {
		return AccountModeration{}, false, mxerr.ErrClientUnavailable
	}
	return getAccountModeration(ctx, s.client.Client, userID)
}

func getAccountModeration(ctx context.Context, cli *mautrix.Client, userID id.UserID) (AccountModeration, bool, error) {
	var status AccountModeration
	for _, action := range []accountModerationAction{accountLock, accountSuspend} {
		u := accountModerationURL(cli, action, userID)
		if u == "" {
			return AccountModeration{}, false, nil
		}
		var resp accountModerationBody
		if _, err := cli.MakeRequest(ctx, http.MethodGet, u, nil, &resp); err != nil {
			if accountModerationRefused(err) {
				return AccountModeration{}, false, nil
			}
			return AccountModeration{}, false, err
		}
		switch action {
		case accountLock:
			status.Locked = resp.Locked != nil && *resp.Locked
		case accountSuspend:
			status.Suspended = resp.Suspended != nil && *resp.Suspended
		}
	}
	return status, true, nil
}

// accountModerationRefused reports errors that mean the controls do not
// apply: the user is no administrator, or the account is not local.
func accountModerationRefused(err error) bool {
	return mxerr.IsEndpointUnsupported(err) ||
		errors.Is(err, mautrix.MForbidden) ||
		errors.Is(err, mautrix.MInvalidParam) ||
		errors.Is(err, mautrix.MNotFound)
}

// SetAccountLocked locks or unlocks userID's account.
func (s *Service) SetAccountLocked(ctx context.Context, userID id.UserID, locked bool) error {
	if s.client == nil || s.client.Client == nil {
		return mxerr.ErrClientUnavailable
	}
	return setAccountModeration(ctx, s.client.Client, accountLock, userID, locked)
}

// SetAccountSuspended suspends or unsuspends userID's account.
func (s *Service) SetAccountSuspended(ctx context.Context, userID id.UserID, suspended bool) error {
	if s.client == nil || s.client.Client == nil {
		return mxerr.ErrClientUnavailable
	}
	return setAccountModeration(ctx, s.client.Client, accountSuspend, userID, suspended)
}

func setAccountModeration(ctx context.Context, cli *mautrix.Client, action accountModerationAction, userID id.UserID, on bool) error {
	u := accountModerationURL(cli, action, userID)
	if u == "" {
		return mautrix.MUnrecognized
	}
	var body accountModerationBody
	switch action {
	case accountLock:
		body.Locked = &on
	case accountSuspend:
		body.Suspended = &on
	}
	_, err := cli.MakeRequest(ctx, http.MethodPut, u, &body, nil)
	return err
}
