// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package custody

type LocalCredentialProtection uint32

const (
	LocalCredentialProtectionUnknown LocalCredentialProtection = iota
	LocalCredentialProtectionDisabled
	LocalCredentialProtectionSystemStorage
	LocalCredentialProtectionPassphrase
)
