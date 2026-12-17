// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import (
	"slices"
	"testing"

	"crychic/internal/spec"
)

func TestRoomStates(t *testing.T) {
	want := map[Name]RoomState{RoomImagePack: RoomStateAnyKey, CallMember: RoomStateAnyKey, RTCSlot: RoomStateAnyKey, RoomBanner: RoomStateEmptyKey, RoomPolicy: RoomStateEmptyKey}
	for _, n := range RoomStates() {
		if key, ok := want[n]; !ok || key != n.RoomState || len(n.Reads()) == 0 {
			t.Errorf("unexpected room state: %+v", n)
		}
		delete(want, n)
	}
	if len(want) > 0 {
		t.Errorf("missing room states: %v", want)
	}
}

func TestNameForms(t *testing.T) {
	both := Name{Stable: "m.x", Unstable: "org.example.x", Write: WriteBoth}
	if got := both.Reads(); !slices.Equal(got, []string{"m.x", "org.example.x"}) {
		t.Errorf("Reads = %q", got)
	}
	for _, tc := range []struct {
		write Write
		want  []string
	}{
		{WriteNone, nil},
		{WriteUnstable, []string{"org.example.x"}},
		{WriteStable, []string{"m.x"}},
		{WriteBoth, []string{"m.x", "org.example.x"}},
	} {
		both.Write = tc.write
		if got := both.Writes(); !slices.Equal(got, tc.want) {
			t.Errorf("Writes(%d) = %q, want %q", tc.write, got, tc.want)
		}
	}
	for _, tc := range []struct {
		write Write
		want  string
	}{
		{WriteNone, ""},
		{WriteUnstable, "org.example.x"},
		{WriteStable, "m.x"},
		{WriteBoth, "m.x"},
	} {
		both.Write = tc.write
		if got := both.WriteForm(); got != tc.want {
			t.Errorf("WriteForm(%d) = %q, want %q", tc.write, got, tc.want)
		}
	}
	both.Write = WriteNone
	if got := both.ReadForm(); got != "m.x" {
		t.Errorf("ReadForm = %q", got)
	}
	empty := Name{}
	if got := empty.ReadForm(); got != "" {
		t.Errorf("empty ReadForm = %q", got)
	}
	if got := empty.WriteForm(); got != "" {
		t.Errorf("empty WriteForm = %q", got)
	}
	for _, tc := range []struct {
		write Write
		want  string
	}{
		{WriteNone, "m.x"},
		{WriteUnstable, "org.example.x"},
		{WriteStable, "m.x"},
		{WriteBoth, "m.x"},
	} {
		both.Write = tc.write
		if got := both.Preferred(); got != tc.want {
			t.Errorf("Preferred(%d) = %q, want %q", tc.write, got, tc.want)
		}
	}
	unstableOnly := Name{Unstable: "org.example.y", Write: WriteBoth}
	if got := unstableOnly.Reads(); !slices.Equal(got, []string{"org.example.y"}) {
		t.Errorf("unstable-only Reads = %q", got)
	}
	if got := unstableOnly.Writes(); !slices.Equal(got, []string{"org.example.y"}) {
		t.Errorf("unstable-only Writes = %q", got)
	}
}

func TestFloorLeavesNoFallbacks(t *testing.T) {
	for _, p := range All() {
		if p.Status != Released || p.Spec.GreaterThan(spec.Floor) {
			continue
		}
		for _, n := range p.names {
			if n.Unstable != "" && n.Keep == "" {
				t.Errorf("%s is in %s, which every supported homeserver has (Floor %s): remove the unstable form %q and the code that falls back to it, or set Keep to why other implementations still need it", p, p.Spec, spec.Floor, n.Unstable)
			}
		}
		for _, name := range p.mautrix {
			if markedMautrixName.MatchString(name) {
				t.Errorf("%s is in %s, which every supported homeserver has (Floor %s): move off mautrix's %s and remove the fallback", p, p.Spec, spec.Floor, name)
			}
		}
		for _, f := range p.features {
			t.Errorf("%s is in %s, which every supported homeserver has (Floor %s): remove the /versions check for %q", p, p.Spec, spec.Floor, f.UnstableFlag)
		}
	}
}

func TestTargetChangelogProposals(t *testing.T) {
	byNumber := map[int]*Proposal{}
	for _, p := range All() {
		byNumber[p.Number] = p
	}
	for _, c := range spec.TargetChanges() {
		for _, n := range c.MSCs {
			p := byNumber[n]
			r, _ := spec.Reviewed(c)
			switch {
			case p == nil && r.Disposition == spec.Implemented:
				t.Errorf("MSC%d is in %s and Crychic implements it: register it", n, spec.Target)
			case p != nil && (p.Status != Released || p.Spec != spec.Target):
				t.Errorf("%s is in %s: set Status Released and Spec to it", p, spec.Target)
			}
		}
	}
}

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
		if len(p.amended) == 0 {
			t.Errorf("%s: name the spec sections it amends with amends", p)
		}
		for _, s := range p.amended {
			if p.Status == Released && s.Since.GreaterThan(p.Spec) {
				t.Errorf("%s is in %s, but the section %q it amends came in %s", p, p.Spec, s.Title, s.Since)
			}
		}
	}
}
