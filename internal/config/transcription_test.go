// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"context"
	"testing"
	"time"
)

func TestTranscriptionPrefsDefaultsAndPersistence(t *testing.T) {
	t.Parallel()
	def := DefaultPreferences().Transcription
	if def.Enabled || !def.AttachOnSend || def.CacheEnabled || def.Language != "" || def.CacheRetention() != DefaultTranscriptionCacheRetention {
		t.Fatalf("unexpected defaults: %+v", def)
	}

	ctx := context.Background()
	db := openTestDB(t, t.TempDir())
	s, err := OpenPrefsStore(ctx, db, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s.Save(func(p *Preferences) {
		p.Transcription.Enabled = true
		p.Transcription.Language = "zh-Hans"
		p.Transcription.AttachOnSend = false
		p.Transcription.CacheEnabled = true
		p.Transcription.CacheRetentionSeconds = 3600
	})
	s.Flush()

	reopened := reopenPrefs(t, db).Transcription
	if !reopened.Enabled || reopened.Language != "zh-Hans" || reopened.AttachOnSend || !reopened.CacheEnabled || reopened.CacheRetention() != time.Hour {
		t.Fatalf("reopened transcription prefs = %+v", reopened)
	}
}
