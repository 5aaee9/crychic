// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"encoding/json/v2"
	"strings"
	"testing"

	"crychic/internal/mxrich"
	"crychic/internal/state"
)

func TestParseRoomTopicMSC3765(t *testing.T) {
	t.Parallel()
	t.Run("stable m.topic prefers first understood html", func(t *testing.T) {
		raw := []byte(`{
			"topic": "All about **pizza** | [Recipes](https://recipes.pizza.net)",
			"m.topic": {
				"m.text": [
					{"mimetype": "text/html", "body": "All about <b>pizza</b> | <a href=\"https://recipes.pizza.net\">Recipes</a>"},
					{"body": "All about **pizza** | [Recipes](https://recipes.pizza.net)"}
				]
			}
		}`)
		got := ParseRoomTopic(raw)
		if got.HTML != `All about <b>pizza</b> | <a href="https://recipes.pizza.net">Recipes</a>` {
			t.Fatalf("HTML = %q", got.HTML)
		}
		if got.Plain != "All about **pizza** | [Recipes](https://recipes.pizza.net)" {
			t.Fatalf("Plain = %q", got.Plain)
		}
		if sub := TopicSubtitle(got.Plain, got.HTML); sub != "All about pizza | Recipes" {
			t.Fatalf("TopicSubtitle = %q", sub)
		}
	})

	t.Run("first understood plain suppresses later html per MSC1767", func(t *testing.T) {
		raw := []byte(`{
			"m.topic": {
				"m.text": [
					{"mimetype": "text/plain", "body": "Plain first"},
					{"mimetype": "text/html", "body": "<b>HTML second</b>"}
				]
			}
		}`)
		got := ParseRoomTopic(raw)
		if got.HTML != "" {
			t.Fatalf("expected empty HTML when text/plain comes first, got %q", got.HTML)
		}
		if got.Plain != "Plain first" {
			t.Fatalf("Plain = %q, want %q", got.Plain, "Plain first")
		}
	})

	t.Run("skips unknown mimetype before html", func(t *testing.T) {
		raw := []byte(`{
			"m.topic": {
				"m.text": [
					{"mimetype": "text/x-custom", "body": "custom"},
					{"mimetype": "text/html", "body": "<i>Rich</i>"}
				]
			}
		}`)
		got := ParseRoomTopic(raw)
		if got.HTML != "<i>Rich</i>" || got.Plain != "Rich" {
			t.Fatalf("got = %+v", got)
		}
	})

	t.Run("unstable org.matrix.msc3765.topic fallback", func(t *testing.T) {
		raw := []byte(`{
			"org.matrix.msc3765.topic": {
				"m.text": [
					{"mimetype": "text/html", "body": "<strong>Unstable</strong>"}
				]
			}
		}`)
		got := ParseRoomTopic(raw)
		if got.HTML != "<strong>Unstable</strong>" || got.Plain != "Unstable" {
			t.Fatalf("got = %+v", got)
		}
	})

	t.Run("legacy plain topic only", func(t *testing.T) {
		raw := []byte(`{"topic": "Line 1\nLine 2"}`)
		got := ParseRoomTopic(raw)
		if got.HTML != "" || got.Plain != "Line 1\nLine 2" {
			t.Fatalf("got = %+v", got)
		}
	})
}

func TestBuildTopicEventContent(t *testing.T) {
	t.Parallel()
	c := BuildTopicEventContent(mxrich.MarkdownDraft("Hello **world**\nSecond line"))
	if c.Topic != "Hello world\nSecond line" {
		t.Fatalf("Topic = %q", c.Topic)
	}
	if c.ExtensibleTopic == nil || len(c.ExtensibleTopic.Text) != 2 {
		t.Fatalf("ExtensibleTopic = %+v", c.ExtensibleTopic)
	}
	if c.ExtensibleTopic.Text[0].MimeType != "text/html" || !strings.Contains(c.ExtensibleTopic.Text[0].Body, "<strong>world</strong>") {
		t.Fatalf("first representation = %+v", c.ExtensibleTopic.Text[0])
	}
	if c.ExtensibleTopic.Text[1].MimeType != "text/plain" || c.ExtensibleTopic.Text[1].Body != c.Topic {
		t.Fatalf("second representation = %+v", c.ExtensibleTopic.Text[1])
	}

	raw, err := json.Marshal(c)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	parsed := ParseRoomTopic(raw)
	if parsed.Plain != c.Topic || !strings.Contains(parsed.HTML, "<strong>world</strong>") {
		t.Fatalf("round-trip = %+v", parsed)
	}

	cleared := BuildTopicEventContent(mxrich.MarkdownDraft("  \n  "))
	if cleared.Topic != "" || cleared.ExtensibleTopic != nil {
		t.Fatalf("cleared = %+v", cleared)
	}

	packs := []state.CustomEmojiPack{{
		Name: "Personal",
		Emojis: []state.CustomEmoji{{
			Shortcode: "spin",
			URL:       "mxc://example.org/spin",
			Body:      "Spin",
		}},
	}}
	withEmote := BuildTopicEventContent(mxrich.MarkdownDraft("Hi :spin:"), packs...)
	if withEmote.ExtensibleTopic == nil || len(withEmote.ExtensibleTopic.Text) == 0 ||
		!strings.Contains(withEmote.ExtensibleTopic.Text[0].Body, `data-mx-emoticon`) ||
		!strings.Contains(withEmote.ExtensibleTopic.Text[0].Body, `mxc://example.org/spin`) {
		t.Fatalf("topic with emote = %+v", withEmote.ExtensibleTopic)
	}
}
