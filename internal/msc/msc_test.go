// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import "testing"

func TestProposals(t *testing.T) {
	seen := map[int]bool{}
	for _, p := range All() {
		if seen[p.Number] {
			t.Errorf("%s registered twice", p)
		}
		seen[p.Number] = true
		if p.Title == "" {
			t.Errorf("%s has no title", p)
		}
		if released := p.Status == Released; released == p.Spec.IsEmpty() {
			t.Errorf("%s: status %d with spec %q", p, p.Status, p.Spec)
		}
	}
}
