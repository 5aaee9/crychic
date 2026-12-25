// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"net/url"
	"regexp"
	"strings"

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

// CompleteLinkURL returns the address a link to href opens. Some senders
// write a site without its scheme, as in example.org/docs or
// //example.org; such a link opens over https. Any other href stays as
// written.
func CompleteLinkURL(href string) string {
	s := strings.TrimSpace(href)
	site := strings.TrimPrefix(s, "//")
	if _, ok := bareSite(site); ok {
		return "https://" + site
	}
	return href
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
