// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package spec

import "testing"

func TestVersions(t *testing.T) {
	if Target.LessThan(Floor) || !Next.GreaterThan(Target) {
		t.Errorf("want Floor %s <= Target %s < Next %s", Floor, Target, Next)
	}
}

func TestTargetChangesReviewed(t *testing.T) {
	seen := map[ChangeKey]bool{}
	for _, c := range TargetChanges() {
		seen[c.Key()] = true
		r, ok := Reviewed(c)
		switch {
		case !ok:
			t.Errorf("%s #%d %q: add a review to reviews in changelog.go", c.API, c.PRs[0], c.Text)
		case r.Ref == "":
			t.Errorf("%s #%d: the review needs a Ref", c.API, c.PRs[0])
		}
	}
	for k := range reviews {
		if !seen[k] {
			t.Errorf("%s #%d is not in %s's changelog: remove its review", k.API, k.PR, Target)
		}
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
