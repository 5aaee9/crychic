// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"errors"

	"crychic/internal/matrix/uia"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/id"

	"crychic/internal/matrix/mxerr"
)

// errCodeWeakPassword is the spec's M_WEAK_PASSWORD, which mautrix does not name.
const errCodeWeakPassword = "M_WEAK_PASSWORD"

type reqChangePassword struct {
	NewPassword   string `json:"new_password"`
	LogoutDevices bool   `json:"logout_devices"`
	Auth          any    `json:"auth,omitempty"`
}

// ChangePassword sets the account's password. With logoutDevices the server
// also signs out every other device. Without auth, or when auth is not
// enough, it returns a *uia.RequiredError; a password the server finds too
// weak returns a *uia.WeakPasswordError.
func (s *Service) ChangePassword(ctx context.Context, newPassword string, logoutDevices bool, auth *uia.Auth) error {
	if s.client == nil || s.client.Client == nil || s.client.Account == nil {
		return mxerr.ErrClientUnavailable
	}
	return changePassword(ctx, s.client.Client, s.client.Account.UserID, newPassword, logoutDevices, auth)
}

func changePassword(ctx context.Context, cli *mautrix.Client, userID id.UserID, newPassword string, logoutDevices bool, auth *uia.Auth) error {
	err := uia.Request(ctx, cli, userID, cli.BuildClientURL("v3", "account", "password"), auth, func(authData any) any {
		return &reqChangePassword{NewPassword: newPassword, LogoutDevices: logoutDevices, Auth: authData}
	}, nil)
	var httpErr mautrix.HTTPError
	if errors.As(err, &httpErr) && httpErr.RespError != nil && httpErr.RespError.ErrCode == errCodeWeakPassword {
		return &uia.WeakPasswordError{Reason: httpErr.RespError.Err}
	}
	return err
}
