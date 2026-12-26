// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-rich/formula"
	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/state"
)

func TestParseMatrixHTMLMath(t *testing.T) {
	// Inline Matrix math (<span data-mx-maths="...">) becomes textview.Math.
	doc := rewriteDocumentLinks(parseMatrixHTML(`<p>Area is <span data-mx-maths="A = \pi r^2"><code>A = \pi r^2</code></span>.</p>`))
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
	blockDoc := rewriteDocumentLinks(parseMatrixHTML(`<p>Integral:</p><div data-mx-maths="\int_0^1 x\,dx"><code>\int_0^1 x\,dx</code></div>`))
	if len(blockDoc.Blocks) != 2 {
		t.Fatalf("display math blocks = %d, want 2: %#v", len(blockDoc.Blocks), blockDoc.Blocks)
	}
	bm, ok := blockDoc.Blocks[1].(textview.Math)
	if !ok || bm.TeX != `\int_0^1 x\,dx` {
		t.Fatalf("block[1] = %#v, want Math{\\int_0^1 x\\,dx}", blockDoc.Blocks[1])
	}

	// Combined spoiler + math stays wrapped in a Spoiler.
	spoilerDoc := rewriteDocumentLinks(parseMatrixHTML(`<p><span data-mx-spoiler="hint" data-mx-maths="x^2">x^2</span></p>`))
	sp := spoilerDoc.Blocks[0].(textview.Paragraph).Content[0]
	spoiler, ok := sp.(textview.Spoiler)
	if !ok || spoiler.Reason != "hint" || len(spoiler.Content) != 1 {
		t.Fatalf("spoiler math = %#v, want Spoiler{Reason: hint}", sp)
	}
	if m, ok := spoiler.Content[0].(textview.Math); !ok || m.TeX != "x^2" {
		t.Fatalf("spoiler inner = %#v, want Math{x^2}", spoiler.Content[0])
	}
}

func TestSingleLineRichSpans(t *testing.T) {
	a := &App{}
	html := `<p><b>Bold</b> <del>strike</del> <span data-mx-maths="e^{i\pi}+1=0">e^{i\pi}+1=0</span> <img data-mx-emoticon src="mxc://example.org/cat" alt=":cat:"/> <span data-mx-spoiler>secret</span></p>`
	spans := a.singleLineRichSpans(html, 0, 0, core.Style{}, "[Spoiler]", 16)
	var hasBold, hasStrike, hasMath, hasEmoji, hasSpoiler bool
	for _, sp := range spans {
		if sp.Content == "Bold" && sp.Style.FontWeight == core.FontWeightBold {
			hasBold = true
		}
		if sp.Content == " strike" && sp.Style.TextDecoration == core.TextDecorationLineThrough {
			hasStrike = true
		}
		if fv, ok := sp.Attachment.(formula.View); ok && fv.Source == `e^{i\pi}+1=0` && !fv.Display {
			hasMath = true
		}
		if em, ok := sp.Attachment.(inlinePreviewEmoji); ok && em.mxc == "mxc://example.org/cat" && em.edge == 16 {
			hasEmoji = true
		}
		if sp.Content == " [Spoiler]" {
			hasSpoiler = true
		}
	}
	if !hasBold || !hasStrike || !hasMath || !hasEmoji || !hasSpoiler {
		t.Fatalf("missing expected spans in %#v (bold=%v strike=%v math=%v emoji=%v spoiler=%v)",
			spans, hasBold, hasStrike, hasMath, hasEmoji, hasSpoiler)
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
