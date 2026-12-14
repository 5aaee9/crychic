// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package database

import (
	"database/sql/driver"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/liustack/sqlite"
)

// gomuks' event_search keeps a run of Chinese, Japanese or Korean between
// spaces and punctuation as one token, so no word inside it can be found.
// crychic_search indexes the messages that hold such text again, with each
// run split into overlapping pairs of characters, and its own triggers keep
// it in step with gomuks' event table.

// SearchTextFunction is crychic_search_text, which crychic_search's triggers
// call on every connection that writes events.
func SearchTextFunction() sqlite.Option {
	return sqlite.WithFunction("crychic_search_text", 1, func(args []driver.Value) (driver.Value, error) {
		switch v := args[0].(type) {
		case string:
			return searchText(v), nil
		case []byte:
			return searchText(string(v)), nil
		}
		return "", nil
	}, sqlite.Deterministic, sqlite.Innocuous)
}

// searchText is what crychic_search indexes of a message body: nothing when
// it has no Chinese, Japanese or Korean, else the body with each such run
// replaced by its overlapping pairs and then its last character, so that a
// phrase of pairs finds any part of a run and a prefix any one character.
func searchText(body string) string {
	if !strings.ContainsFunc(body, isCJK) {
		return ""
	}
	var b strings.Builder
	eachRun(body, func(run string, cjk bool) {
		if !cjk {
			b.WriteString(run)
			return
		}
		b.WriteByte(' ')
		if utf8.RuneCountInString(run) > 1 {
			writePairs(&b, run)
			b.WriteByte(' ')
		}
		last, _ := utf8.DecodeLastRuneInString(run)
		b.WriteRune(last)
		b.WriteByte(' ')
	})
	return b.String()
}

// MatchQuery turns what the user typed into an FTS5 query matching every
// word in it, so punctuation such as '-' or ':' stays text instead of query
// syntax, and every run of Chinese, Japanese or Korean as the phrase of its
// pairs, or a single character as a prefix. cjk reports whether it had such
// a run.
func MatchQuery(query string) (match string, cjk bool) {
	var b strings.Builder
	eachRun(query, func(run string, isCJKRun bool) {
		if isCJKRun {
			cjk = true
			if b.Len() > 0 {
				b.WriteByte(' ')
			}
			b.WriteByte('"')
			if utf8.RuneCountInString(run) == 1 {
				b.WriteString(run)
				b.WriteString(`"*`)
				return
			}
			writePairs(&b, run)
			b.WriteByte('"')
			return
		}
		for _, w := range strings.FieldsFunc(run, func(r rune) bool { return !isWordRune(r) }) {
			if b.Len() > 0 {
				b.WriteByte(' ')
			}
			b.WriteByte('"')
			b.WriteString(w)
			b.WriteByte('"')
		}
	})
	return b.String(), cjk
}

// writePairs writes the overlapping pairs of characters of run, which has
// at least two, separated by spaces.
func writePairs(b *strings.Builder, run string) {
	prev, size := utf8.DecodeRuneInString(run)
	first := true
	for _, r := range run[size:] {
		if !first {
			b.WriteByte(' ')
		}
		first = false
		b.WriteRune(prev)
		b.WriteRune(r)
		prev = r
	}
}

// eachRun calls f with each maximal run of s that is all CJK or has none.
func eachRun(s string, f func(run string, cjk bool)) {
	start := 0
	inCJK := false
	for i, r := range s {
		if c := isCJK(r); c != inCJK {
			if i > start {
				f(s[start:i], inCJK)
			}
			start, inCJK = i, c
		}
	}
	if start < len(s) {
		f(s[start:], inCJK)
	}
}

// isCJK reports whether r belongs to a script written without spaces between
// words, or, for Korean, with particles joined to them.
func isCJK(r rune) bool {
	return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul) ||
		r == 'ー' // the Katakana prolonged sound mark, of the Common script
}

func isWordRune(r rune) bool {
	return r == '_' || unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r)
}
