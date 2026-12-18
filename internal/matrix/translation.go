// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"mvdan.cc/xurls/v2"

	"crychic/internal/state"
	"crychic/internal/translation"
)

// BuildTranslationRequest snapshots the displayed content, after reply and edit
// processing. Only Matrix HTML populates FormattedBody during decoding.
func BuildTranslationRequest(message *state.Message, languages translation.LanguagePair) (translation.MessageRef, translation.Request, bool) {
	if message == nil || message.IsIgnored || message.IsRedacted || message.IsPending || message.DecryptionError != "" ||
		message.RoomID == "" || message.EventID == "" || message.IsSticker ||
		(message.MediaMXC != "" && message.MediaFilename != "" && message.Body == message.MediaFilename &&
			strings.TrimSpace(message.FormattedBody) == "") {
		return translation.MessageRef{}, translation.Request{}, false
	}
	body, format := message.Body, translation.TextPlain
	if strings.TrimSpace(message.FormattedBody) != "" {
		body, format = message.FormattedBody, translation.TextHTML
	} else if strings.TrimSpace(body) == "" {
		return translation.MessageRef{}, translation.Request{}, false
	}
	ref := translation.MessageRef{RoomID: string(message.RoomID), EventID: string(message.EventID)}
	return ref, translation.Request{
		Languages: languages,
		Format:    format,
		Segments:  []translation.Segment{{Text: body}},
	}, true
}

var (
	draftURLRe         = xurls.Relaxed()
	draftPlaceholderRe = regexp.MustCompile("(?i)CRYCHICTOKEN[0-9]+XZ*")
)

// ProtectedDraft holds a composer draft with code spans, Matrix references,
// URLs, and custom emoji shortcodes replaced by placeholders so translation
// backends preserve them intact.
type ProtectedDraft struct {
	masked          string
	hasTranslatable bool
	replacements    map[string]string
}

func (d ProtectedDraft) MaskedText() string        { return d.masked }
func (d ProtectedDraft) HasTranslatableText() bool { return d.hasTranslatable }

// Restore substitutes placeholders back with their original draft tokens.
func (d ProtectedDraft) Restore(translated string) string {
	if len(d.replacements) == 0 || translated == "" {
		return translated
	}
	return draftPlaceholderRe.ReplaceAllStringFunc(translated, func(match string) string {
		if orig, ok := d.replacements[strings.ToLower(match)]; ok {
			return orig
		}
		return match
	})
}

// ProtectDraftForTranslation masks Markdown code blocks/spans, Matrix mentions
// and URIs, URLs, and :shortcode: custom emojis in text before sending it to a
// translation provider.
func ProtectDraftForTranslation(text string) ProtectedDraft {
	if text == "" {
		return ProtectedDraft{}
	}
	var masked strings.Builder
	masked.Grow(len(text) + 32)
	replacements := make(map[string]string)
	nextIdx := 0
	hasTranslatable := false

	emitProtected := func(raw string) {
		tok := fmt.Sprintf("CRYCHICTOKEN%dX", nextIdx)
		for strings.Contains(text, tok) {
			tok += "Z"
		}
		nextIdx++
		replacements[strings.ToLower(tok)] = raw
		masked.WriteString(tok)
	}

	emitProse := func(prose string) {
		urlSpans := draftURLRe.FindAllStringIndex(prose, -1)
		urlIdx := 0
		n := len(prose)
		for i := 0; i < n; {
			for urlIdx < len(urlSpans) && urlSpans[urlIdx][1] <= i {
				urlIdx++
			}
			// Bare Matrix references (@user:server, #alias:server, !room:server, matrix:...)
			if i == 0 || isRoomAliasBoundaryBefore(prose[i-1]) {
				if seg, ok := bareMatrixRefAt(prose[i:]); ok {
					emitProtected(seg.Text)
					i += len(seg.Text)
					continue
				}
				if prose[i] == '!' {
					if loc := mxRoomIDRe.FindStringIndex(prose[i:]); loc != nil && loc[0] == 0 {
						raw := trimRoomAliasTrailing(prose[i : i+loc[1]])
						if len(raw) > 2 && fullMatch(mxRoomIDRe, raw) {
							emitProtected(raw)
							i += len(raw)
							continue
						}
					}
				}
			}
			// URLs matched at this position when preceded by a non-alphanumeric boundary.
			if urlIdx < len(urlSpans) && urlSpans[urlIdx][0] == i && (i == 0 || !isASCIIAlphaNum(prose[i-1])) {
				raw := trimUnmatchedURLParens(prose[i:urlSpans[urlIdx][1]])
				if raw != "" {
					emitProtected(raw)
					i += len(raw)
					continue
				}
			}
			// Custom emoji :shortcode: tokens.
			if prose[i] == ':' && (i == 0 || !isASCIIAlphaNum(prose[i-1])) {
				if scLen, ok := matchShortcodeToken(prose[i:]); ok {
					emitProtected(prose[i : i+scLen])
					i += scLen
					continue
				}
			}
			r, size := utf8.DecodeRuneInString(prose[i:])
			if unicode.IsLetter(r) {
				hasTranslatable = true
			}
			masked.WriteString(prose[i : i+size])
			i += size
		}
	}

	n := len(text)
	proseStart := 0
	for i := 0; i < n; {
		// Fenced code blocks at line start (backticks or tildes).
		if i == 0 || text[i-1] == '\n' {
			if fenceEnd, ok := matchFencedCodeBlock(text[i:]); ok {
				if i > proseStart {
					emitProse(text[proseStart:i])
				}
				emitProtected(text[i : i+fenceEnd])
				i += fenceEnd
				proseStart = i
				continue
			}
		}
		// Inline code spans with matching backtick counts.
		if text[i] == '`' {
			ticks := 0
			for i+ticks < n && text[i+ticks] == '`' {
				ticks++
			}
			if closeEnd, ok := findClosingBackticks(text[i+ticks:], ticks); ok {
				if i > proseStart {
					emitProse(text[proseStart:i])
				}
				emitProtected(text[i : i+ticks+closeEnd])
				i += ticks + closeEnd
				proseStart = i
				continue
			}
			i += ticks
			continue
		}
		i++
	}
	if proseStart < n {
		emitProse(text[proseStart:])
	}
	if len(replacements) == 0 {
		replacements = nil
	}
	return ProtectedDraft{
		masked:          masked.String(),
		hasTranslatable: hasTranslatable,
		replacements:    replacements,
	}
}

func isASCIIAlphaNum(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9'
}

func trimUnmatchedURLParens(raw string) string {
	for strings.HasSuffix(raw, ")") && strings.Count(raw, "(") < strings.Count(raw, ")") {
		raw = raw[:len(raw)-1]
	}
	return raw
}

func matchShortcodeToken(s string) (int, bool) {
	hasMarker := false
	j := 1
	for j < len(s) {
		b := s[j]
		if b == ':' {
			if j > 1 && hasMarker {
				return j + 1, true
			}
			return 0, false
		}
		switch {
		case b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b == '_' || b == '+' || b == '-':
			hasMarker = true
		case b >= '0' && b <= '9' || b == '.':
		default:
			return 0, false
		}
		j++
	}
	return 0, false
}

func findClosingBackticks(s string, count int) (int, bool) {
	for i := 0; i < len(s); {
		if s[i] != '`' {
			i++
			continue
		}
		j := i
		for j < len(s) && s[j] == '`' {
			j++
		}
		if j-i == count {
			return j, true
		}
		i = j
	}
	return 0, false
}

func matchFencedCodeBlock(s string) (int, bool) {
	i := 0
	for i < len(s) && i < 3 && s[i] == ' ' {
		i++
	}
	if i >= len(s) || (s[i] != '`' && s[i] != '~') {
		return 0, false
	}
	fenceChar := s[i]
	fenceLen := 0
	for i+fenceLen < len(s) && s[i+fenceLen] == fenceChar {
		fenceLen++
	}
	if fenceLen < 3 {
		return 0, false
	}
	lineEnd := strings.IndexByte(s[i+fenceLen:], '\n')
	if lineEnd < 0 {
		return len(s), true
	}
	pos := i + fenceLen + lineEnd + 1
	for pos < len(s) {
		nextNL := strings.IndexByte(s[pos:], '\n')
		var line string
		if nextNL < 0 {
			line = s[pos:]
		} else {
			line = s[pos : pos+nextNL]
		}
		trimmed := strings.TrimLeft(line, " ")
		if len(line)-len(trimmed) <= 3 {
			count := 0
			for count < len(trimmed) && trimmed[count] == fenceChar {
				count++
			}
			if count >= fenceLen && strings.Trim(trimmed[count:], " \t\r") == "" {
				if nextNL < 0 {
					return len(s), true
				}
				return pos + nextNL + 1, true
			}
		}
		if nextNL < 0 {
			return len(s), true
		}
		pos += nextNL + 1
	}
	return len(s), true
}
