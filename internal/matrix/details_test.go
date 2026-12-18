// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"strings"
	"testing"
)

func TestUserRoomTag(t *testing.T) {
	t.Parallel()
	if tag, ok := UserRoomTag("  work "); !ok || tag != "u.work" {
		t.Fatalf("UserRoomTag(work) = %q, %v", tag, ok)
	}
	if _, ok := UserRoomTag(" "); ok {
		t.Fatal("blank name accepted")
	}
	if _, ok := UserRoomTag(strings.Repeat("a", maxRoomTagBytes-1)); ok {
		t.Fatal("name past the length limit accepted")
	}
}
