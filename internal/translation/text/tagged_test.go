// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package text

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestTaggedHTMLRoundTripAndProtection(t *testing.T) {
	source := `<mx-reply><blockquote>quoted text</blockquote></mx-reply>` +
		`<p>究竟什么是<strong>极其</strong> <em><del>Markdown</del></em> <strong>的体验</strong>？</p>` +
		`<p>当你在某个<a href="https://example.org/?a=1&amp;b=2">凌晨两点</a>打开编辑器，用 <code>const mood = "excited"</code> 的心情和 <a href="https://matrix.to/#/@alice:example.org">Alice</a> 聊 :party_cat: 在 10:30:00 <span data-mx-maths="E=mc^2"><code>E=mc^2</code></span><img data-mx-emoticon src="mxc://example.org/blob" alt="Blob"/></p>` +
		`<pre><code>keep()</code></pre>`

	doc, err := PrepareTaggedHTML(source)
	if err != nil {
		t.Fatalf("PrepareTaggedHTML: %v", err)
	}
	wantSegments := []string{
		`究竟什么是<b id="1">极其</b> <i id="2"><del id="3">Markdown</del></i> <b id="4">的体验</b>？`,
		`当你在某个<a id="1">凌晨两点</a>打开编辑器，用 <span id="2" translate="no">X0</span> 的心情和 <span id="3" translate="no">X1</span> 聊 <span id="4" translate="no">X2</span> 在 10:30:00 <span id="5" translate="no">X3</span><span id="6" translate="no">X4</span>`,
	}
	if !reflect.DeepEqual(doc.Segments, wantSegments) {
		t.Fatalf("Segments =\n%q\nwant:\n%q", doc.Segments, wantSegments)
	}
	for _, seg := range doc.Segments {
		for _, secret := range []string{"quoted text", "https://example.org", "const mood", "Alice", "matrix.to", "party_cat", "E=mc^2", "mxc://", "keep()"} {
			if strings.Contains(seg, secret) {
				t.Fatalf("protected content %q leaked into segment %q", secret, seg)
			}
		}
	}

	translated := []string{
		`What is the <b id="1">ultimate</b> <i id="2"><del id="3">Markdown</del></i> <b id="4">experience</b>?`,
		`Open the editor at <a id="1">2:00 AM</a>, feeling <span id="2" translate="no">X0</span> with <span id="3" translate="no">X1</span> about <span id="4" translate="no">X2</span> at 10:30:00 <span id="5" translate="no">X3</span><span id="6" translate="no">X4</span>`,
	}
	restored, err := doc.Restore(translated)
	if err != nil {
		t.Fatalf("Restore: %v", err)
	}
	wantRestored := `<mx-reply><blockquote>quoted text</blockquote></mx-reply>` +
		`<p>What is the <strong>ultimate</strong> <em><del>Markdown</del></em> <strong>experience</strong>?</p>` +
		`<p>Open the editor at <a href="https://example.org/?a=1&amp;b=2">2:00 AM</a>, feeling <code>const mood = &#34;excited&#34;</code> with <a href="https://matrix.to/#/@alice:example.org">Alice</a> about :party_cat: at 10:30:00 <span data-mx-maths="E=mc^2"><code>E=mc^2</code></span><img data-mx-emoticon="" src="mxc://example.org/blob" alt="Blob"/></p>` +
		`<pre><code>keep()</code></pre>`
	if restored != wantRestored {
		t.Fatalf("Restored =\n%s\nwant:\n%s", restored, wantRestored)
	}
}

func TestTaggedHTMLAllowsSplitFormattingAndReorderedAttrs(t *testing.T) {
	source := `<p>把<strong>极其重要的引用块</strong>嵌进列表，用<code>x()</code></p>`
	doc, err := PrepareTaggedHTML(source)
	if err != nil {
		t.Fatalf("PrepareTaggedHTML: %v", err)
	}
	// Provider splits id="1" across two spans, reorders translate="no" before id="2",
	// and HTML-escapes angle brackets in text.
	got, err := doc.Restore([]string{
		`Embed <b id="1">very important</b> blocks of <b id="1">quotes</b> &lt;safely&gt; using <span translate="no" id="2">X0</span>`,
	})
	if err != nil {
		t.Fatalf("Restore: %v", err)
	}
	want := `<p>Embed <strong>very important</strong> blocks of <strong>quotes</strong> &lt;safely&gt; using <code>x()</code></p>`
	if got != want {
		t.Fatalf("Restore = %q, want %q", got, want)
	}
}

func TestTaggedHTMLRejectsCorruptedOrInjectedMarkup(t *testing.T) {
	source := `<p>Hello <strong>world</strong> <code>x()</code></p>`
	doc, err := PrepareTaggedHTML(source)
	if err != nil {
		t.Fatalf("PrepareTaggedHTML: %v", err)
	}
	badOutputs := []struct {
		name string
		out  string
	}{
		{"dropped formatting tag", `Bonjour monde <span id="2" translate="no">X0</span>`},
		{"dropped protected tag", `Bonjour <b id="1">monde</b>`},
		{"duplicated protected tag", `Bonjour <b id="1">monde</b> <span id="2">X0</span> <span id="2">X0</span>`},
		{"missing id attribute", `Bonjour <b>monde</b> <span id="2">X0</span>`},
		{"unknown tag id", `Bonjour <b id="1">monde</b> <b id="9">extra</b> <span id="2">X0</span>`},
		{"injected script", `Bonjour <b id="1">monde</b><script>alert(1)</script> <span id="2">X0</span>`},
		{"unclosed tag", `Bonjour <b id="1">monde <span id="2">X0</span>`},
		{"mismatched close tag", `Bonjour <b id="1">monde</i> <span id="2">X0</span>`},
	}
	for _, tc := range badOutputs {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := doc.Restore([]string{tc.out}); !errors.Is(err, ErrTaggedHTMLMismatch) {
				t.Fatalf("Restore(%q) err = %v, want ErrTaggedHTMLMismatch", tc.out, err)
			}
		})
	}
}

func TestTaggedHTMLProtectedOnlyProducesNoSegments(t *testing.T) {
	source := `<mx-reply>Quoted</mx-reply><pre><code>keep()</code></pre><p><a href="matrix:u/a:example.org">A</a> @room :wave:</p>`
	doc, err := PrepareTaggedHTML(source)
	if err != nil {
		t.Fatalf("PrepareTaggedHTML: %v", err)
	}
	if len(doc.Segments) != 0 {
		t.Fatalf("expected 0 segments, got %q", doc.Segments)
	}
	got, err := doc.Restore(nil)
	if err != nil || got != source {
		t.Fatalf("Restore = %q, %v; want %q", got, err, source)
	}
}

func TestTaggedHTMLBoundarySpacingForCJKSource(t *testing.T) {
	tests := []struct {
		name       string
		source     string
		translated string
		want       string
	}{
		{
			name:       "inserts missing space before strong tag from Google Web CJK translation",
			source:     `<p>究竟什么是<strong>极其</strong> <em><del>Markdown</del></em> <strong>的体验</strong>？</p>`,
			translated: `What exactly is a<b id="1">extremely</b> <i id="2"><del id="3">Markdown</del></i> <b id="4">experience</b>?`,
			want:       `<p>What exactly is a <strong>extremely</strong> <em><del>Markdown</del></em> <strong>experience</strong>?</p>`,
		},
		{
			name:       "inserts missing spaces around protected code span",
			source:     `<p>用<code>const mood = "excited"</code>的心情</p>`,
			translated: `use<span id="1" translate="no">X0</span>mood`,
			want:       `<p>use <code>const mood = &#34;excited&#34;</code> mood</p>`,
		},
		{
			name:       "does not insert space before punctuation or when space already present",
			source:     `<p>当你在某个<a href="https://example.org">凌晨两点</a>打开编辑器</p>`,
			translated: `Open the editor at <a id="1">2:00 AM</a>, right?`,
			want:       `<p>Open the editor at <a href="https://example.org">2:00 AM</a>, right?</p>`,
		},
		{
			name:       "never inserts space for english intra-word bold",
			source:     `<p>un<strong>believable</strong></p>`,
			translated: `un<b id="1">believable</b>`,
			want:       `<p>un<strong>believable</strong></p>`,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := PrepareTaggedHTML(tc.source)
			if err != nil {
				t.Fatalf("PrepareTaggedHTML: %v", err)
			}
			got, err := doc.Restore([]string{tc.translated})
			if err != nil {
				t.Fatalf("Restore: %v", err)
			}
			if got != tc.want {
				t.Fatalf("Restore = %q, want %q", got, tc.want)
			}
		})
	}
}
