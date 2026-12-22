// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package custody

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestPublishNewFileDoesNotReplaceExistingData(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "secrets.id")
	first := []byte("first")
	second := []byte("second")

	created, err := publishNewFile(path, first)
	if err != nil || !created {
		t.Fatalf("first publish: created=%v err=%v", created, err)
	}
	created, err = publishNewFile(path, second)
	if err != nil || created {
		t.Fatalf("second publish: created=%v err=%v", created, err)
	}
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, first) {
		t.Fatalf("published contents = %q, want %q, err=%v", got, first, err)
	}
}
