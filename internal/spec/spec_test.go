// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package spec

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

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

func TestDesktopConformance(t *testing.T) {
	for _, s := range All() {
		r, ok := Conformance(s)
		required := s.Parent == nil && s.Doc == "client-server-api" && s.DesktopRequired
		switch {
		case required && !ok:
			t.Errorf("%s: a desktop client must implement it; add it to conformance", s.Title)
		case !required && ok:
			t.Errorf("%s: no desktop client must implement it; remove it from conformance", s.Title)
		case ok && r.Disposition == Missing:
			t.Errorf("%s: a desktop client must implement it, but Crychic does not: %s", s.Title, r.Ref)
		case ok && r.Ref == "":
			t.Errorf("%s: the conformance entry needs a Ref", s.Title)
		}
	}
}

var refPath = regexp.MustCompile(`\binternal/[\w/]+\.go\b`)

func TestRefPathsExist(t *testing.T) {
	var refs []string
	for _, r := range reviews {
		refs = append(refs, r.Ref)
	}
	for _, r := range conformance {
		refs = append(refs, r.Ref)
	}
	for _, ref := range refs {
		for _, path := range refPath.FindAllString(ref, -1) {
			if _, err := os.Stat(filepath.Join("..", "..", path)); err != nil {
				t.Errorf("%q names %s, which does not exist", ref, path)
			}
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
