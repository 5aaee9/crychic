// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package trust

import "errors"

var (
	ErrVerifyInProgress       = errors.New("a verification is already in progress")
	ErrVerifyNoRequest        = errors.New("no verification request to accept")
	ErrVerifyNothingConfirm   = errors.New("nothing to confirm")
	ErrVerifyEmojiUnavailable = errors.New("emoji comparison is not available")
	// ErrRecoverySecretsMissing means this device lacks a secret that the
	// recovery key must store, such as the master cross-signing key.
	ErrRecoverySecretsMissing = errors.New("this device does not have all encryption keys")
)
