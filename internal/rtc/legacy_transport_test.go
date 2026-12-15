// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtc

import (
	"crypto/sha256"
	"encoding/base64"
	"testing"
)

func TestLegacyParticipantIdentity(t *testing.T) {
	if got := legacyParticipantIdentity("@user:example.org:8448", "AbC"); got != "@user:example.org:8448:AbC" {
		t.Fatal(got)
	}
}

func TestLegacyHashParticipantIdentity(t *testing.T) {
	sum := sha256.Sum256([]byte("@alice:example.org|DEV1|m1"))
	want := base64.RawStdEncoding.EncodeToString(sum[:])
	if got := legacyHashParticipantIdentity("@alice:example.org", "DEV1", "m1"); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}
