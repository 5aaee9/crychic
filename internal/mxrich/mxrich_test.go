// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package mxrich

import (
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/base/richeditor"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

func mustSchema(t *testing.T, profile Profile) *richeditor.Schema {
	t.Helper()
	s, err := NewSchema(profile)
	if err != nil {
		t.Fatalf("NewSchema(%v): %v", profile, err)
	}
	return s
}

func mustSession(t *testing.T, opts Options) *richeditor.Session {
	t.Helper()
	sess, err := NewSession(opts)
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	return sess
}

func typeChars(sess *richeditor.Session, s string) {
	for _, r := range s {
		sess.TypeText(string(r), nil)
	}
}

func TestSchemaProfiles(t *testing.T) {
	t.Parallel()
	msg := mustSchema(t, ProfileMessage)
	for _, name := range []string{
		"paragraph", "heading", "blockquote", "codeBlock", "horizontalRule",
		"bulletList", "orderedList", "listItem", "taskList", "taskItem",
		"table", "tableRow", "tableCell", "tableHeader",
		"details", "detailsSummary", "detailsContent",
		NodeMathInline, NodeMathBlock, NodeMention, NodeRoomMention, NodeCustomEmote,
	} {
		if msg.Nodes[name] == nil {
			t.Errorf("ProfileMessage missing node %q", name)
		}
	}
	for _, name := range []string{"bold", "italic", "strike", "underline", "code", "subscript", "superscript", "link", MarkSpoiler} {
		if msg.Marks[name] == nil {
			t.Errorf("ProfileMessage missing mark %q", name)
		}
	}
	if msg.Nodes["image"] != nil {
		t.Errorf("ProfileMessage must not include image node")
	}
	if msg.Marks["highlight"] != nil {
		t.Errorf("ProfileMessage must not include highlight mark")
	}

	compact := mustSchema(t, ProfileCompact)
	for _, banned := range []string{"table", "details", "image"} {
		if compact.Nodes[banned] != nil {
			t.Errorf("ProfileCompact must not include node %q", banned)
		}
	}
	for _, want := range []string{NodeMathInline, NodeMathBlock, NodeMention, NodeRoomMention, "codeBlock"} {
		if compact.Nodes[want] == nil {
			t.Errorf("ProfileCompact missing node %q", want)
		}
	}
	if compact.Marks[MarkSpoiler] == nil {
		t.Errorf("ProfileCompact missing spoiler mark")
	}
}

func TestSafeLinksAndAtomValidation(t *testing.T) {
	t.Parallel()
	sess := mustSession(t, Options{Profile: ProfileMessage})
	sess.TypeText("hello", nil)
	sess.RunNamed("selectAll", nil)

	for _, bad := range []string{"javascript:alert(1)", "data:text/html,hi", "file:///etc/passwd", "relative/path", ""} {
		if sess.RunNamed("setLink", richeditor.Attrs{"href": bad}) {
			t.Errorf("setLink accepted unsafe href %q", bad)
		}
	}
	if !sess.RunNamed("setLink", richeditor.Attrs{"href": "https://example.org/docs"}) {
		t.Fatalf("setLink rejected valid https URL")
	}

	// Invalid atom commands must return false without panicking.
	if sess.RunNamed(CmdInsertMention, richeditor.Attrs{}) {
		t.Errorf("insertMention accepted missing id")
	}
	if sess.RunNamed(CmdInsertMention, richeditor.Attrs{"id": "not-a-user"}) {
		t.Errorf("insertMention accepted invalid user id")
	}
	if sess.RunNamed(CmdInsertRoomMention, richeditor.Attrs{"target": "bad"}) {
		t.Errorf("insertRoomMention accepted invalid target")
	}
	if sess.RunNamed(CmdInsertCustomEmote, richeditor.Attrs{"src": "https://evil.example/a.png"}) {
		t.Errorf("insertCustomEmote accepted non-mxc URI")
	}

	// Valid atom insertions succeed.
	sess2 := mustSession(t, Options{Profile: ProfileMessage})
	if !sess2.RunNamed(CmdInsertMention, richeditor.Attrs{"id": "@alice:example.org", "label": "Alice"}) {
		t.Fatalf("insertMention failed for valid user")
	}
	if !sess2.RunNamed(CmdInsertRoomMention, richeditor.Attrs{"target": "#general:example.org"}) {
		t.Fatalf("insertRoomMention failed for valid alias")
	}
	if !sess2.RunNamed(CmdInsertCustomEmote, richeditor.Attrs{"src": "mxc://example.org/emote1", "shortcode": "blob"}) {
		t.Fatalf("insertCustomEmote failed for valid mxc")
	}
}

func TestInputRulesSpoilerMathAndSlashGuard(t *testing.T) {
	t.Parallel()
	// Spoiler with and without reason.
	sess := mustSession(t, Options{Profile: ProfileMessage})
	typeChars(sess, "hi ||secret|| and ||hint|hidden||")
	msg := EncodeMatrix(sess.State().Doc, EncodeOptions{})
	if msg.Format != event.FormatHTML {
		t.Fatalf("expected HTML format, got %q", msg.Format)
	}
	if !strings.Contains(msg.FormattedBody, "<span data-mx-spoiler>secret</span>") {
		t.Fatalf("missing simple spoiler in %q", msg.FormattedBody)
	}
	if !strings.Contains(msg.FormattedBody, `<span data-mx-spoiler="hint">hidden</span>`) {
		t.Fatalf("missing reasoned spoiler in %q", msg.FormattedBody)
	}

	// Inline math and Pandoc currency guard.
	sess2 := mustSession(t, Options{Profile: ProfileMessage})
	typeChars(sess2, "cost $5 and $10, formula $x^2+y^2$")
	msg2 := EncodeMatrix(sess2.State().Doc, EncodeOptions{})
	if !strings.Contains(msg2.FormattedBody, `<span data-mx-maths="x^2+y^2"><code>x^2+y^2</code></span>`) {
		t.Fatalf("missing inline formula in %q", msg2.FormattedBody)
	}
	if !strings.Contains(msg2.FormattedBody, "cost $5 and $10") {
		t.Fatalf("currency amount mangled in %q", msg2.FormattedBody)
	}

	// Block math trigger.
	sess3 := mustSession(t, Options{Profile: ProfileMessage})
	typeChars(sess3, "$$a+b$$")
	msg3 := EncodeMatrix(sess3.State().Doc, EncodeOptions{})
	if msg3.FormattedBody != `<div data-mx-maths="a+b"><code>a+b</code></div>` {
		t.Fatalf("block math FormattedBody = %q", msg3.FormattedBody)
	}

	// Slash command guard disables markdown & math input rules.
	sess4 := mustSession(t, Options{Profile: ProfileMessage})
	typeChars(sess4, "/topic **bold** $x^2$")
	msg4 := EncodeMatrix(sess4.State().Doc, EncodeOptions{})
	if msg4.Format != "" || msg4.FormattedBody != "" {
		t.Fatalf("slash command should stay plain text, got Format=%q FormattedBody=%q", msg4.Format, msg4.FormattedBody)
	}
	if msg4.Body != "/topic **bold** $x^2$" {
		t.Fatalf("slash command Body = %q", msg4.Body)
	}

	// Escaped // allows formatting rules normally.
	sess5 := mustSession(t, Options{Profile: ProfileMessage})
	typeChars(sess5, "// **bold**")
	msg5 := EncodeMatrix(sess5.State().Doc, EncodeOptions{})
	if !strings.Contains(msg5.FormattedBody, "<strong>bold</strong>") {
		t.Fatalf("escaped // should allow bold rule, got %q", msg5.FormattedBody)
	}
}

func TestClearFormattingCommand(t *testing.T) {
	t.Parallel()
	sess := mustSession(t, Options{Profile: ProfileMessage})
	doc, err := DecodeMarkdown(sess.State().Schema, "## **bold** ||secret|| [link](https://example.org)")
	if err != nil {
		t.Fatalf("DecodeMarkdown: %v", err)
	}
	sess.SetContent(doc)
	sess.RunNamed("selectAll", nil)
	if !sess.RunNamed(CmdClearFormatting, nil) {
		t.Fatalf("clearFormatting returned false")
	}
	msg := EncodeMatrix(sess.State().Doc, EncodeOptions{})
	if msg.Format != "" || msg.FormattedBody != "" {
		t.Fatalf("expected plain text after clearFormatting, got Format=%q FormattedBody=%q", msg.Format, msg.FormattedBody)
	}
	if msg.Body != "bold secret link" {
		t.Fatalf("Body = %q, want %q", msg.Body, "bold secret link")
	}
}

func TestEncodeDecodeMatrixPlainAndPlainOnly(t *testing.T) {
	t.Parallel()
	s := mustSchema(t, ProfileMessage)

	// Blank doc.
	emptyDoc := s.TopNode.CreateAndFill(nil, nil, nil)
	if !IsBlankDoc(emptyDoc) {
		t.Fatalf("expected empty doc to be blank")
	}

	// Plain multi-line and multi-paragraph text stays unformatted.
	plain := "line one\nline two\n\npara two"
	doc, err := DecodeMatrix(s, plain, "")
	if err != nil {
		t.Fatalf("DecodeMatrix plain: %v", err)
	}
	enc := EncodeMatrix(doc, EncodeOptions{})
	if enc.Format != "" || enc.FormattedBody != "" {
		t.Fatalf("plain text should not emit HTML: Format=%q FormattedBody=%q", enc.Format, enc.FormattedBody)
	}
	if enc.Body != plain {
		t.Fatalf("Body = %q, want %q", enc.Body, plain)
	}

	// PlainOnly suppresses HTML and mentions.
	richDoc, err := DecodeMarkdown(s, "**bold** @alice:example.org $x^2$")
	if err != nil {
		t.Fatalf("DecodeMarkdown: %v", err)
	}
	plainEnc := EncodeMatrix(richDoc, EncodeOptions{PlainOnly: true})
	if plainEnc.Format != "" || plainEnc.FormattedBody != "" || plainEnc.Mentions != nil {
		t.Fatalf("PlainOnly emitted rich fields: %+v", plainEnc)
	}
}

func TestEncodeDecodeMatrixRichRoundTrip(t *testing.T) {
	t.Parallel()
	s := mustSchema(t, ProfileMessage)
	htmlIn := strings.Join([]string{
		`<mx-reply><blockquote>quoted</blockquote></mx-reply>`,
		`<script>alert(1)</script>`,
		`<p>Hello <strong>bold</strong> <em>italic</em> <u>under</u> <del>strike</del> <code>code</code> <sub>2</sub> <sup>3</sup> <a href="https://example.org">site</a> <a href="javascript:alert(1)">bad</a> <span data-mx-spoiler="hint">secret</span> <span data-mx-maths="a&lt;b"><code>a&lt;b</code></span> <a href="https://matrix.to/#/@alice_1:example.org">Alice</a> <a href="https://matrix.to/#/%23general:example.org">#general:example.org</a> <img data-mx-emoticon height="32" src="mxc://example.org/cat" alt="cat" title="cat"/><img src="https://evil.example/track.png" alt="tracker"/></p>`,
		`<h2>Heading</h2>`,
		`<blockquote><p>Quote line</p></blockquote>`,
		`<pre><code class="language-mermaid">graph TD; A--&gt;B;</code></pre>`,
		`<div data-mx-maths="x^2 + y^2"><code>x^2 + y^2</code></div>`,
		`<ul><li><input type="checkbox" checked disabled/> done</li><li><input type="checkbox" disabled/> todo</li></ul>`,
		`<table><thead><tr><th>A</th><th>B</th></tr></thead><tbody><tr><td>1</td><td>2</td></tr></tbody></table>`,
		`<details><summary>More</summary><p>Inside</p></details>`,
	}, "\n")

	doc, err := DecodeMatrix(s, "", htmlIn)
	if err != nil {
		t.Fatalf("DecodeMatrix: %v", err)
	}
	if IsBlankDoc(doc) {
		t.Fatalf("decoded rich doc should not be blank")
	}

	enc := EncodeMatrix(doc, EncodeOptions{})
	if enc.Format != event.FormatHTML {
		t.Fatalf("Format = %q, want HTML", enc.Format)
	}
	for _, forbidden := range []string{"<mx-reply>", "<script>", "javascript:", "evil.example", "alert(1)"} {
		if strings.Contains(enc.FormattedBody, forbidden) {
			t.Errorf("FormattedBody leaked forbidden %q: %s", forbidden, enc.FormattedBody)
		}
	}
	for _, want := range []string{
		"<strong>bold</strong>",
		"<em>italic</em>",
		"<u>under</u>",
		"<del>strike</del>",
		"<code>code</code>",
		"<sub>2</sub>",
		"<sup>3</sup>",
		`<a href="https://example.org">site</a>`,
		`<span data-mx-spoiler="hint">secret</span>`,
		`<span data-mx-maths="a&lt;b"><code>a&lt;b</code></span>`,
		`<a href="https://matrix.to/#/@alice_1:example.org">Alice</a>`,
		`<a href="https://matrix.to/#/%23general:example.org">#general:example.org</a>`,
		`<img data-mx-emoticon height="32" src="mxc://example.org/cat" alt="cat" title="cat"/>`,
		`<h2>Heading</h2>`,
		`<pre><code class="language-mermaid">graph TD; A--&gt;B;</code></pre>`,
		`<div data-mx-maths="x^2 + y^2"><code>x^2 + y^2</code></div>`,
		`<input type="checkbox" checked disabled/> done`,
		`<input type="checkbox" disabled/> todo`,
		`<table><thead><tr><th>A</th><th>B</th></tr></thead><tbody><tr><td>1</td><td>2</td></tr></tbody></table>`,
		`<details><summary>More</summary><p>Inside</p></details>`,
	} {
		if !strings.Contains(enc.FormattedBody, want) {
			t.Errorf("FormattedBody missing %q\ngot: %s", want, enc.FormattedBody)
		}
	}
	if enc.Mentions == nil || len(enc.Mentions.UserIDs) != 1 || enc.Mentions.UserIDs[0] != "@alice_1:example.org" {
		t.Fatalf("Mentions = %+v, want [@alice_1:example.org]", enc.Mentions)
	}

	// Second round-trip must be byte-identical.
	doc2, err := DecodeMatrix(s, enc.Body, enc.FormattedBody)
	if err != nil {
		t.Fatalf("DecodeMatrix 2nd pass: %v", err)
	}
	enc2 := EncodeMatrix(doc2, EncodeOptions{})
	if enc2.FormattedBody != enc.FormattedBody {
		t.Errorf("round-trip HTML drift:\npass 1: %s\npass 2: %s", enc.FormattedBody, enc2.FormattedBody)
	}
	if enc2.Body != enc.Body {
		t.Errorf("round-trip Body drift:\npass 1: %s\npass 2: %s", enc.Body, enc2.Body)
	}
}

func TestDecodeMatrixInlineFragmentSingleParagraph(t *testing.T) {
	t.Parallel()
	s := mustSchema(t, ProfileMessage)
	doc, err := DecodeMatrix(s, "", `hello <strong>world</strong> and <span data-mx-maths="x"><code>x</code></span>`)
	if err != nil {
		t.Fatalf("DecodeMatrix: %v", err)
	}
	if doc.ChildCount() != 1 {
		t.Fatalf("expected 1 paragraph for inline fragment, got %d blocks", doc.ChildCount())
	}
	enc := EncodeMatrix(doc, EncodeOptions{})
	want := `hello <strong>world</strong> and <span data-mx-maths="x"><code>x</code></span>`
	if enc.FormattedBody != want {
		t.Fatalf("FormattedBody = %q, want %q", enc.FormattedBody, want)
	}
}

func TestEncodeMatrixBareTextExpansions(t *testing.T) {
	t.Parallel()
	s := mustSchema(t, ProfileMessage)
	doc, err := DecodeMatrix(s, "hey @alice:example.org @room see #chat:example.org :blob: :smile:", "")
	if err != nil {
		t.Fatalf("DecodeMatrix: %v", err)
	}
	enc := EncodeMatrix(doc, EncodeOptions{
		ResolveUserDisplayName: func(uid id.UserID) string {
			if uid == "@alice:example.org" {
				return "Alice"
			}
			return ""
		},
		ResolveEmote: func(sc string) (EmoteInfo, bool) {
			if sc == "blob" {
				return EmoteInfo{Src: "mxc://example.org/blob", Shortcode: "blob", Alt: "blob"}, true
			}
			return EmoteInfo{}, false
		},
		ExpandUnicodeEmoji: func(sc string) (string, bool) {
			if sc == "smile" {
				return "😄", true
			}
			return "", false
		},
	})
	if enc.Mentions == nil || !enc.Mentions.Room || len(enc.Mentions.UserIDs) != 1 || enc.Mentions.UserIDs[0] != "@alice:example.org" {
		t.Fatalf("unexpected Mentions: %+v", enc.Mentions)
	}
	if !strings.Contains(enc.Body, "😄") || !strings.Contains(enc.Body, ":blob:") {
		t.Fatalf("unexpected Body: %q", enc.Body)
	}
	for _, want := range []string{
		`<a href="https://matrix.to/#/@alice:example.org">Alice</a>`,
		`@room`,
		`<a href="https://matrix.to/#/%23chat:example.org">#chat:example.org</a>`,
		`<img data-mx-emoticon height="32" src="mxc://example.org/blob" alt="blob" title="blob"/>`,
		`😄`,
	} {
		if !strings.Contains(enc.FormattedBody, want) {
			t.Errorf("FormattedBody missing %q: %s", want, enc.FormattedBody)
		}
	}

	// Standalone @room does not force FormatHTML.
	roomDoc, _ := DecodeMatrix(s, "hi @room!", "")
	roomEnc := EncodeMatrix(roomDoc, EncodeOptions{})
	if roomEnc.Format != "" || roomEnc.FormattedBody != "" {
		t.Errorf("plain @room should not emit HTML: Format=%q FormattedBody=%q", roomEnc.Format, roomEnc.FormattedBody)
	}
	if roomEnc.Mentions == nil || !roomEnc.Mentions.Room {
		t.Errorf("expected Mentions.Room=true, got %+v", roomEnc.Mentions)
	}
}

func TestMarkdownRoundTripAndClipboard(t *testing.T) {
	t.Parallel()
	s := mustSchema(t, ProfileMessage)
	resolveOpts := DecodeOptions{
		ResolveUserDisplayName: func(uid id.UserID) string {
			if uid == "@alice_1:example.org" {
				return "Alice"
			}
			return ""
		},
		ResolveEmote: func(sc string) (EmoteInfo, bool) {
			if sc == "blob_cat" {
				return EmoteInfo{Src: "mxc://example.org/blobcat", Shortcode: "blob_cat", Alt: "blob_cat"}, true
			}
			return EmoteInfo{}, false
		},
	}
	src := strings.Join([]string{
		"## Title",
		"",
		"Hello **bold** *italic* ~~strike~~ <u>under</u> `code_1` $a_1*b_1$ ||secret|| ||hint|hidden|| @alice_1:example.org #room_1:example.org :blob_cat: and $5 to $10",
		"",
		"line 1\nline 2",
		"",
		"$$\n\\frac{a}{b}\n$$",
		"",
		"```mermaid\ngraph LR; A-->B;\n```",
		"",
		"- [x] done\n- [ ] todo",
		"",
		"| A | B |\n| --- | --- |\n| 1 | 2 |",
		"",
		"<details>\n<summary>Click</summary>\n\nHidden **body**\n\n</details>",
	}, "\n")

	doc, err := DecodeMarkdownWithOptions(s, src, resolveOpts)
	if err != nil {
		t.Fatalf("DecodeMarkdownWithOptions: %v", err)
	}
	md := EncodeMarkdown(doc)
	for _, want := range []string{
		"## Title",
		"**bold**",
		"*italic*",
		"~~strike~~",
		"<u>under</u>",
		"`code_1`",
		"$a_1*b_1$",
		"||secret||",
		"||hint|hidden||",
		"@alice_1:example.org",
		"#room_1:example.org",
		":blob_cat:",
		"$5 to $10",
		"line 1\nline 2",
		"$$\n\\frac{a}{b}\n$$",
		"```mermaid\ngraph LR; A-->B;\n```",
		"- [x] done",
		"- [ ] todo",
		"| A | B |",
		"<details>\n<summary>Click</summary>\n\nHidden **body**\n\n</details>",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("EncodeMarkdown missing %q\ngot:\n%s", want, md)
		}
	}

	// Round-trip Markdown -> Doc -> Markdown is stable.
	doc2, err := DecodeMarkdownWithOptions(s, md, resolveOpts)
	if err != nil {
		t.Fatalf("DecodeMarkdownWithOptions 2nd pass: %v", err)
	}
	md2 := EncodeMarkdown(doc2)
	if md2 != md {
		t.Errorf("Markdown round-trip drift:\npass 1:\n%s\npass 2:\n%s", md, md2)
	}

	// Matrix encoding of the Markdown-decoded doc emits mentions, emotes, and formulas.
	enc := EncodeMatrix(doc, EncodeOptions{})
	if enc.Mentions == nil || len(enc.Mentions.UserIDs) != 1 || enc.Mentions.UserIDs[0] != "@alice_1:example.org" {
		t.Fatalf("Mentions from Markdown = %+v", enc.Mentions)
	}
	if !strings.Contains(enc.FormattedBody, `<span data-mx-maths="a_1*b_1">`) {
		t.Errorf("inline formula missing in Matrix HTML: %s", enc.FormattedBody)
	}
	if !strings.Contains(enc.FormattedBody, `data-mx-emoticon`) {
		t.Errorf("custom emote missing in Matrix HTML: %s", enc.FormattedBody)
	}

	// Clipboard plain text preserves formulas and mentions via EncodeMarkdown.
	sess := mustSession(t, Options{Profile: ProfileMessage})
	sessDoc, err := DecodeMarkdownWithOptions(sess.State().Schema, src, resolveOpts)
	if err != nil {
		t.Fatalf("DecodeMarkdownWithOptions for session: %v", err)
	}
	sess.SetContent(sessDoc)
	sess.RunNamed("selectAll", nil)
	clipText, _ := sess.Copy()
	if !strings.Contains(clipText, "$a_1*b_1$") || !strings.Contains(clipText, "@alice_1:example.org") || !strings.Contains(clipText, "||hint|hidden||") {
		t.Errorf("clipboard plain text corrupted custom syntax:\n%s", clipText)
	}
}

func TestDecodeMarkdownDropsUnsafeLinksAndImages(t *testing.T) {
	t.Parallel()
	s := mustSchema(t, ProfileMessage)
	doc, err := DecodeMarkdown(s, `[click](javascript:alert(1)) and ![pic](https://evil.example/x.png)`)
	if err != nil {
		t.Fatalf("DecodeMarkdown: %v", err)
	}
	enc := EncodeMatrix(doc, EncodeOptions{})
	if enc.Format != "" || enc.FormattedBody != "" {
		t.Fatalf("unsafe link and image should degrade to plain text, got Format=%q FormattedBody=%q", enc.Format, enc.FormattedBody)
	}
	if enc.Body != "click and pic" {
		t.Fatalf("Body = %q, want %q", enc.Body, "click and pic")
	}
}

func TestPlainFormatActiveAndToggle(t *testing.T) {
	t.Parallel()
	sess := mustSession(t, Options{Profile: ProfilePlain})

	cases := []struct {
		name    string
		cmd     string
		wrapped string
	}{
		{"bold", "toggleBold", "**测试**"},
		{"italic", "toggleItalic", "*测试*"},
		{"strike", "toggleStrike", "~~测试~~"},
		{"code", "toggleCode", "`测试`"},
		{MarkSpoiler, CmdToggleSpoiler, "||测试||"},
	}
	for _, tc := range cases {
		sess.SetContent(DecodePlainText(sess.State().Schema, tc.wrapped))
		sess.RunNamed("selectAll", nil)
		if !PlainFormatActive(sess.State(), tc.name) {
			t.Errorf("%s: expected active when %q is selected", tc.name, tc.wrapped)
		}
		if tc.name == "bold" && PlainFormatActive(sess.State(), "italic") {
			t.Errorf("bold %q must not report italic active", tc.wrapped)
		}
		// Toggling unwraps back to "测试" and keeps it selected.
		sess.RunNamed(tc.cmd, nil)
		if got := EncodePlainText(sess.State().Doc); got != "测试" {
			t.Errorf("%s unwrap = %q, want %q", tc.name, got, "测试")
		}
		if PlainFormatActive(sess.State(), tc.name) {
			t.Errorf("%s: expected inactive after unwrap", tc.name)
		}
		// Toggling again re-wraps and reports active.
		sess.RunNamed(tc.cmd, nil)
		if got := EncodePlainText(sess.State().Doc); got != tc.wrapped {
			t.Errorf("%s re-wrap = %q, want %q", tc.name, got, tc.wrapped)
		}
		if !PlainFormatActive(sess.State(), tc.name) {
			t.Errorf("%s: expected active after re-wrap", tc.name)
		}
	}

	// Blockquote active & toggle.
	sess.SetContent(DecodePlainText(sess.State().Schema, "> 测试"))
	sess.RunNamed("selectAll", nil)
	if !PlainFormatActive(sess.State(), "blockquote") {
		t.Error("expected blockquote active for '> 测试'")
	}
	sess.RunNamed("toggleBlockquote", nil)
	if got := EncodePlainText(sess.State().Doc); got != "测试" {
		t.Errorf("blockquote unwrap = %q, want %q", got, "测试")
	}

	// Link active & href extraction.
	sess.SetContent(DecodePlainText(sess.State().Schema, "[测试](https://example.org)"))
	sess.RunNamed("selectAll", nil)
	if !PlainFormatActive(sess.State(), "link") {
		t.Error("expected link active for Markdown link")
	}
	if got := PlainActiveLinkHref(sess.State()); got != "https://example.org" {
		t.Errorf("PlainActiveLinkHref = %q, want %q", got, "https://example.org")
	}
}

func TestLiteralMarkdownInRichASTAndRawHTMLPreservation(t *testing.T) {
	t.Parallel()
	s := mustSchema(t, ProfileMessage)

	// Literal Markdown syntax typed in Rich Text mode that does not trigger a
	// live input rule stays plain text and encodes cleanly without backslashes.
	literal := "[link](https://example.org) 2 * 3 ~5 a < b C:\\path foo_ (**raw**)"
	sess := mustSession(t, Options{Profile: ProfileMessage})
	typeChars(sess, literal)
	enc := EncodeMatrix(sess.State().Doc, EncodeOptions{})
	if enc.Format != "" || enc.FormattedBody != "" {
		t.Fatalf("literal rich text emitted HTML: Format=%q FormattedBody=%q", enc.Format, enc.FormattedBody)
	}
	if enc.Body != literal {
		t.Fatalf("literal rich text Body = %q, want %q", enc.Body, literal)
	}

	// Unrecognized raw HTML in Markdown is preserved as literal text (never
	// dropped and never emitted unescaped).
	scriptDoc, err := DecodeMarkdown(s, "<script>alert(1)</script>")
	if err != nil {
		t.Fatalf("DecodeMarkdown script: %v", err)
	}
	scriptEnc := EncodeMatrix(scriptDoc, EncodeOptions{})
	if scriptEnc.Body != "<script>alert(1)</script>" {
		t.Fatalf("script Body = %q, want literal text", scriptEnc.Body)
	}
	if strings.Contains(scriptEnc.FormattedBody, "<script>") {
		t.Fatalf("raw HTML leaked unescaped: %q", scriptEnc.FormattedBody)
	}

	inlineHTMLDoc, err := DecodeMarkdown(s, "**Go** <T> generics")
	if err != nil {
		t.Fatalf("DecodeMarkdown inline html: %v", err)
	}
	inlineHTMLEnc := EncodeMatrix(inlineHTMLDoc, EncodeOptions{})
	if inlineHTMLEnc.Body != "Go <T> generics" || inlineHTMLEnc.FormattedBody != "<strong>Go</strong> &lt;T&gt; generics" {
		t.Fatalf("inline HTML encoding = %+v", inlineHTMLEnc)
	}

	// Underscore shortcodes and mentions are not mangled into <em>.
	tokDoc, err := DecodeMarkdown(s, ":szm_loser: :szm_winner: :_a: :b_: @alice_1:example.org #general_chat:foo.bar")
	if err != nil {
		t.Fatalf("DecodeMarkdown tokens: %v", err)
	}
	tokEnc := EncodeMatrix(tokDoc, EncodeOptions{
		ClaimedEmote:       func(sc string) bool { return sc == "szm_loser" },
		ExpandUnicodeEmoji: func(sc string) (string, bool) { return "NOPE", true },
	})
	if strings.Contains(tokEnc.FormattedBody, "<em>") {
		t.Fatalf("underscores inside Matrix tokens mangled into <em>: %q", tokEnc.FormattedBody)
	}
	if !strings.Contains(tokEnc.Body, ":szm_loser:") {
		t.Fatalf("ClaimedEmote should suppress Unicode fallback: %q", tokEnc.Body)
	}

	// Slash command docs do not get backslash-escaped by EncodeMarkdown.
	cmdSess := mustSession(t, Options{Profile: ProfileMessage})
	typeChars(cmdSess, "/me **hi** [1]")
	if got := EncodeMarkdown(cmdSess.State().Doc); got != "/me **hi** [1]" {
		t.Fatalf("slash command EncodeMarkdown = %q, want %q", got, "/me **hi** [1]")
	}

	// StripSlashEscape removes one leading '/' while preserving formatting.
	escSess := mustSession(t, Options{Profile: ProfileMessage})
	typeChars(escSess, "// **bold**")
	stripped := StripSlashEscape(escSess.State().Doc)
	strippedEnc := EncodeMatrix(stripped, EncodeOptions{})
	if strippedEnc.Body != "/ bold" || strippedEnc.FormattedBody != "/ <strong>bold</strong>" {
		t.Fatalf("StripSlashEscape = %+v", strippedEnc)
	}

	// Smart Markdown escaping leaves harmless punctuation (~5, a < b, a > b,
	// C:\Users) clean while escaping syntax that would otherwise be parsed.
	plainDoc, err := DecodeMatrix(s, `~5, a < b, a > b, A --> B, C:\Users\me`, "")
	if err != nil {
		t.Fatalf("DecodeMatrix plain: %v", err)
	}
	if got := EncodeMarkdown(plainDoc); got != `~5, a < b, a > b, A --> B, C:\Users\me` {
		t.Fatalf("EncodeMarkdown over-escaped harmless punctuation: %q", got)
	}
	syntaxDoc, err := DecodeMatrix(s, `~~no~~ <tag> \*lit`, "")
	if err != nil {
		t.Fatalf("DecodeMatrix syntax: %v", err)
	}
	syntaxMD := EncodeMarkdown(syntaxDoc)
	syntaxRoundTrip, err := DecodeMarkdown(s, syntaxMD)
	if err != nil {
		t.Fatalf("DecodeMarkdown round-trip: %v", err)
	}
	if got := EncodeMatrix(syntaxRoundTrip, EncodeOptions{}); got.Format != "" || got.Body != `~~no~~ <tag> \*lit` {
		t.Fatalf("escaped syntax round-trip = %+v", got)
	}

	// Half-typed <details> / <table> blocks and unclosed/stray inline HTML tags
	// degrade to literal text instead of being dropped or silently auto-closed.
	for _, literal := range []string{
		"<details>",
		"<details>\ninside without closer",
		"<table>",
		"<table></table>",
		"<table>\nno rows",
		"hello <u>unclosed",
		"stray </u> closer",
		"hello <sub>unclosed and </sup> stray",
	} {
		doc, err := DecodeMarkdown(s, literal)
		if err != nil {
			t.Fatalf("DecodeMarkdown(%q): %v", literal, err)
		}
		enc := EncodeMatrix(doc, EncodeOptions{})
		if enc.Format != "" || enc.Body != literal {
			t.Fatalf("DecodeMarkdown(%q) = %+v, want plain literal %q", literal, enc, literal)
		}
	}

	// Balanced inline <u>/<sub>/<sup> still format properly while stray trailing
	// closing tags remain literal.
	mixedTagDoc, err := DecodeMarkdown(s, "<u>hi</u></u> and <u>*em*</u>")
	if err != nil {
		t.Fatalf("DecodeMarkdown mixed tags: %v", err)
	}
	mixedEnc := EncodeMatrix(mixedTagDoc, EncodeOptions{})
	if mixedEnc.Body != "hi</u> and em" || mixedEnc.FormattedBody != "<u>hi</u>&lt;/u&gt; and <em><u>em</u></em>" {
		t.Fatalf("mixed inline HTML tags = %+v", mixedEnc)
	}
}
