// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
)

func TestNormalizeHeaderActions(t *testing.T) {
	got := normalizeHeaderActions([]string{"members", "bogus", "search", "members"})
	want := []headerAction{headerMembers, headerSearch, headerJumpDate, headerTranslate, headerCall, headerThreads, headerAttachments}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestMoveHeaderAction(t *testing.T) {
	order := []headerAction{headerJumpDate, headerSearch, headerThreads}
	if got := moveHeaderAction(order, headerJumpDate, headerThreads); !slices.Equal(got, []headerAction{headerSearch, headerThreads, headerJumpDate}) {
		t.Fatalf("forward: %v", got)
	}
	if got := moveHeaderAction(order, headerThreads, headerJumpDate); !slices.Equal(got, []headerAction{headerThreads, headerJumpDate, headerSearch}) {
		t.Fatalf("backward: %v", got)
	}
	if order[0] != headerJumpDate {
		t.Fatal("moved in place")
	}
}

func TestHeaderShownActions(t *testing.T) {
	const chrome = 100
	for _, tc := range []struct {
		bar  core.Points
		want int
	}{
		{1000, 5},
		{600, 5},
		{500, 3},
		{400, 1},
		{200, 0},
	} {
		if got := headerShownActions(5, tc.bar, chrome); got != tc.want {
			t.Errorf("bar %v: got %d, want %d", tc.bar, got, tc.want)
		}
	}
}

func TestMoveHeaderActionBefore(t *testing.T) {
	order := []headerAction{headerJumpDate, headerSearch, headerThreads}
	if got := moveHeaderActionBefore(order, headerJumpDate, headerThreads); !slices.Equal(got, []headerAction{headerSearch, headerJumpDate, headerThreads}) {
		t.Fatalf("forward: %v", got)
	}
	if got := moveHeaderActionBefore(order, headerThreads, headerSearch); !slices.Equal(got, []headerAction{headerJumpDate, headerThreads, headerSearch}) {
		t.Fatalf("backward: %v", got)
	}
}
