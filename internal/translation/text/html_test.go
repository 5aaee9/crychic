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
