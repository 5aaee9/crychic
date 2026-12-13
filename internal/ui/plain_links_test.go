// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo/base/textview"
)

func plainTextLinkURLs(body string) []string {
	var out []string
	for _, b := range plainTextLinksDocument(body).Blocks {
		p, ok := b.(textview.Paragraph)
		if !ok {
			continue
		}
		for _, in := range p.Content {
			if l, ok := in.(textview.Link); ok {
				out = append(out, l.URL)
			}
		}
	}
	return out
}

func TestPlainTextLinksDocumentURLBoundaries(t *testing.T) {
	cases := []struct {
		body string
		want []string
	}{
		{"see https://example.org/docs.", []string{"https://example.org/docs"}},
		{"see https://example.org/a?x=(1)&y=2, ok", []string{"https://example.org/a?x=(1)&y=2"}},
		{"(https://example.org/a_(b))", []string{"https://example.org/a_(b)"}},
		{"mail a@example.org, not a link", nil},
		{"https://example.org/a and http://example.org/b!", []string{"https://example.org/a", "http://example.org/b"}},
	}
	for _, c := range cases {
		got := plainTextLinkURLs(c.body)
		if len(got) != len(c.want) {
			t.Fatalf("plainTextLinkURLs(%q) = %v, want %v", c.body, got, c.want)
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Fatalf("plainTextLinkURLs(%q) = %v, want %v", c.body, got, c.want)
			}
		}
	}
}

func TestHTMLBareURLsBecomeLinks(t *testing.T) {
	doc := rewriteDocumentLinks(textview.ParseHTML(
		`<a href="https://matrix.to/#/@bob:example.org">Bob</a> see https://example.org/x, and <code>https://example.org/code</code>`))
	p, ok := doc.Blocks[0].(textview.Paragraph)
	if !ok {
		t.Fatalf("block = %T, want Paragraph", doc.Blocks[0])
	}
	var names, urls []string
	for _, in := range p.Content {
		if c, ok := in.(textview.Custom); ok {
			names = append(names, c.Name)
			if c.Name == "link" {
				urls = append(urls, c.Attributes["url"])
			}
		}
	}
	if want := []string{"mx_mention", "link"}; !slices.Equal(names, want) {
		t.Fatalf("custom inlines = %v, want %v", names, want)
	}
	if want := []string{"https://example.org/x"}; !slices.Equal(urls, want) {
		t.Fatalf("link URLs = %v, want %v", urls, want)
	}
}

func TestSafeExternalURLSchemes(t *testing.T) {
	for _, u := range []string{
		"https://example.org", "http://example.org", "ftp://example.org/f",
		"mailto:a@example.org", "magnet:?xt=urn:btih:abc", " HTTPS://example.org ",
	} {
		if !isSafeExternalURL(u) {
			t.Errorf("isSafeExternalURL(%q) = false, want true", u)
		}
	}
	for _, u := range []string{"javascript:alert(1)", "file:///etc/passwd", "data:text/html,x", "example.org", ""} {
		if isSafeExternalURL(u) {
			t.Errorf("isSafeExternalURL(%q) = true, want false", u)
		}
	}
}

func TestHTMLImagesOnlyLoadFromMXC(t *testing.T) {
	doc := rewriteDocumentLinks(textview.ParseHTML(
		`<img src="mxc://example.org/a" alt=":a:"> <img src="https://example.org/b.png" alt="B"> ` +
			`<img src="https://example.org/c.png" title="C"> <img src="https://example.org/d.png">`))
	p, ok := doc.Blocks[0].(textview.Paragraph)
	if !ok {
		t.Fatalf("block = %T, want Paragraph", doc.Blocks[0])
	}
	var got []string
	for _, in := range p.Content {
		switch v := in.(type) {
		case textview.Image:
			t.Fatalf("image %q kept, want none", v.Src)
		case textview.Custom:
			got = append(got, v.Name+":"+v.Attributes["src"])
		case textview.Text:
			got = append(got, v.Text)
		}
	}
	want := []string{"mx_emoticon:mxc://example.org/a", " ", "B", " ", "C", " "}
	if !slices.Equal(got, want) {
		t.Fatalf("content = %q, want %q", got, want)
	}
}
