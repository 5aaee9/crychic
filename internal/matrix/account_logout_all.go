// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"

	"maunium.net/go/mautrix"

	"crychic/internal/matrix/mxerr"
)

// LogoutAll signs every session of the account out, this device included,
// without asking for the password. Once the server confirms, this device is
// cleared like on logout, since its session no longer works.
func (s *Service) LogoutAll(ctx context.Context) error {
	if s.client == nil || s.client.Client == nil {
		return mxerr.ErrClientUnavailable
	}
	if err := s.checkDatabaseKeys(ctx); err != nil {
		return err
	}
	// The request ends the token that leaving the call needs.
	s.calls.LeaveOnLogout()
	if err := logoutAll(ctx, s.client.Client); err != nil {
		return err
	}
	return s.Logout(ctx)
}

func logoutAll(ctx context.Context, cli *mautrix.Client) error {
	_, err := cli.LogoutAll(ctx)
	return err
}
