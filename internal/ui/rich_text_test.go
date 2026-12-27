// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/mxhtml"
	"crychic/internal/state"
)

func TestParseMatrixHTMLMath(t *testing.T) {
	// Inline Matrix math (<span data-mx-maths="...">) becomes textview.Math.
	doc := rewriteDocumentLinks(mxhtml.Parse(`<p>Area is <span data-mx-maths="A = \pi r^2"><code>A = \pi r^2</code></span>.</p>`))
	if len(doc.Blocks) != 1 {
		t.Fatalf("inline math blocks = %d, want 1", len(doc.Blocks))
	}
	p, ok := doc.Blocks[0].(textview.Paragraph)
	if !ok {
		t.Fatalf("block[0] = %T, want Paragraph", doc.Blocks[0])
	}
	foundMath := false
	for _, in := range p.Content {
		if m, ok := in.(textview.Math); ok && m.TeX == `A = \pi r^2` {
			foundMath = true
		}
	}
	if !foundMath {
		t.Fatalf("inline math not found in %#v", p.Content)
	}

	// Display Matrix math (<div data-mx-maths="...">) becomes a block textview.Math.
	blockDoc := rewriteDocumentLinks(mxhtml.Parse(`<p>Integral:</p><div data-mx-maths="\int_0^1 x\,dx"><code>\int_0^1 x\,dx</code></div>`))
	if len(blockDoc.Blocks) != 2 {
		t.Fatalf("display math blocks = %d, want 2: %#v", len(blockDoc.Blocks), blockDoc.Blocks)
	}
	bm, ok := blockDoc.Blocks[1].(textview.Math)
	if !ok || bm.TeX != `\int_0^1 x\,dx` {
		t.Fatalf("block[1] = %#v, want Math{\\int_0^1 x\\,dx}", blockDoc.Blocks[1])
	}

	// Combined spoiler + math stays wrapped in a Spoiler.
	spoilerDoc := rewriteDocumentLinks(mxhtml.Parse(`<p><span data-mx-spoiler="hint" data-mx-maths="x^2">x^2</span></p>`))
	sp := spoilerDoc.Blocks[0].(textview.Paragraph).Content[0]
	spoiler, ok := sp.(textview.Spoiler)
	if !ok || spoiler.Reason != "hint" || len(spoiler.Content) != 1 {
		t.Fatalf("spoiler math = %#v, want Spoiler{Reason: hint}", sp)
	}
	innerSpan, ok := spoiler.Content[0].(textview.Span)
	if !ok || len(innerSpan.Content) != 1 {
		t.Fatalf("spoiler inner = %#v, want Span{Math{x^2}}", spoiler.Content[0])
	}
	if m, ok := innerSpan.Content[0].(textview.Math); !ok || m.TeX != "x^2" {
		t.Fatalf("spoiler math = %#v, want Math{x^2}", innerSpan.Content[0])
	}
}

func TestFlattenDocumentForPreview(t *testing.T) {
	html := `<p><b>Bold</b> <del>strike</del> <span data-mx-maths="e^{i\pi}+1=0">e^{i\pi}+1=0</span></p><p><img data-mx-emoticon src="mxc://example.org/cat" alt=":cat:"/> <span data-mx-spoiler>secret</span></p>`
	doc := flattenDocument(rewriteDocumentLinks(mxhtml.Parse(html)))
	if len(doc.Blocks) != 1 {
		t.Fatalf("flattened blocks = %d, want 1", len(doc.Blocks))
	}
	p, ok := doc.Blocks[0].(textview.Paragraph)
	if !ok {
		t.Fatalf("block[0] = %T, want Paragraph", doc.Blocks[0])
	}
	var hasBold, hasStrike, hasMath, hasEmoji, hasSpoiler bool
	for _, in := range p.Content {
		switch v := in.(type) {
		case textview.Strong:
			hasBold = true
		case textview.Strikethrough:
			hasStrike = true
		case textview.Math:
			if v.TeX == `e^{i\pi}+1=0` && !v.Display {
				hasMath = true
			}
		case textview.Custom:
			if v.Name == "mx_emoticon" && v.Attributes["src"] == "mxc://example.org/cat" {
				hasEmoji = true
			}
		case textview.Spoiler:
			hasSpoiler = true
		}
	}
	if !hasBold || !hasStrike || !hasMath || !hasEmoji || !hasSpoiler {
		t.Fatalf("missing expected inlines in %#v (bold=%v strike=%v math=%v emoji=%v spoiler=%v)",
			p.Content, hasBold, hasStrike, hasMath, hasEmoji, hasSpoiler)
	}
}

func TestPlainMarkdownTopicFlatten(t *testing.T) {
	doc := flattenDocument(topicDocument(matrix.RoomTopic{Plain: "~~strike~~ and `/issue` and $E=mc^2$"}, 0, 0))
	if len(doc.Blocks) != 1 {
		t.Fatalf("flattened topic blocks = %d, want 1", len(doc.Blocks))
	}
	p := doc.Blocks[0].(textview.Paragraph)
	var hasStrike, hasCode, hasMath bool
	for _, in := range p.Content {
		switch v := in.(type) {
		case textview.Strikethrough:
			hasStrike = true
		case textview.Code:
			if v.Code == "/issue" {
				hasCode = true
			}
		case textview.Math:
			if v.TeX == "E=mc^2" {
				hasMath = true
			}
		}
	}
	if !hasStrike || !hasCode || !hasMath {
		t.Fatalf("plain markdown topic inlines = %#v (strike=%v code=%v math=%v)", p.Content, hasStrike, hasCode, hasMath)
	}
}

func TestRichMathAndMermaidRenderAcrossSurfaces(t *testing.T) {
	t0 := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	rid := id.RoomID("!rich:example.org")
	mathHTML := `<p>Formula: <span data-mx-maths="E = mc^2">E = mc^2</span></p><div data-mx-maths="a^2 + b^2 = c^2">a^2 + b^2 = c^2</div><pre><code class="language-mermaid">graph LR
  A[Start] --> B[End]
</code></pre>`
	topicHTML := `Physics <span data-mx-maths="F = ma">F = ma</span>`

	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{
			ID:        rid,
			Name:      "Math & Diagrams",
			Abbr:      "MD",
			Topic:     "Physics F = ma",
			TopicHTML: topicHTML,
			Preview: state.MessagePreview{
				Kind:          state.PreviewText,
				SenderName:    "Alice",
				Text:          "Formula: E = mc^2",
				FormattedBody: `<p>Formula: <span data-mx-maths="E = mc^2">E = mc^2</span></p>`,
			},
		}
		s.UpsertMessageLocked(rid, &state.Message{
			EventID:       "$m1",
			RoomID:        rid,
			Sender:        "@alice:example.org",
			SenderName:    "Alice",
			MsgType:       string(event.MsgText),
			Body:          "Formula: E = mc^2",
			FormattedBody: mathHTML,
			Timestamp:     t0,
		})
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	app.Advance(0)
	if bodies := app.Query("id:message-body"); len(bodies) == 0 {
		t.Fatal("expected message-body to render")
	}
}

func TestSidebarPreviewKeepsMathCutAfterRoomUpdate(t *testing.T) {
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms["!dm:example.org"] = &state.Room{
			ID:               "!dm:example.org",
			Name:             "Moraxyc",
			Abbr:             "M",
			SortingTimestamp: time.Date(2026, 12, 26, 15, 42, 0, 0, time.UTC),
			Preview: state.MessagePreview{
				Kind:          state.PreviewText,
				Text:          `所谓的 \zeta(s) = \sum_{n=1}^\infty \frac{1}{n^s} = \prod_{p\text{ prime}} \frac{1}{1-p^{-s}}, \quad \operatorname{Re}(s) > 1 不过是 低垂果实罢了`,
				FormattedBody: `<p>所谓的 <span data-mx-maths="\zeta(s) = \sum_{n=1}^\infty \frac{1}{n^s} = \prod_{p\text{ prime}} \frac{1}{1-p^{-s}}, \quad \operatorname{Re}(s) > 1"><code>\zeta(s) = ...</code></span> 不过是 低垂果实罢了</p>`,
			},
		}
		s.RebuildSpacesLocked()
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1200, 720))

	// Wait for the formula font resource to finish loading so the attachment
	// grows past the single-line preview width and is cut by MaxLines: 1.
	var childID uint64
	for range 40 {
		time.Sleep(25 * time.Millisecond)
		app.Settle()
		el := app.Find("id:room-sidebar-list >> text:所谓的")
		if len(el.Children) == 1 && el.Children[0].Style.Hidden {
			childID = uint64(el.Children[0].ID)
			break
		}
	}
	if childID == 0 {
		t.Fatal("wide formula attachment was not cut by MaxLines: 1")
	}

	// Trigger a room update so DocumentFunc re-runs with the same preview.
	st.WithLock(func(s *state.Store) {
		s.Rooms["!dm:example.org"].SortingTimestamp = time.Date(2026, 12, 26, 15, 43, 0, 0, time.UTC)
		s.RebuildSpacesLocked()
	})
	a.NotifyStateChanged()
	app.Settle()

	el := app.Find("id:room-sidebar-list >> text:所谓的")
	if len(el.Children) != 1 {
		t.Fatalf("after room update: preview children = %d, want 1", len(el.Children))
	}
	if uint64(el.Children[0].ID) != childID {
		t.Fatalf("after room update: attachment view recreated (id %d -> %d), want kept", childID, el.Children[0].ID)
	}
	if !el.Children[0].Style.Hidden {
		t.Fatalf("after room update: cut attachment became visible at %+v", el.Children[0].Bounds())
	}
}

func TestUndrawableFormulasAndDiagramsFallBackToCode(t *testing.T) {
	// Broken inline math falls back to inline code.
	doc := displayDocument(mxhtml.Parse(`<p>Bad <span data-mx-maths="\frac{1">bad</span></p>`))
	p := doc.Blocks[0].(textview.Paragraph)
	var gotInlineCode bool
	for _, in := range p.Content {
		if c, ok := in.(textview.Code); ok && c.Code == `\frac{1` {
			gotInlineCode = true
		}
	}
	if !gotInlineCode {
		t.Fatalf("broken inline math did not fall back to Code: %#v", p.Content)
	}

	// Broken display math falls back to a latex CodeBlock.
	blockDoc := displayDocument(mxhtml.Parse(`<div data-mx-maths="\begin{matrix}">x</div>`))
	cb, ok := blockDoc.Blocks[0].(textview.CodeBlock)
	if !ok || cb.Language != "latex" || cb.Code != `\begin{matrix}` {
		t.Fatalf("broken display math = %#v, want latex CodeBlock", blockDoc.Blocks[0])
	}

	// Invalid Mermaid diagram strips the "mermaid" language so it shows as plain code.
	badDiagram := displayDocument(textview.Document{
		Blocks: []textview.Block{textview.CodeBlock{Language: "mermaid", Code: "not a valid diagram !!!"}},
	})
	dcb, ok := badDiagram.Blocks[0].(textview.CodeBlock)
	if !ok || dcb.Language != "" {
		t.Fatalf("invalid mermaid block = %#v, want plain CodeBlock", badDiagram.Blocks[0])
	}
}

func TestPreviewThumbBudgetAndRichMediaPreviews(t *testing.T) {
	enc := &event.EncryptedFileInfo{}

	// 1. Budget checks.
	if ref, ok := previewThumbMediaRef(state.PreviewThumb{MXC: "mxc://ex/pic"}); !ok || ref.Size != previewThumbMaxEdge || ref.Animated == nil || *ref.Animated {
		t.Fatalf("unencrypted photo thumb = (%+v, %v), want budgeted thumbnail", ref, ok)
	}
	if ref, ok := previewThumbMediaRef(state.PreviewThumb{MXC: "mxc://ex/big", File: enc, Size: 10 << 20, ThumbMXC: "mxc://ex/t", ThumbFile: enc}); !ok || ref.MXC != "mxc://ex/t" {
		t.Fatalf("encrypted photo with thumb = (%+v, %v), want thumbnail MXC", ref, ok)
	}
	if _, ok := previewThumbMediaRef(state.PreviewThumb{MXC: "mxc://ex/big", File: enc, Size: 10 << 20}); ok {
		t.Fatal("oversized un-thumbnailed encrypted photo should be skipped")
	}
	if ref, ok := previewThumbMediaRef(state.PreviewThumb{MXC: "mxc://ex/small", File: enc, Size: 512 << 10}); !ok || ref.MXC != "mxc://ex/small" {
		t.Fatalf("small un-thumbnailed encrypted photo = (%+v, %v), want allowed", ref, ok)
	}
	if _, ok := previewThumbMediaRef(state.PreviewThumb{MXC: "mxc://ex/huge-sticker", Size: 10 << 20, IsSticker: true}); ok {
		t.Fatal("oversized sticker should be skipped")
	}

	// 2. Picture + rich caption, single picture + filename, gallery (capped at 3) + caption, sticker + name, link + social preview.
	msgs := locales.In("en")
	rid := id.RoomID("!media-prev:example.org")
	picWithCaption := &state.Message{
		EventID:       "$p1",
		RoomID:        rid,
		Sender:        "@alice:example.org",
		SenderName:    "Alice",
		MsgType:       string(event.MsgImage),
		MediaMXC:      "mxc://ex/photo1",
		MediaFilename: "sunset.jpg",
		Body:          "Look at **this**",
		FormattedBody: "<p>Look at <strong>this</strong></p>",
	}
	prevPic := matrix.BuildMessagePreview(picWithCaption, "", true)
	_, txtPic := formatMessagePreview(msgs, prevPic)
	if txtPic != "Look at **this**" || prevPic.ThumbCount != 1 || prevPic.FormattedBody == "" {
		t.Fatalf("pic+caption preview = (%+v, %q)", prevPic, txtPic)
	}
	docPic := previewDocument(prevPic, txtPic, 0, 0)
	if p := docPic.Blocks[0].(textview.Paragraph); len(p.Content) < 2 {
		t.Fatalf("pic+caption should preserve rich formatting, got %#v", p.Content)
	}

	singlePic := &state.Message{
		EventID:       "$p2",
		RoomID:        rid,
		Sender:        "@alice:example.org",
		MsgType:       string(event.MsgImage),
		MediaMXC:      "mxc://ex/photo2",
		MediaFilename: "cat.png",
		Body:          "cat.png",
	}
	prevSingle := matrix.BuildMessagePreview(singlePic, "", true)
	if _, txt := formatMessagePreview(msgs, prevSingle); txt != "cat.png" || prevSingle.ThumbCount != 1 {
		t.Fatalf("single pic preview = (%+v, %q), want cat.png + 1 thumb", prevSingle, txt)
	}

	galleryMsg := &state.Message{
		EventID:       "$g1",
		RoomID:        rid,
		Sender:        "@alice:example.org",
		MsgType:       "m.gallery",
		Body:          "Weekend trip",
		FormattedBody: "<p>Weekend <em>trip</em></p>",
		Gallery: []state.MediaItem{
			{Type: event.MsgImage, MXC: "mxc://ex/g1"},
			{Type: event.MsgImage, MXC: "mxc://ex/g2"},
			{Type: event.MsgImage, MXC: "mxc://ex/g3"},
			{Type: event.MsgImage, MXC: "mxc://ex/g4"},
		},
	}
	prevGal := matrix.BuildMessagePreview(galleryMsg, "", true)
	if _, txt := formatMessagePreview(msgs, prevGal); txt != "Weekend trip" || prevGal.ThumbCount != state.MaxPreviewThumbs {
		t.Fatalf("gallery preview = (%+v, %q), want 3 thumbs + caption", prevGal, txt)
	}

	stickerMsg := &state.Message{
		EventID:   "$s1",
		RoomID:    rid,
		Sender:    "@alice:example.org",
		IsSticker: true,
		MediaMXC:  "mxc://ex/st1",
		Body:      "happy cat",
	}
	prevSt := matrix.BuildMessagePreview(stickerMsg, "", true)
	if _, txt := formatMessagePreview(msgs, prevSt); txt != "happy cat" || prevSt.ThumbCount != 1 || !prevSt.Thumbs[0].IsSticker {
		t.Fatalf("sticker preview = (%+v, %q), want sticker thumb + name", prevSt, txt)
	}

	linkMsg := &state.Message{
		EventID: "$l1",
		RoomID:  rid,
		Sender:  "@alice:example.org",
		MsgType: string(event.MsgText),
		Body:    "https://example.org/post",
		LinkPreview: &state.LinkPreview{
			URL:      "https://example.org/post",
			Title:    "Post",
			ImageMXC: "mxc://ex/og",
		},
	}
	prevLink := matrix.BuildMessagePreview(linkMsg, "", true)
	if _, txt := formatMessagePreview(msgs, prevLink); txt != "https://example.org/post" || prevLink.ThumbCount != 1 || prevLink.Thumbs[0].MXC != "mxc://ex/og" {
		t.Fatalf("link preview = (%+v, %q), want social preview thumb + link", prevLink, txt)
	}

	// 3. Rendered room list and reply quote show inline preview thumbnails.
	now := time.Now()
	galleryMsg.Timestamp = now.Add(-2 * time.Minute)
	replyMsg := &state.Message{
		EventID:    "$r1",
		RoomID:     rid,
		Sender:     "@me:example.org",
		SenderName: "Me",
		SenderAbbr: "M",
		MsgType:    string(event.MsgText),
		Body:       "nice shots",
		ReplyTo:    state.ReplyRefFromMessage(galleryMsg),
		Timestamp:  now.Add(-time.Minute),
	}
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{
			ID:      rid,
			Name:    "Photos",
			Abbr:    "P",
			Preview: prevGal,
		}
		s.Timelines[rid] = []*state.Message{galleryMsg, replyMsg}
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1024, 720), nsgotest.Environment(core.Environment{Locale: "en-US"}))
	a.selectRoom(rid)
	app.Settle()

	// 3 thumbs in sidebar room preview + 3 thumbs in timeline reply quote = 6 inline thumbs.
	thumbs := app.Query("id:preview-inline-thumb")
	if len(thumbs) < 6 {
		t.Fatalf("inline preview thumbs = %d, want >= 6 (3 in room list + 3 in reply quote)", len(thumbs))
	}
}

// TestPreviewThumbReplacesAttachmentWhenRecycledToDifferentImage verifies that
// recycling a reply/preview textview from one image message to another (even
// with identical snippet text) mounts a fresh inlinePreviewThumb instead of
// reusing the previous image's kept attachment.
func TestPreviewThumbReplacesAttachmentWhenRecycledToDifferentImage(t *testing.T) {
	st := state.NewStore()
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	rid := id.RoomID("!recycle:example.org")
	var replySig *core.Signal[*state.ReplyRef]
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		a.rev = core.NewSignal(cx, uint64(0))
		a.language = core.NewMemo(cx, func() string { return "en" })
		replySig = core.NewSignal(cx, &state.ReplyRef{
			EventID:    "$img-a",
			MsgType:    string(event.MsgImage),
			Snippet:    "Image",
			ThumbCount: 1,
			Thumbs: [state.MaxPreviewThumbs]state.PreviewThumb{
				{MXC: "mxc://example.org/photo-a"},
			},
		})
		return a.richPreviewTextView(
			func() (textview.Document, []state.PreviewThumb) {
				return a.replyPreviewDoc(locales.For(cx), rid, replySig.Get(), a.roles().View, a.roles().TextMuted)
			},
			1,
			func() core.Style { return core.Style{FontSize: uiPt(12), Color: a.roles().TextMuted} },
			uiPt(16),
		)
	}, nsgotest.Size(400, 100), nsgotest.Environment(core.Environment{Locale: "en-US"}))
	app.Settle()

	firstID := app.Find("id:preview-inline-thumb").ID

	// Recycle the same view to a different image with the exact same text.
	replySig.Set(&state.ReplyRef{
		EventID:    "$img-b",
		MsgType:    string(event.MsgImage),
		Snippet:    "Image",
		ThumbCount: 1,
		Thumbs: [state.MaxPreviewThumbs]state.PreviewThumb{
			{MXC: "mxc://example.org/photo-b"},
		},
	})
	app.Settle()

	secondID := app.Find("id:preview-inline-thumb").ID
	if secondID == firstID {
		t.Fatalf("inlinePreviewThumb kept stale attachment (ID=%d) when recycled from photo-a to photo-b", secondID)
	}
}
