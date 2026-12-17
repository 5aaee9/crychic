// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package spec

import (
	"regexp"
	"slices"
	"strings"
	"sync"
)

var (
	// nameRef matches an identifier in the spec's m. namespace that no other
	// identifier character precedes, as the generator reads them.
	nameRef = regexp.MustCompile(`(?:^|[^\w.$-])(m\.[a-z0-9_]+(?:[.-][a-z0-9_]+)*)`)
	pathDot = regexp.MustCompile(`([^\\])\.`)
)

// NamesIn lists the m.* identifiers in text, such as a Go string literal. In
// a gjson path, which escapes the dots inside a key, the other dots end one.
func NamesIn(text string) []string {
	if strings.Contains(text, `\.`) {
		text = pathDot.ReplaceAllString(text, "$1 ")
	}
	var out []string
	for _, m := range nameRef.FindAllStringSubmatch(strings.ReplaceAll(text, "\\", ""), -1) {
		out = append(out, m[1])
	}
	return out
}

var children = sync.OnceValue(func() map[*Section][]*Section {
	out := map[*Section][]*Section{}
	for _, s := range All() {
		if s.Parent != nil {
			out[s.Parent] = append(out[s.Parent], s)
		}
	}
	return out
})

// Names reports whether s or one of its subsections names name in Target:
// an m.* identifier, an error code, a property name, an endpoint path or a
// word of a code span. A path also matches the longer ones it starts, so an
// endpoint prefix matches its endpoints.
func (s *Section) Names(name string) bool {
	if slices.ContainsFunc(releasedNames[s], func(n string) bool { return n == name || strings.HasPrefix(n, name+"/") }) {
		return true
	}
	return slices.ContainsFunc(children()[s], func(c *Section) bool { return c.Names(name) })
}

// Released reports whether Target names name, or name is a namespace, such
// as m.login, of identifiers it names, in its sections or in the APIs the
// section tree leaves out.
func Released(name string) bool {
	if slices.Contains(otherAPINames, name) {
		return true
	}
	for _, names := range releasedNames {
		if slices.ContainsFunc(names, func(n string) bool { return n == name || strings.HasPrefix(n, name+".") }) {
			return true
		}
	}
	return false
}

// Upcoming reports whether only the spec's main branch names name.
func Upcoming(name string) bool {
	for _, names := range nextNames {
		if slices.Contains(names, name) {
			return true
		}
	}
	return false
}
