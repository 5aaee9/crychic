// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package text

import (
	"reflect"
	"testing"
)

func TestHTMLProtectsMarkupAndExcludedText(t *testing.T) {
	source := `<p data-value="a&amp;b">Hello &amp; goodbye <b>world</b><br><code>print("hello")</code><pre>code</pre><a href="https://matrix.to/#/@alice:example.org">Alice</a><span translate="no">secret</span><span class="other notranslate">unchanged</span><!-- keep --><script>alert("hello")</script></p>`
	document, err := PrepareHTML(source)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"Hello & goodbye", "world"}
	if !reflect.DeepEqual(document.Texts, want) {
		t.Fatalf("texts = %q, want %q", document.Texts, want)
	}
	translated, err := document.Restore([]string{"Bonjour <unsafe>", "monde"})
	if err != nil {
		t.Fatal(err)
	}
	expected := `<p data-value="a&amp;b">Bonjour &lt;unsafe&gt; <b>monde</b><br><code>print("hello")</code><pre>code</pre><a href="https://matrix.to/#/@alice:example.org">Alice</a><span translate="no">secret</span><span class="other notranslate">unchanged</span><!-- keep --><script>alert("hello")</script></p>`
	if translated != expected {
		t.Fatalf("restored = %s, want %s", translated, expected)
	}
	if _, err := document.Restore([]string{"missing node"}); err == nil {
		t.Fatal("missing text node was accepted")
	}
}

func TestMatrixHTML(t *testing.T) {
	const reply = `<mx-reply><blockquote>quoted text</blockquote></mx-reply>`
	const mention = `<a href="https://link.sable.moe/#/%40alice:example.org"><strong>Alice</strong></a>`
	const link = `<a href="https://example.org/?a=1&amp;b=2">`
	const tail = `</a> <span data-mx-maths="x^2">x²</span><img data-mx-emoticon src="mxc://example.org/blob" alt="Blob"/>`
	const url = "https://example.org/?a=1&amp;b=2"
	source := reply + mention + ` Read ` + link + "the guide" + tail + " " + link + url + "</a>"
	doc, err := PrepareHTML(source)
	if err != nil || !reflect.DeepEqual(doc.Texts, []string{"Read", "the guide"}) {
		t.Fatalf("translation input: %q, %v", doc.Texts, err)
	}
	restored, err := doc.Restore([]string{"Lire", "le guide"})
	want := reply + mention + " Lire " + link + "le guide" + tail + " " + link + url + "</a>"
	if err != nil || restored != want {
		t.Fatalf("restored %q, %v", restored, err)
	}
}

func TestHTMLAllProtectedNeedsNoTranslations(t *testing.T) {
	source := `<pre><code>hello</code></pre>@alice:example.org #room:example.org! <a href="https://example.org/">example.org</a> 👋`
	document, err := PrepareHTML(source)
	if err != nil {
		t.Fatal(err)
	}
	restored, err := document.Restore(nil)
	if err != nil || restored != source || len(document.Texts) != 0 {
		t.Fatalf("restore = %s, %v", restored, err)
	}
}

func TestHTMLBoundarySpacing(t *testing.T) {
	tests := []struct {
		name       string
		source     string
		translated []string
		want       string
	}{
		{
			name:       "cjk to english across strong puts spaces outside tags",
			source:     `<p>把<strong>引用块</strong>嵌进列表里</p>`,
			translated: []string{"put", "cited blocks", "embedded in the list."},
			want:       `<p>put <strong>cited blocks</strong> embedded in the list.</p>`,
		},
		{
			name:       "cjk to english across link puts spaces outside anchor",
			source:     `<p>当你在某个<a href="https://example.org">凌晨两点</a>打开编辑器</p>`,
			translated: []string{"When you are in one.", "2 a.m.", "Open editor"},
			want:       `<p>When you are in one. <a href="https://example.org">2 a.m.</a> Open editor</p>`,
		},
		{
			name:       "cjk to english across del puts space outside del",
			source:     `<p><del>早点睡觉</del>继续折腾排版</p>`,
			translated: []string{"Go to bed early.", "Continue tweaking."},
			want:       `<p><del>Go to bed early.</del> Continue tweaking.</p>`,
		},
		{
			name:       "cjk to english across inline code puts spaces outside code",
			source:     `<p>用<code>const mood = "excited"</code>的心情</p>`,
			translated: []string{"with", "the mood"},
			want:       `<p>with <code>const mood = "excited"</code> the mood</p>`,
		},
		{
			name:       "adjacent inline tags put space between close and open tags",
			source:     `<p><b>加粗</b><i>斜体</i></p>`,
			translated: []string{"bold", "italic"},
			want:       `<p><b>bold</b> <i>italic</i></p>`,
		},
		{
			name:       "cjk punctuation boundary does not insert space",
			source:     `<p><b>加粗</b>、<i>斜体</i></p>`,
			translated: []string{"bold", "italic"},
			want:       `<p><b>bold</b>、<i>italic</i></p>`,
		},
		{
			name:       "english intra-word strong never inserts space",
			source:     `<p>un<strong>believable</strong></p>`,
			translated: []string{"un", "believable"},
			want:       `<p>un<strong>believable</strong></p>`,
		},
		{
			name:       "cjk to japanese does not insert space",
			source:     `<p>把<strong>引用块</strong>嵌进列表里</p>`,
			translated: []string{"この", "引用ブロック", "をリストに入れる"},
			want:       `<p>この<strong>引用ブロック</strong>をリストに入れる</p>`,
		},
		{
			name:       "line break tag resets boundary spacing",
			source:     `<p>早点睡觉<br>继续折腾</p>`,
			translated: []string{"Go to bed early.", "Continue tweaking."},
			want:       `<p>Go to bed early.<br>Continue tweaking.</p>`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := PrepareHTML(tc.source)
			if err != nil {
				t.Fatalf("PrepareHTML(%q): %v", tc.source, err)
			}
			if len(doc.Texts) != len(tc.translated) {
				t.Fatalf("Texts = %q (len %d), want len %d", doc.Texts, len(doc.Texts), len(tc.translated))
			}
			got, err := doc.Restore(tc.translated)
			if err != nil {
				t.Fatalf("Restore: %v", err)
			}
			if got != tc.want {
				t.Fatalf("Restore = %q, want %q", got, tc.want)
			}
		})
	}
}
