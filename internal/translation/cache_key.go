// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package translation

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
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

// StorageKey hashes every component of key into a fixed-length hex identifier
// suitable for persistent storage without exposing raw message content.
func (key CacheKey) StorageKey() string {
	digest := sha256.New()
	writePart := func(s string) {
		var size [binary.MaxVarintLen64]byte
		n := binary.PutUvarint(size[:], uint64(len(s)))
		digest.Write(size[:n])
		io.WriteString(digest, s)
	}
	writePart(key.RoomID)
	writePart(key.EventID)
	digest.Write(key.TextHash[:])
	digest.Write(key.ContextHash[:])
	writePart(string(key.Languages.Source))
	writePart(string(key.Languages.Target))
	writePart(key.ProviderID)
	writePart(key.Model)
	writePart(string(key.Format))
	writePart(key.PromptVersion)
	var sum [sha256.Size]byte
	digest.Sum(sum[:0])
	return hex.EncodeToString(sum[:])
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
