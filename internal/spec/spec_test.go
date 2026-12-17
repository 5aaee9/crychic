// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package spec

import "testing"

func TestVersions(t *testing.T) {
	if Target.LessThan(Floor) || !Next.GreaterThan(Target) {
		t.Errorf("want Floor %s <= Target %s < Next %s", Floor, Target, Next)
	}
}

func TestSections(t *testing.T) {
	for _, s := range All() {
		if s.Since.GreaterThan(Next) {
			t.Errorf("%s: Since %s is after Next %s", s.Title, s.Since, Next)
		}
		if p := s.Parent; p != nil && p.Since.GreaterThan(s.Since) {
			t.Errorf("%s: Since %s is before its parent's %s", s.Title, s.Since, p.Since)
		}
	}
}
