// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"net/url"
	"regexp"
	"strings"
	"unicode"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
	"golang.org/x/net/idna"
	"golang.org/x/net/publicsuffix"

	"crychic/internal/matrix/mxlink"
)

// Caution is a set of ways a message's HTML may mislead its reader.
type Caution uint8

const (
	// CautionDisguisedLink is a link whose text shows another site or
	// address than it opens, or whose site's name mixes scripts to look
	// like another.
	CautionDisguisedLink Caution = 1 << iota
	// CautionFakeMention is a link whose text shows another user or room
	// than it points to.
	CautionFakeMention
	// CautionExternalImage is an image from outside Matrix, which is not
	// loaded: loading it would tell its host who reads the message.
	CautionExternalImage
)

// Cautions returns the cautions of a message's formatted body.
func Cautions(formattedBody string) Caution {
	if formattedBody == "" {
		return 0
	}
	nodes, err := html.ParseFragment(strings.NewReader(formattedBody),
		&html.Node{Type: html.ElementNode, DataAtom: atom.Body, Data: "body"})
	if err != nil {
		return 0
	}
	var c Caution
	for _, n := range nodes {
		c |= cautionsOf(n)
	}
	return c
}

// cautionsOf returns the cautions of n and what it holds.
func cautionsOf(n *html.Node) Caution {
	if n.Type != html.ElementNode {
		return 0
	}
	var c Caution
	switch n.DataAtom {
	case atom.Img:
		if src := strings.TrimSpace(attrOf(n, "src")); src != "" && !strings.HasPrefix(src, "mxc://") {
			c |= CautionExternalImage
		}
	case atom.A:
		text := nodeText(n)
		href := CompleteLinkURL(attrOf(n, "href"))
		if link, ok := mxlink.Parse(href); ok {
			if FakeMention(text, link) {
				c |= CautionFakeMention
			}
		} else if DisguisedLink(text, href) {
			c |= CautionDisguisedLink
		}
	}
	for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
		c |= cautionsOf(ch)
	}
	return c
}

func attrOf(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Namespace == "" && strings.EqualFold(a.Key, key) {
			return a.Val
		}
	}
	return ""
}

func nodeText(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.TextNode {
			b.WriteString(n.Data)
		}
		for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
			walk(ch)
		}
	}
	walk(n)
	return strings.Join(strings.Fields(b.String()), " ")
}

// FakeMention reports whether a link to link shows another user or room
// as its text: a Matrix ID, alias or link that is not its target's. Text
// that is a name, as clients write mentions, is not one.
func FakeMention(text string, link mxlink.Link) bool {
	text = strings.TrimSpace(text)
	shown := text
	if l, ok := mxlink.Parse(text); ok {
		shown = string(l.User)
		if shown == "" {
			shown = l.Room
		}
	} else if !looksLikeMatrixID(text) {
		return false
	}
	target := string(link.User)
	if target == "" {
		target = link.Room
	}
	return !strings.EqualFold(shown, target)
}

// looksLikeMatrixID reports text written as a user ID, room alias or
// room ID with its server: @name:server, #alias:server, !id:server.
func looksLikeMatrixID(s string) bool {
	if len(s) < 4 || !strings.ContainsRune("@#!", rune(s[0])) {
		return false
	}
	local, server, ok := strings.Cut(s[1:], ":")
	return ok && local != "" && server != "" && !strings.ContainsFunc(s, unicode.IsSpace)
}

// bareAddress matches text written as a site without its scheme, such as
// example.org or www.example.org/path.
var bareAddress = regexp.MustCompile(`^[\p{L}\p{N}][\p{L}\p{N}-]*(?:\.[\p{L}\p{N}][\p{L}\p{N}-]*)+\.?(?::\d+)?(?:[/?#]\S*)?$`)

// bareEmail matches text written as an email address.
var bareEmail = regexp.MustCompile(`^[^\s@/:]+@[^\s@/:]+\.[^\s@/:]+$`)

// DisguisedLink reports whether a link to href with text misleads: its
// text is a web or email address other than the one it opens, or the
// site it opens has a name that mixes scripts to look like another
// (раypal.com with a Cyrillic а). A web address in the text must be the
// link's exactly, its path, query and fragment included; only how it is
// written may differ: a missing scheme, letter case in the scheme and
// host, an empty path for /, and percent-encoding.
func DisguisedLink(text, href string) bool {
	href = CompleteLinkURL(href)
	target, err := url.Parse(strings.TrimSpace(href))
	if err != nil {
		return false
	}
	scheme := strings.ToLower(target.Scheme)
	web := scheme == "http" || scheme == "https" || scheme == "ftp"
	if web && mixedScriptHost(target.Hostname()) {
		return true
	}
	text = strings.TrimSpace(text)
	if text == "" || strings.EqualFold(text, strings.TrimSpace(href)) {
		return false
	}
	if bareEmail.MatchString(text) {
		if scheme != "mailto" {
			return true
		}
		addr, _, _ := strings.Cut(target.Opaque+target.Path, "?")
		return !strings.EqualFold(addr, text)
	}
	shown, ok := shownAddress(text)
	if !ok {
		return false
	}
	return !web || !sameAddress(shown, target)
}

// shownAddress returns the web address text shows, if it is one. Text
// without a scheme has none in the address.
func shownAddress(text string) (*url.URL, bool) {
	if strings.Contains(text, "://") {
		u, err := url.Parse(text)
		if err != nil || u.Hostname() == "" {
			return nil, false
		}
		return u, true
	}
	return bareSite(text)
}

// bareSite returns the address text writes as a site without its scheme,
// such as example.org/docs, if it is one.
func bareSite(text string) (*url.URL, bool) {
	if !bareAddress.MatchString(text) {
		return nil, false
	}
	u, err := url.Parse("//" + text)
	if err != nil {
		return nil, false
	}
	// Only a name under a real top-level domain is an address, so file
	// names such as report.pdf are not.
	if _, icann := publicsuffix.PublicSuffix(normalHost(u.Hostname())); !icann {
		return nil, false
	}
	return u, true
}

// sameAddress reports whether shown, as text writes it, is target.
func sameAddress(shown, target *url.URL) bool {
	if shown.Scheme != "" && !strings.EqualFold(shown.Scheme, target.Scheme) {
		return false
	}
	path := func(u *url.URL) string {
		if u.Path == "" {
			return "/"
		}
		return u.Path
	}
	query := func(u *url.URL) string {
		if q, err := url.QueryUnescape(u.RawQuery); err == nil {
			return q
		}
		return u.RawQuery
	}
	return normalHost(shown.Hostname()) == normalHost(target.Hostname()) &&
		shown.Port() == target.Port() &&
		shown.User.String() == target.User.String() &&
		path(shown) == path(target) &&
		query(shown) == query(target) &&
		shown.Fragment == target.Fragment
}

func normalHost(host string) string {
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if a, err := idna.Lookup.ToASCII(host); err == nil {
		host = a
	}
	return host
}

// mixedScriptHost reports whether a label of host mixes Latin, Cyrillic
// and Greek letters, as names made to look like others do.
func mixedScriptHost(host string) bool {
	u, err := idna.Lookup.ToUnicode(strings.ToLower(host))
	if err != nil {
		u = host
	}
	for label := range strings.SplitSeq(u, ".") {
		var latin, cyrillic, greek bool
		for _, r := range label {
			switch {
			case unicode.Is(unicode.Latin, r):
				latin = true
			case unicode.Is(unicode.Cyrillic, r):
				cyrillic = true
			case unicode.Is(unicode.Greek, r):
				greek = true
			}
		}
		if (latin && cyrillic) || (latin && greek) || (cyrillic && greek) {
			return true
		}
	}
	return false
}
