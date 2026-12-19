// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"net/url"
	"regexp"

	"mvdan.cc/xurls/v2"
)

// IsWebURL reports whether raw is an absolute http(s) URL.
func IsWebURL(raw string) bool {
	return parseWebURL(raw) != nil
}

func parseWebURL(raw string) *url.URL {
	u, err := url.Parse(raw)
	if err != nil || u == nil || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return nil
	}
	return u
}

func webURLOrEmpty(raw string) string {
	if IsWebURL(raw) {
		return raw
	}
	return ""
}

// PlainURLRe matches http(s) URLs in plain text. xurls handles trailing
// sentence punctuation and unbalanced brackets, which the previous
// hand-written regex plus trimming loop got wrong for cases like
// "(see https://example.org/a_(b))".
var PlainURLRe = func() *regexp.Regexp {
	re, err := xurls.StrictMatchingScheme(`https?`)
	if err != nil {
		panic(err)
	}
	return re
}()
