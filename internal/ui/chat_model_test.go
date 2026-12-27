// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"

	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

func TestBuildChatTimelineModelHidesDeletedMessages(t *testing.T) {
	raw := []*state.Message{
		{EventID: "$root", IsRedacted: true},
		{EventID: "$deleted", IsRedacted: true},
		{EventID: "$keep"},
	}
	if shown := buildChatTimelineModel(chatTimelineSource{Raw: raw}); len(shown.Rows) != 3 {
		t.Fatalf("shown row count = %d, want 3", len(shown.Rows))
	}
	for _, src := range []chatTimelineSource{
		{Raw: raw, HideDeletedMessages: true, Threads: map[id.EventID]state.ThreadSummary{"$root": {Count: 2}}},
		{Raw: raw, HideDeletedMessages: true, ThreadRootID: "$root"},
	} {
		rows := buildChatTimelineModel(src).Rows
		if len(rows) != 2 || rows[0].Msg.EventID != "$root" || rows[1].Msg.EventID != "$keep" {
			t.Fatalf("thread %q rows = %+v, want $root and $keep", src.ThreadRootID, rows)
		}
	}
}
