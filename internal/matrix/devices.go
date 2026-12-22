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

// DeleteOwnDevices signs out the given devices of the current account.
// Without auth, or when auth is not enough, it returns a *uia.RequiredError.
func (s *Service) DeleteOwnDevices(ctx context.Context, deviceIDs []id.DeviceID, auth *uia.Auth) error {
	if s.client == nil || s.client.Client == nil || s.client.Account == nil {
		return mxerr.ErrClientUnavailable
	}
	return deleteDevices(ctx, s.client.Client, s.client.Account.UserID, deviceIDs, auth)
}

func deleteDevices(ctx context.Context, cli *mautrix.Client, userID id.UserID, deviceIDs []id.DeviceID, auth *uia.Auth) error {
	return uia.Request(ctx, cli, userID, cli.BuildClientURL("v3", "delete_devices"), auth, func(authData any) any {
		return &mautrix.ReqDeleteDevices[any]{Devices: deviceIDs, Auth: authData}
	}, nil)
}
