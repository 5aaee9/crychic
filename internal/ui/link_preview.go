// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"net/url"

	"crychic/internal/matrix/media"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

const (
	// linkPreviewCardHeight is fixed so a card never changes its row's
	// height once shown: long titles and descriptions truncate instead.
	linkPreviewCardHeight  = core.Points(64)
	linkPreviewMarginTop   = core.Points(4)
	linkPreviewMarginBelow = core.Points(2)
	linkPreviewRowHeight   = linkPreviewCardHeight + linkPreviewMarginTop + linkPreviewMarginBelow
	linkPreviewThumbSize   = core.Points(48)
)

// linkPreviewOf returns the preview the sender bundled with m. It is known
// before m is laid out, unlike one fetched from the homeserver.
func linkPreviewOf(m *state.Message) *state.LinkPreview {
	if m == nil || m.IsRedacted || hidesLinkPreview(m) {
		return nil
	}
	return m.LinkPreview
}

// hidesLinkPreview reports whether m shows no link preview: a card for the
// site a disguised link names, or for the one it opens, would lend the
// disguise a look of trust.
func hidesLinkPreview(m *state.Message) bool {
	return messageCautions(m)&matrix.CautionDisguisedLink != 0
}

func linkPreviewHost(p *state.LinkPreview) string {
	if u, err := url.Parse(p.URL); err == nil {
		return u.Host
	}
	return ""
}

type urlPreviewKey struct {
	room id.RoomID
	url  string
}

// previewURLOf returns the link the homeserver may preview for m, or ""
// when m bundles its own preview or shows none.
func previewURLOf(m *state.Message) string {
	if m == nil || m.IsRedacted || m.LinkPreview != nil || hidesLinkPreview(m) {
		return ""
	}
	return m.PreviewURL
}

// urlPreviewKey names the homeserver preview to fetch for m, if any.
func (a *App) urlPreviewKey(m *state.Message) (urlPreviewKey, bool) {
	_ = a.rev.Get()
	u := previewURLOf(m)
	if u == "" || a.matrix == nil || !a.matrix.URLPreviewsAllowed(m.RoomID) {
		return urlPreviewKey{}, false
	}
	return urlPreviewKey{room: m.RoomID, url: u}, true
}

// stablePreviewKey memoizes key, so a resource loading from it restarts
// only when the link changes. Without it every store revision or keystroke
// would cancel the fetch in flight, image upload included.
func stablePreviewKey(cx *core.Scope, key func() (urlPreviewKey, bool)) func() (urlPreviewKey, bool) {
	type keyed struct {
		key urlPreviewKey
		ok  bool
	}
	memo := core.NewMemo(cx, func() keyed {
		k, ok := key()
		return keyed{k, ok}
	})
	return func() (urlPreviewKey, bool) {
		v := memo.Get()
		return v.key, v.ok
	}
}

// linkPreviewCard shows a message's link preview under its body: the one
// the sender bundled, else one fetched from the homeserver. The second line
// is the description, else the site name; the last line is the host the
// card opens, which a preview cannot fake. It also reports reactively whether
// a preview card is currently shown so trailing message metadata stays clear
// of it.
func (a *App) linkPreviewCard(cx *core.Scope, msgAt func() *state.Message) (core.Node, func() bool) {
	fetched := core.NewResource(cx,
		stablePreviewKey(cx, func() (urlPreviewKey, bool) { return a.urlPreviewKey(msgAt()) }),
		func(ctx context.Context, k urlPreviewKey, _ core.ResourceInfo) (*state.LinkPreview, error) {
			return a.matrix.URLPreview(ctx, k.room, k.url)
		},
	)
	// Async fetched previews wait while the user is actively dragging or
	// coasting in momentum so a newly loaded card never shifts rows mid-glide.
	// Bundled and already-cached previews are reserved on frame 1 and show
	// immediately.
	displayedFetched := core.NewSignal[*state.LinkPreview](cx, nil)
	cx.Effect(func() {
		p, ok := fetched.Get()
		held := a.chatView != nil && a.chatView.IsMotionHeld()
		if !ok {
			displayedFetched.Set(nil)
			return
		}
		if !held || p == nil {
			displayedFetched.Set(p)
		}
	})
	previewAt := func() *state.LinkPreview {
		m := msgAt()
		if p := linkPreviewOf(m); p != nil {
			return p
		}
		k, ok := a.urlPreviewKey(m)
		if !ok {
			return nil
		}
		if p := displayedFetched.Get(); p != nil && p.URL == k.url {
			return p
		}
		// The fetch has not reported yet (or is held during scroll motion);
		// a cached preview shows on the first frame instead of growing the row
		// a frame later.
		return a.matrix.PeekURLPreview(k.url)
	}
	visible := func() bool { return previewAt() != nil }
	node := core.Show{
		When: visible,
		Then: func(cx *core.Scope) core.Node {
			target := func() string {
				if p := previewAt(); p != nil {
					return p.URL
				}
				return ""
			}
			return core.View{
				TestID:    "link-preview",
				LabelFunc: func() string { return linkPreviewTitle(previewAt()) },
				Tooltip:   a.tooltipFunc(func() string { return formatLinkHoverTooltip(locales.For(cx), target()) }),
				OnPress: func(core.PressEvent) {
					if u := target(); u != "" {
						cx.OpenURL(u, nil)
					}
				},
				StyleFunc: func() core.Style {
					p := a.roles()
					return core.Style{
						Width:         core.Pct(100),
						MaxWidth:      core.Pt(uiPt(360)),
						Height:        core.Pt(a.chatTextPt(uiPt(linkPreviewCardHeight))),
						Direction:     core.Row,
						AlignItems:    core.AlignCenter,
						Gap:           uiPt(10),
						Padding:       edgesXY(uiPt(8), a.chatTextPt(uiPt(7))),
						Margin:        core.Edges{Top: uiPt(linkPreviewMarginTop), Bottom: uiPt(linkPreviewMarginBelow)},
						CornerRadius:  uiPt(10),
						Overflow:      core.Hidden,
						Cursor:        core.CursorPointer,
						Background:    p.Card,
						BorderWidth:   1,
						BorderColor:   p.Border,
						Hover:         &core.Style{Background: p.Hover},
						PointerEvents: a.messageContentPointerEvents(),
					}
				},
				Children: a.linkPreviewSummary(previewAt, func() bool { return a.mediaShown(msgAt()) }, a.chatTextPt),
			}
		},
	}
	return node, visible
}

func linkPreviewTitle(p *state.LinkPreview) string {
	if p == nil {
		return ""
	}
	if p.Title != "" {
		return p.Title
	}
	return p.Description
}

// linkPreviewSummary is a preview's thumbnail, when it has one and
// showImage allows it, beside its title, detail and host lines. The detail
// is the description, else the site name; the host is the one the link
// opens, which a preview cannot fake.
func (a *App) linkPreviewSummary(previewAt func() *state.LinkPreview, showImage func() bool, textPt func(core.Points) core.Points) []core.Node {
	field := func(get func(*state.LinkPreview) string) func() string {
		return func() string {
			if p := previewAt(); p != nil {
				return get(p)
			}
			return ""
		}
	}
	title := field(linkPreviewTitle)
	detail := field(func(p *state.LinkPreview) string {
		if p.Title != "" && p.Description != "" {
			return p.Description
		}
		return p.SiteName
	})
	host := field(linkPreviewHost)
	imageRef := func() media.Ref {
		p := previewAt()
		if p == nil || p.ImageMXC == "" || !showImage() {
			return media.Ref{}
		}
		return media.Ref{MXC: p.ImageMXC, File: p.ImageFile, MIME: p.ImageMime, Use: media.Inline, Size: int(uiPt(linkPreviewThumbSize)) * 2}
	}
	text := func(content func() string, style func() core.Style) core.Node {
		return core.Text{ContentFunc: content, MaxLines: 1, StyleFunc: style}
	}
	return []core.Node{
		core.Show{
			When: func() bool { return imageRef().MXC != "" },
			Then: func(cx *core.Scope) core.Node {
				picture := a.trackMedia(cx, imageRef, nil)
				return core.View{
					StyleFunc: func() core.Style {
						return core.Style{
							Width:          core.Pt(min(uiPt(linkPreviewThumbSize), textPt(uiPt(linkPreviewThumbSize)))),
							Height:         core.Pt(min(uiPt(linkPreviewThumbSize), textPt(uiPt(linkPreviewThumbSize)))),
							FlexShrink:     core.NoShrink,
							CornerRadius:   uiPt(6),
							Overflow:       core.Hidden,
							Background:     a.roles().Hover,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
						}
					},
					Children: []core.Node{
						picture.View(mediaViewSpec{
							Fit:    core.Cover,
							Style:  fillBox,
							Failed: a.mediaFailedIcon(uiPt(18)),
							Placeholder: func(*core.Scope) core.Node {
								return core.Icon{
									SVG: lucide.Link(),
									StyleFunc: func() core.Style {
										return core.Style{FontSize: uiPt(18), Color: a.roles().TextFaint}
									},
								}
							},
						}),
					},
				}
			},
		},
		core.View{
			Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 1},
			Children: []core.Node{
				text(title, func() core.Style {
					return core.Style{FontSize: textPt(uiPt(13.5)), FontWeight: core.FontWeightSemibold, Color: a.roles().Text}
				}),
				core.Show{
					When: func() bool { return detail() != "" },
					Then: func(*core.Scope) core.Node {
						return text(detail, func() core.Style {
							return core.Style{FontSize: textPt(uiPt(12.5)), Color: a.roles().TextSecondary}
						})
					},
				},
				text(host, func() core.Style {
					return core.Style{FontSize: textPt(uiPt(12)), Color: a.roles().TextMuted}
				}),
			},
		},
	}
}
