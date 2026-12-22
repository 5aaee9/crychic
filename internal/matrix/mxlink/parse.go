// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package mxlink

import (
	"net/url"
	"regexp"
	"strings"

	"maunium.net/go/mautrix/id"
)

var (
	mxUserIDRe    = regexp.MustCompile("@" + LocalpartAndServer)
	mxRoomAliasRe = regexp.MustCompile("#" + LocalpartAndServer)
	// Room v12 IDs carry no server part.
	mxRoomIDRe = regexp.MustCompile(`![a-zA-Z0-9._=\-/+]+(?::[a-zA-Z0-9.-]+(?::[0-9]+)?)?`)
)

// Link is a parsed matrix: URI or matrix.to-style permalink. Exactly
// one of User or Room is set; Event is set only together with Room.
type Link struct {
	User  id.UserID
	Room  string // #alias:server or !id, with or without a server part
	Event id.EventID
	Via   []string
}

// Parse parses a matrix: URI (matrix:u/, matrix:r/, matrix:roomid/,
// optionally with /e/<event>) or a supported permalink.
func Parse(raw string) (Link, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return Link{}, false
	}
	var uri *id.MatrixURI
	switch {
	case u.Scheme == "matrix":
		uri, err = id.ProcessMatrixURI(u)
		if err != nil {
			return Link{}, false
		}
		// mautrix only reads the event segment under matrix:roomid/, but the
		// matrix: URI scheme allows it under matrix:r/ too.
		if parts := strings.Split(u.Opaque, "/"); len(parts) == 4 && uri.Sigil2 == 0 {
			if uri.Sigil1 != '#' || (parts[2] != "e" && parts[2] != "event") {
				return Link{}, false
			}
			ev, err := url.PathUnescape(parts[3])
			if err != nil {
				return Link{}, false
			}
			uri.Sigil2, uri.MXID2 = '$', ev
		}
	case IsPermalinkURL(u):
		// ProcessMatrixToURL only accepts matrix.to hosts; the format is the same.
		mt := *u
		mt.Host = "matrix.to"
		uri, err = id.ProcessMatrixToURL(&mt)
		if err != nil {
			return Link{}, false
		}
	default:
		return Link{}, false
	}

	link := Link{Via: uri.Via}
	switch uri.Sigil2 {
	case 0:
	case '$':
		if uri.Sigil1 == '@' || uri.MXID2 == "" || strings.ContainsAny(uri.MXID2, " \t\n\r/") {
			return Link{}, false
		}
		link.Event = id.EventID("$" + uri.MXID2)
	default:
		return Link{}, false
	}
	switch uri.Sigil1 {
	case '@':
		if !fullMatch(mxUserIDRe, "@"+uri.MXID1) {
			return Link{}, false
		}
		link.User = id.UserID("@" + uri.MXID1)
	case '#':
		if !fullMatch(mxRoomAliasRe, "#"+uri.MXID1) {
			return Link{}, false
		}
		link.Room = "#" + uri.MXID1
	case '!':
		if !fullMatch(mxRoomIDRe, "!"+uri.MXID1) {
			return Link{}, false
		}
		link.Room = "!" + uri.MXID1
	default:
		return Link{}, false
	}
	return link, true
}

func fullMatch(re *regexp.Regexp, s string) bool {
	loc := re.FindStringIndex(s)
	return loc != nil && loc[0] == 0 && loc[1] == len(s)
}

const matrixURIScheme = "matrix:"

// Segment is either a plain text chunk or a bare Matrix reference:
// a #alias:server token or a matrix: URI.
type Segment struct {
	Text string
	Link
}

func IsBoundaryBefore(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '(' || b == '[' || b == '"' || b == '\'' || b == ',' || b == ';'
}

func trimRoomAliasTrailing(raw string) string {
	for len(raw) > 0 {
		last := raw[len(raw)-1]
		if last == '.' || last == ',' || last == ';' || last == ':' || last == '!' || last == '?' || last == ')' || last == ']' {
			raw = raw[:len(raw)-1]
		} else {
			break
		}
	}
	return raw
}

// SplitBareRefs splits plain text into alternating text chunks and bare
// Matrix references (@user:server, #alias:server and matrix: URIs). Invalid
// matrix: URIs stay plain text.
func SplitBareRefs(text string) []Segment {
	if !strings.Contains(text, ":") || (!strings.Contains(text, "#") && !strings.Contains(text, "@") && !strings.Contains(text, matrixURIScheme)) {
		return []Segment{{Text: text}}
	}
	var out []Segment
	pos := 0
	n := len(text)
	for i := 0; i < n; {
		if i == 0 || IsBoundaryBefore(text[i-1]) {
			if seg, ok := BareRefAt(text[i:]); ok {
				if i > pos {
					out = append(out, Segment{Text: text[pos:i]})
				}
				out = append(out, seg)
				i += len(seg.Text)
				pos = i
				continue
			}
		}
		i++
	}
	if len(out) == 0 {
		return []Segment{{Text: text}}
	}
	if pos < n {
		out = append(out, Segment{Text: text[pos:]})
	}
	return out
}

// BareRefAt matches a bare Matrix reference at the start of s.
func BareRefAt(s string) (Segment, bool) {
	switch {
	case s[0] == '@':
		if loc := mxUserIDRe.FindStringIndex(s); loc != nil && loc[0] == 0 {
			raw := trimRoomAliasTrailing(s[:loc[1]])
			if strings.Contains(raw, ":") && len(raw) > 3 && mxUserIDRe.FindString(raw) == raw {
				return Segment{Text: raw, Link: Link{User: id.UserID(raw)}}, true
			}
		}
	case s[0] == '#':
		if loc := mxRoomAliasRe.FindStringIndex(s); loc != nil && loc[0] == 0 {
			raw := trimRoomAliasTrailing(s[:loc[1]])
			if strings.Contains(raw, ":") && len(raw) > 3 && mxRoomAliasRe.FindString(raw) == raw {
				return Segment{Text: raw, Link: Link{Room: raw}}, true
			}
		}
	case strings.HasPrefix(s, matrixURIScheme):
		end := strings.IndexAny(s, " \t\n\r<>\"")
		if end < 0 {
			end = len(s)
		}
		raw := trimRoomAliasTrailing(s[:end])
		if link, ok := Parse(raw); ok {
			return Segment{Text: raw, Link: link}, true
		}
	}
	return Segment{}, false
}

func RoomIDAt(s string) string {
	if loc := mxRoomIDRe.FindStringIndex(s); loc != nil && loc[0] == 0 {
		raw := trimRoomAliasTrailing(s[:loc[1]])
		if len(raw) > 2 && fullMatch(mxRoomIDRe, raw) {
			return raw
		}
	}
	return ""
}
