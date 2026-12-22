// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package custody

import (
	"crypto/hkdf"
	"crypto/sha256"
)

type Keys struct {
	Root, Matrix, Cache []byte
	Protection          LocalCredentialProtection
}

func (k Keys) Clear() { clear(k.Root); clear(k.Matrix); clear(k.Cache) }

func deriveDatabaseKeys(root []byte, protection LocalCredentialProtection) (Keys, error) {
	matrix, err := hkdf.Key(sha256.New, root, nil, "crychic/v1/matrix.db", 32)
	if err != nil {
		clear(root)
		return Keys{}, err
	}
	cache, err := hkdf.Key(sha256.New, root, nil, "crychic/v1/cache.db", 32)
	if err != nil {
		clear(root)
		clear(matrix)
		return Keys{}, err
	}
	return Keys{Root: root, Matrix: matrix, Cache: cache, Protection: protection}, nil
}
