// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package msc names the Matrix spec proposals (MSCs) Crychic implements and
// the identifiers they define. Each identifier's stable and unstable forms
// are declared here once, in the file of its proposal, so code elsewhere
// never spells a proposal-prefixed name.
package msc

import (
	"cmp"
	"slices"
	"strconv"

	"maunium.net/go/mautrix"
)

// Status is how far a proposal has come.
type Status uint8

const (
	// Open is under review.
	Open Status = iota
	// Accepted passed review but is not written into the spec yet.
	Accepted
	// Unreleased is in the spec but in no release yet.
	Unreleased
	// Released is in the spec release Proposal.Spec.
	Released
	// Abandoned was closed without acceptance; servers may still serve it.
	Abandoned
)

// Floor is the oldest spec release Crychic supports: it refuses homeservers
// that do not advertise it.
var Floor = mautrix.SpecV11

// Proposal is an MSC Crychic implements.
type Proposal struct {
	Number int
	Title  string
	Status Status
	// Spec is the first spec release with the proposal, set when Released.
	Spec mautrix.SpecVersion

	names    []Name
	features []mautrix.UnstableFeature
}

func (p *Proposal) String() string { return "MSC" + strconv.Itoa(p.Number) }

var proposals []*Proposal

func register(p Proposal) *Proposal {
	proposals = append(proposals, &p)
	return &p
}

// All lists the proposals Crychic implements, by number.
func All() []*Proposal {
	out := slices.Clone(proposals)
	slices.SortFunc(out, func(a, b *Proposal) int { return cmp.Compare(a.Number, b.Number) })
	return out
}

// define declares n as one of p's names.
func (p *Proposal) define(n Name) Name {
	n.MSC = p
	p.names = append(p.names, n)
	return n
}

// feature is p's /versions flag. A homeserver also supports p once it
// advertises the spec release that contains p.
func (p *Proposal) feature(flag string) mautrix.UnstableFeature {
	f := mautrix.UnstableFeature{UnstableFlag: flag, SpecVersion: p.Spec}
	p.features = append(p.features, f)
	return f
}

// Write is which forms of a Name Crychic writes.
type Write uint8

const (
	// WriteNone leaves the form to the feature: the name is only read, or a
	// reply mirrors the form of the event it answers.
	WriteNone Write = iota
	WriteUnstable
	WriteStable
	WriteBoth
)

// Name is an identifier a proposal defines, such as an event type, a
// content, capability or profile field key, an error code or an endpoint
// prefix. Either form is empty when the proposal defines none.
type Name struct {
	MSC      *Proposal
	Stable   string
	Unstable string
	Write    Write
}

// Reads lists the forms to read, in order of precedence: the stable form
// first, as it is what the spec settles on.
func (n Name) Reads() []string {
	return nonEmpty(n.Stable, n.Unstable)
}

// Writes lists the forms Crychic writes.
func (n Name) Writes() []string {
	switch n.Write {
	case WriteUnstable:
		return nonEmpty(n.Unstable)
	case WriteStable:
		return nonEmpty(n.Stable)
	case WriteBoth:
		return nonEmpty(n.Stable, n.Unstable)
	default:
		return nil
	}
}

func nonEmpty(forms ...string) []string {
	out := forms[:0:0]
	for _, f := range forms {
		if f != "" {
			out = append(out, f)
		}
	}
	return out
}
