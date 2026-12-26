// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"

	"crychic/internal/locales"
	"crychic/internal/state"
)

func TestAutoSpacingToggle(t *testing.T) {
	a, app := newUserPillTimelineApp(t,
		&state.Message{EventID: "$plain", Sender: "@alice:example.org", MsgType: "m.text", Body: "用Go写"},
		&state.Message{EventID: "$html", Sender: "@alice:example.org", MsgType: "m.text", Body: "版本2", FormattedBody: "<strong>版本2</strong>"},
	)
	app.Find("text:用Go写")
	app.Find("text:版本2")
	a.openSettingsTab("general")
	app.Settle()
	app.Press("role:switch Automatic spacing")
	app.Settle()
	a.settingsOpen.Set(false)
	app.Settle()
	if !a.prefsStore.Get().AutoSpacing {
		t.Fatal("automatic spacing preference was not saved")
	}
	for _, selector := range []string{"text:用", "text:Go", "text:版本"} {
		span := app.Span(selector)
		_, end := span.ContentRange(app.Find(selector).Text)
		if end == span.End {
			t.Fatalf("missing trailing spacing on %s", selector)
		}
	}
	if app.Span("text:写").Padded || app.Span("id:message-body >> text:2").Padded {
		t.Fatal("unexpected spacing on the final span")
	}
	app.RightClick("text:Go")
	app.Settle()
	app.Press("text:Copy Text")
	app.Settle()
	if app.Clipboard != "用Go写" {
		t.Fatalf("copied %q", app.Clipboard)
	}
	app.SelectTextRange("id:message-body >> nth=1", "text:版本", 1, "text:版本", len([]rune(app.Find("text:版本").Text)))
	app.Key("mod+c")
	if app.Clipboard != "本2" {
		t.Fatalf("copied selection %q", app.Clipboard)
	}
	a.setAutoSpacing(false)
	app.Settle()
	app.Find("text:用Go写")
	app.Find("text:版本2")
}

func TestMessageSpacingRuns(t *testing.T) {
	for src, want := range map[string]string{
		"用Go写版本2":                 "用 Go 写版本 2",
		"かなAカナ2ㄅ":                 "かな A カナ 2 ㄅ",
		"サーバーA コーヒー2":             "サーバー A コーヒー 2",
		"全角ＡＢＣ中文ａｂｃ全角１２３":         "全角ＡＢＣ中文ａｂｃ全角１２３",
		"中文café和e\u0301文":         "中文 café 和 e\u0301 文",
		"温度-5°C 张三·李四":            "温度-5°C 张三·李四",
		"한글ABC 3개 Go한국어2 한A ㄱ3": "한글ABC 3개 Go한국어2 한A ㄱ3",
		"已有  spaces，😀中文。":         "已有  spaces，😀中文。",
	} {
		runs := messageSpacingRuns(src)
		if strings.Join(runs, "") != src || strings.Join(runs, " ") != want {
			t.Errorf("messageSpacingRuns(%q) = %q", src, runs)
		}
	}
}

func TestMessageBodyDocumentSpacing(t *testing.T) {
	const url = "https://example.org/中文Go"
	for _, tc := range []struct {
		src       string
		formatted bool
		want      string
	}{
		{"用Go写 " + url, false, "用Go写 " + url},
		{`<span data-mx-spoiler><strong>用Go写</strong></span> <code>中文Go</code> <a href="` + url + `">链接</a>`, true, "用Go写 中文Go 链接"},
	} {
		doc := messageBodyDocument(tc.src, tc.formatted, true, 0, 0)
		content := doc.Blocks[0].(textview.Paragraph).Content
		if got := inlinePlainText(content); got != tc.want {
			t.Errorf("text = %q, want %q", got, tc.want)
		}
		if link := content[len(content)-1].(textview.Custom); link.Attributes["url"] != url {
			t.Errorf("link = %+v", link)
		}
	}
}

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
		`<img data-mx-emoticon src="mxc://example.org/a" alt=":a:"> <img src="https://example.org/b.png" alt="B"> ` +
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

func TestHTMLImagesAreEmoticonsOnlyWithTheAttribute(t *testing.T) {
	doc := rewriteDocumentLinks(textview.ParseHTML(
		`<img data-mx-emoticon="" src="mxc://example.org/a" alt=":a:" height="32"><img src="mxc://example.org/b" alt="chart" width="600" height="300">`))
	p, ok := doc.Blocks[0].(textview.Paragraph)
	if !ok || len(p.Content) != 2 {
		t.Fatalf("blocks = %#v, want one paragraph of two inlines", doc.Blocks)
	}
	if c, ok := p.Content[0].(textview.Custom); !ok || c.Name != "mx_emoticon" {
		t.Errorf("first image = %#v, want mx_emoticon", p.Content[0])
	}
	c, ok := p.Content[1].(textview.Custom)
	if !ok || c.Name != "mx_image" || c.Attributes["width"] != "600" || c.Attributes["height"] != "300" {
		t.Fatalf("second image = %#v, want mx_image of 600x300", p.Content[1])
	}
	if w, h := inlineHTMLImageBox(c.Attributes["width"], c.Attributes["height"]); w != inlineHTMLImageMaxEdge || h != inlineHTMLImageMaxEdge/2 {
		t.Errorf("box = %vx%v, want %vx%v", w, h, inlineHTMLImageMaxEdge, inlineHTMLImageMaxEdge/2)
	}
	if w, h := inlineHTMLImageBox("", "48"); w != 48 || h != 48 {
		t.Errorf("box of height 48 = %vx%v, want 48x48", w, h)
	}
	if w, h := inlineHTMLImageBox("", ""); w != inlineEmoticonEdge || h != inlineEmoticonEdge {
		t.Errorf("box without size = %vx%v, want the emoticon edge", w, h)
	}
}

func TestHTMLMatrixColorsAndSpoilers(t *testing.T) {
	doc := rewriteDocumentLinks(textview.ParseHTML(
		`<font data-mx-color="#336699" data-mx-bg-color="#FFFFFF">a</font>` +
			`<span data-mx-color="currentColor">b</span>` +
			`<span data-mx-spoiler="plot"><b>c</b></span><span data-mx-spoiler>d</span>`))
	p, ok := doc.Blocks[0].(textview.Paragraph)
	if !ok || len(p.Content) != 4 {
		t.Fatalf("blocks = %#v, want one paragraph of four inlines", doc.Blocks)
	}
	if s, ok := p.Content[0].(textview.Span); !ok || s.Color != core.RGB(0x336699) || s.Background != core.RGB(0xffffff) {
		t.Errorf("colored span = %#v, want 336699 on ffffff", p.Content[0])
	}
	if s, ok := p.Content[1].(textview.Span); !ok || s.Color != 0 {
		t.Errorf("span with a non-hex color = %#v, want no color", p.Content[1])
	}
	for i, reason := range []string{"plot", ""} {
		sp, ok := p.Content[2+i].(textview.Spoiler)
		if !ok || sp.Reason != reason {
			t.Errorf("spoiler %d = %#v, want reason %q", i, p.Content[2+i], reason)
		}
	}
}

func TestMarkdownDisplayFlattensColoredSpans(t *testing.T) {
	doc := markdownDisplayDocument(textview.ParseHTML(`<font data-mx-color="#336699">blue <b>bold</b></font>`))
	if got, want := doc.Markdown(), "blue **bold**"; strings.TrimSpace(got) != want {
		t.Fatalf("Markdown() = %q, want %q", got, want)
	}
}

func TestHTMLLinksWithoutSchemeOpenOverHTTPS(t *testing.T) {
	doc := rewriteDocumentLinks(textview.ParseHTML(
		`<a href="example.org/docs">docs</a> <a href="matrix.to/#/@bob:example.org">Bob</a> <a href="not a link">x</a>`))
	p, ok := doc.Blocks[0].(textview.Paragraph)
	if !ok {
		t.Fatalf("block = %T, want Paragraph", doc.Blocks[0])
	}
	var got []string
	for _, in := range p.Content {
		if c, ok := in.(textview.Custom); ok {
			got = append(got, c.Name+":"+c.Attributes["url"]+c.Attributes["user_id"])
		}
	}
	want := []string{"link:https://example.org/docs", "mx_mention:@bob:example.org", "link:not a link"}
	if !slices.Equal(got, want) {
		t.Fatalf("custom inlines = %q, want %q", got, want)
	}
}

func TestInvalidLinkTooltip(t *testing.T) {
	en := locales.In("en")
	for in, want := range map[string]string{
		"not a link":           "Invalid link\nnot a link",
		"javascript:alert(1)":  "Invalid link\njavascript:alert(1)",
		"":                     "Invalid link",
		"mailto:a@example.org": "Open mailto:a@example.org",
	} {
		if got := formatLinkHoverTooltip(en, in); got != want {
			t.Errorf("formatLinkHoverTooltip(%q) = %q, want %q", in, got, want)
		}
	}
	if got := formatLinkHoverTooltip(locales.In("zh-Hans"), "docs/page"); got != "无效的链接\ndocs/page" {
		t.Errorf("zh-Hans tooltip = %q", got)
	}
}
