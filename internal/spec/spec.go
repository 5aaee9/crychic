// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package spec names the Matrix specification Crychic follows: the oldest
// release it supports, the release it conforms to, and the sections of the
// spec that proposals in internal/msc amend. The *_gen.go files come from
// the spec sources the dev shell pins; regenerate them with go generate.
package spec

//go:generate go run ./internal/gen

import "maunium.net/go/mautrix"

// Floor is the oldest spec release Crychic supports: it refuses homeservers
// that do not advertise it.
var Floor = mautrix.SpecV11

// Section is a part of the spec: a section of the Client-Server API or a
// module and its subsections, a room version, or a section of another spec
// document.
type Section struct {
	// Title is the section's heading.
	Title string
	// Doc is the spec document, as in https://spec.matrix.org/latest/<Doc>/.
	Doc string
	// Anchor is the heading's fragment in Doc, empty for the whole document.
	Anchor string
	// Parent is the section this one is part of, nil for a top-level one.
	Parent *Section
	// DesktopRequired is whether a desktop client must implement the
	// section: core Client-Server sections, the modules the spec's Desktop
	// feature profile requires, and the supporting documents.
	DesktopRequired bool
	// Since is the release that added the section, empty when the spec marks
	// none.
	Since mautrix.SpecVersion
}

var sections []*Section

func section(s Section) *Section {
	sections = append(sections, &s)
	return &s
}

// All lists the sections.
func All() []*Section { return sections }

func release(v string) mautrix.SpecVersion { return mautrix.MustParseSpecVersion("v" + v) }
