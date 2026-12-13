// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package translation

import (
	"crypto/sha256"
	"encoding/binary"
	"io"
)

// CacheKey identifies the translation of a particular message.
// TextHash covers the ordered segments; ContextHash covers the surrounding text.
type CacheKey struct {
	RoomID        string
	EventID       string
	TextHash      [sha256.Size]byte
	ContextHash   [sha256.Size]byte
	Languages     LanguagePair
	ProviderID    string
	Model         string
	Format        TextFormat
	PromptVersion string
}


// HashSegments accounts for both text and segment boundaries.
func HashSegments(segments []Segment) [sha256.Size]byte {
	digest := sha256.New()
	var size [binary.MaxVarintLen64]byte
	for _, segment := range segments {
		count := binary.PutUvarint(size[:], uint64(len(segment.Text)))
		digest.Write(size[:count])
		io.WriteString(digest, segment.Text)
	}
	var sum [sha256.Size]byte
	digest.Sum(sum[:0])
	return sum
}
