// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package secretstore

// Store keeps small application secrets in the platform's protected store.
type Store interface {
	Get(account string) (string, bool, error)
	Set(account, value string) error
	Delete(account string) error
}
