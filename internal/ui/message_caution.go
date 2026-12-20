// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"net/url"
	"strings"
	"sync"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
	"crychic/internal/theme"
)

// Cautions show as lines of this height above a message's text.
const (
	cautionLineHeight core.Points = 18
	cautionGap        core.Points = 4
)

// cautionCache holds the cautions of formatted bodies, as row height
// estimates read them for every unmeasured row on each timeline update.
var cautionCache = struct {
	sync.Mutex
	byBody map[string]matrix.Caution
}{byBody: map[string]matrix.Caution{}}

// cautionCacheMax bounds the cache: it starts over once this full.
const cautionCacheMax = 1024

// messageCautions returns the ways m's formatted body may mislead.
func messageCautions(m *state.Message) matrix.Caution {
	if !isFormattedMessage(m) {
		return 0
	}
	cautionCache.Lock()
	defer cautionCache.Unlock()
	c, ok := cautionCache.byBody[m.FormattedBody]
	if !ok {
		c = matrix.Cautions(m.FormattedBody)
		if len(cautionCache.byBody) >= cautionCacheMax {
			clear(cautionCache.byBody)
		}
		cautionCache.byBody[m.FormattedBody] = c
	}
	return c
}

// cautionTexts returns the lines c shows, most dangerous first.
func cautionTexts(msgs locales.Messages, c matrix.Caution) []string {
	var out []string
	if c&matrix.CautionDisguisedLink != 0 {
		out = append(out, msgs.MsgCautionDisguisedLink())
	}
	if c&matrix.CautionFakeMention != 0 {
		out = append(out, msgs.MsgCautionFakeMention())
	}
	if c&matrix.CautionExternalImage != 0 {
		out = append(out, msgs.MsgCautionExternalImage())
	}
	return out
}

// cautionsHeight is the height the cautions of m take above its text.
func cautionsHeight(m *state.Message, textScale float32) core.Points {
	c := messageCautions(m)
	n := 0
	for ; c != 0; c &= c - 1 {
		n++
	}
	if n == 0 {
		return 0
	}
	return core.Points(n)*scalePt(uiPt(cautionLineHeight), textScale) + uiPt(cautionGap)
}

// cautionContrast is the least contrast of caution lines with the view:
// WCAG's floor for small text, as they are 12.5 points.
const cautionContrast = 4.5

// cautionColor is the theme's yellow, darkened or lightened just enough
// to read at cautionContrast on the view, as Latte's is too pale.
func (a *App) cautionColor() core.Color {
	p := a.roles()
	return theme.Readable(p.Warning, p.View, cautionContrast)
}

// messageCautionsNode shows what in the message at msgAt may mislead, a
// line for each kind, above its text.
func (a *App) messageCautionsNode(cx *core.Scope, msgAt func() *state.Message) core.Node {
	cautions := core.NewMemo(cx, func() matrix.Caution {
		if m := msgAt(); m != nil && showMessageBodyText(m) {
			return messageCautions(m)
		}
		return 0
	})
	return core.Show{
		When: func() bool { return cautions.Get() != 0 },
		Then: func(cx *core.Scope) core.Node {
			return core.Dynamic(func(cx *core.Scope) core.Node {
				texts := cautionTexts(locales.For(cx), cautions.Get())
				lines := make([]core.Node, 0, len(texts))
				for _, text := range texts {
					lines = append(lines, core.View{
						StyleFunc: func() core.Style {
							return core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(6), MinHeight: core.Pt(a.chatTextPt(uiPt(cautionLineHeight)))}
						},
						Children: []core.Node{
							core.Icon{
								SVG: lucide.TriangleAlert(),
								StyleFunc: func() core.Style {
									return core.Style{FontSize: uiPt(13), Color: a.cautionColor(), FlexShrink: core.NoShrink}
								},
							},
							core.Text{
								Content: text,
								StyleFunc: func() core.Style {
									return core.Style{FontSize: a.chatTextPt(uiPt(12.5)), LineHeight: a.chatTextPt(uiPt(cautionLineHeight)), Color: a.cautionColor(),
										FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}
								},
							},
						},
					})
				}
				return core.View{
					TestID:   "message-cautions",
					Style:    core.Style{Margin: core.Edges{Bottom: uiPt(cautionGap)}},
					Children: lines,
				}
			})
		},
	}
}

// linkConfirm is a link whose text shows another address than it opens,
// awaiting the reader's choice.
type linkConfirm struct {
	Shown, URL string
}

// openMessageLink opens rawURL, a link in a message showing shown, after
// asking when shown is a disguise.
func (a *App) openMessageLink(cx *core.Scope, shown, rawURL string) {
	if matrix.DisguisedLink(shown, rawURL) {
		a.linkConfirmTarget.Set(linkConfirm{Shown: strings.TrimSpace(shown), URL: rawURL})
		return
	}
	cx.OpenURL(rawURL, nil)
}

// linkDestination is what a link to rawURL opens, as a reader knows it:
// its site, or the address of a mailto link.
func linkDestination(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return rawURL
	}
	if u.Host != "" {
		return u.Host
	}
	if u.Opaque != "" {
		addr, _, _ := strings.Cut(u.Opaque, "?")
		return addr
	}
	return rawURL
}

// linkConfirmDialog asks before opening a disguised link, naming where it
// really goes.
func (a *App) linkConfirmDialog(cx *core.Scope) core.Node {
	closeDialog := func() { a.linkConfirmTarget.Set(linkConfirm{}) }
	open := func() {
		target := a.linkConfirmTarget.Get()
		closeDialog()
		if target.URL != "" {
			cx.OpenURL(target.URL, nil)
		}
	}
	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return a.linkConfirmTarget.Get().URL != "" },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closeDialog()
			}
		},
		TitleFunc: func() string { return locales.LinkConfirmTitle(cx) },
		Width:     uiPt(380),
		Body: []core.Node{
			core.View{
				Style: core.Style{Padding: core.All(uiPt(16)), Gap: uiPt(10)},
				Children: []core.Node{
					core.Text{
						ContentFunc: func() string {
							t := a.linkConfirmTarget.Get()
							return locales.LinkConfirmBody(cx, truncateRunes(t.Shown, 64))
						},
						StyleFunc: func() core.Style {
							return core.Style{FontSize: uiPt(13.5), LineHeight: uiPt(20), Color: a.roles().Text}
						},
					},
					core.Text{
						ContentFunc: func() string { return truncateRunes(a.linkConfirmTarget.Get().URL, 200) },
						Selectable:  core.SelectableOn,
						StyleFunc: func() core.Style {
							return core.Style{FontFamily: a.effectiveMonoFontFamily(), FontSize: uiPt(12.5), LineHeight: uiPt(18), Color: a.roles().TextSecondary}
						},
					},
				},
			},
		},
		Footer: []core.Node{
			a.adwCompactButton(cx, func() string { return locales.CommonCancel(cx) }, adwButtonRegular, closeDialog),
			a.adwCompactButton(cx, func() string {
				return locales.MsgOpenTarget(cx, linkDestination(a.linkConfirmTarget.Get().URL))
			}, adwButtonRegular, open),
		},
	})
}
