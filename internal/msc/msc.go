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

// Proposal is an MSC Crychic implements.
type Proposal struct {
	Number int
	Title  string
	Status Status
	// Spec is the first spec release with the proposal, set when Released.
	Spec mautrix.SpecVersion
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

// Name is an identifier a proposal defines, such as an event type, a
// content, capability or profile field key, an error code or an endpoint
// prefix. Either form is empty when the proposal defines none.
type Name struct {
	MSC      *Proposal
	Stable   string
	Unstable string
}
