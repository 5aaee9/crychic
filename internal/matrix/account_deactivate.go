// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"

	"crychic/internal/matrix/uia"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/id"

	"crychic/internal/matrix/mxerr"
)

type reqDeactivateAccount struct {
	Erase bool `json:"erase"`
	Auth  any  `json:"auth,omitempty"`
}

// DeactivateAccount closes the account for good. With erase the server also
// removes the account's messages and profile as far as it can. Without auth,
// or when auth is not enough, it returns a *uia.RequiredError. Once the
// server confirms, this device is signed out like on logout, since its
// session no longer works.
func (s *Service) DeactivateAccount(ctx context.Context, erase bool, auth *uia.Auth) error {
	if s.client == nil || s.client.Client == nil || s.client.Account == nil {
		return mxerr.ErrClientUnavailable
	}
	if err := s.checkDatabaseKeys(ctx); err != nil {
		return err
	}
	if auth != nil {
		// The request ends the token that leaving the call needs. Without auth
		// it only asks the server how to authenticate.
		s.calls.LeaveOnLogout()
	}
	if err := deactivateAccount(ctx, s.client.Client, s.client.Account.UserID, erase, auth); err != nil {
		return err
	}
	return s.Logout(ctx)
}

func deactivateAccount(ctx context.Context, cli *mautrix.Client, userID id.UserID, erase bool, auth *uia.Auth) error {
	return uia.Request(ctx, cli, userID, cli.BuildClientURL("v3", "account", "deactivate"), auth, func(authData any) any {
		return &reqDeactivateAccount{Erase: erase, Auth: authData}
	}, nil)
}
