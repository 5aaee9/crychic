// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package applog

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"slices"
	"strings"
)

// publicServers keep their names in exports: they identify no one, and
// whether a bug involves matrix.org often matters.
var publicServers = []string{"matrix.org"}

const serverPattern = `(?:localhost|[A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)+)`

var (
	serverFieldRe = regexp.MustCompile(`"(server|server_name|homeserver)":"([^"\\]*)"`)
	mxcRe         = regexp.MustCompile(`mxc://([^/\s"\\]+)/([A-Za-z0-9_-]+)`)
	urlHostRe     = regexp.MustCompile(`\b((?:https?|wss?)://)([^/\s"\\?#]+)`)
	// Identifiers inside URL paths are percent-encoded (%40 @, %21 !, %23 #,
	// %24 $, %3A :).
	encodedIDRe     = regexp.MustCompile(`(?i)(%40|%21|%23|%24)([A-Za-z0-9._=~+-]+)%3A(` + serverPattern + `)`)
	encodedOpaqueRe = regexp.MustCompile(`(?i)(%21|%24)([A-Za-z0-9_-]{43})`)
	idRe            = regexp.MustCompile(`([@!#$])([^\s:"\\/@!#$<>]+):(` + serverPattern + `(?::\d+)?)`)
	// Room v12 room IDs and room v4+ event IDs carry no server part.
	opaqueIDRe = regexp.MustCompile(`([!$])([A-Za-z0-9+/_-]{43})`)
)

var sigilKinds = map[string]byte{"@": 'u', "!": 'r', "#": 'a', "$": 'e'}

// redactor replaces Matrix identifiers and server names with aliases keyed
// by a secret of its own, so lines within one export still correlate while
// separate exports cannot be linked.
type redactor struct {
	key []byte
	// homeRe matches the user's home directory, which names the account.
	homeRe *regexp.Regexp
}

// newRedactor returns a redactor that also shortens home to ~; an empty
// home is left alone.
func newRedactor(home string) *redactor {
	key := make([]byte, 32)
	rand.Read(key)
	return &redactor{key: key, homeRe: homePattern(home)}
}

// homePattern matches home as logs spell it: as is, with forward slashes,
// and with backslashes escaped by JSON. Windows paths match case-insensitively
// because its file system ignores case.
func homePattern(home string) *regexp.Regexp {
	home = strings.TrimRight(home, "/\\")
	if home == "" {
		return nil
	}
	variants := map[string]bool{home: true}
	variants[strings.ReplaceAll(home, "\\", "/")] = true
	variants[strings.ReplaceAll(home, "\\", "\\\\")] = true
	var alts []string
	for v := range variants {
		alts = append(alts, regexp.QuoteMeta(v))
	}
	// Longest first, so the escaped spelling wins over its unescaped prefix.
	slices.SortFunc(alts, func(a, b string) int { return len(b) - len(a) })
	flags := ""
	if driveRe.MatchString(home) {
		flags = "(?i)"
	}
	return regexp.MustCompile(flags + "(?:" + strings.Join(alts, "|") + ")" + `([/\\"\s]|$)`)
}

var driveRe = regexp.MustCompile(`^[A-Za-z]:`)

func (r *redactor) alias(kind byte, s string) string {
	m := hmac.New(sha256.New, r.key)
	m.Write([]byte{kind})
	m.Write([]byte(s))
	return string(kind) + "-" + hex.EncodeToString(m.Sum(nil)[:4])
}

func (r *redactor) server(name string) string {
	host := strings.ToLower(name)
	if h, _, ok := strings.Cut(host, ":"); ok {
		host = h
	}
	for _, p := range publicServers {
		if host == p || strings.HasSuffix(host, "."+p) {
			return name
		}
	}
	return r.alias('s', strings.ToLower(name))
}

// text returns s with the home directory shortened to ~ and Matrix identifiers, mxc URIs, URL hosts and server
// fields of JSON log lines replaced by aliases.
func (r *redactor) text(s string) string {
	if r.homeRe != nil {
		s = r.homeRe.ReplaceAllString(s, "~$1")
	}
	s = serverFieldRe.ReplaceAllStringFunc(s, func(m string) string {
		g := serverFieldRe.FindStringSubmatch(m)
		return `"` + g[1] + `":"` + r.server(g[2]) + `"`
	})
	s = mxcRe.ReplaceAllStringFunc(s, func(m string) string {
		g := mxcRe.FindStringSubmatch(m)
		return "mxc://" + r.server(g[1]) + "/" + r.alias('m', g[1]+"/"+g[2])
	})
	s = urlHostRe.ReplaceAllStringFunc(s, func(m string) string {
		g := urlHostRe.FindStringSubmatch(m)
		return g[1] + r.server(g[2])
	})
	s = encodedIDRe.ReplaceAllStringFunc(s, func(m string) string {
		g := encodedIDRe.FindStringSubmatch(m)
		sigil := strings.ToUpper(g[1])
		kind := map[string]byte{"%40": 'u', "%21": 'r', "%23": 'a', "%24": 'e'}[sigil]
		server := strings.ToLower(g[3])
		return g[1] + r.alias(kind, g[2]+":"+server) + "%3A" + r.server(g[3])
	})
	s = encodedOpaqueRe.ReplaceAllStringFunc(s, func(m string) string {
		g := encodedOpaqueRe.FindStringSubmatch(m)
		kind := map[string]byte{"%21": 'r', "%24": 'e'}[strings.ToUpper(g[1])]
		return g[1] + r.alias(kind, g[2])
	})
	s = idRe.ReplaceAllStringFunc(s, func(m string) string {
		g := idRe.FindStringSubmatch(m)
		return g[1] + r.alias(sigilKinds[g[1]], g[2]+":"+strings.ToLower(g[3])) + ":" + r.server(g[3])
	})
	return opaqueIDRe.ReplaceAllStringFunc(s, func(m string) string {
		return m[:1] + r.alias(sigilKinds[m[:1]], m[1:])
	})
}
