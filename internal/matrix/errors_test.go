// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"errors"
	"testing"

	"maunium.net/go/mautrix"
)

func TestUserLimitExceeded(t *testing.T) {
	t.Parallel()
	err := mautrix.HTTPError{RespError: &mautrix.RespError{ErrCode: "M_USER_LIMIT_EXCEEDED"}}
	if !errors.Is(err, ErrUserLimitExceeded) {
		t.Fatal("account limit not recognized")
	}
	err.RespError.ErrCode = "M_LIMIT_EXCEEDED"
	if errors.Is(err, ErrUserLimitExceeded) {
		t.Fatal("rate limit classified as account limit")
	}
}
