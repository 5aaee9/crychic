// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/event"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

// composerLinkPreviewDelay lets typing settle before a draft's link goes to
// the homeserver, so half-typed URLs are not fetched.
const composerLinkPreviewDelay = 600 * time.Millisecond

// composerLinkPreview fetches the preview for the draft's first link and
// shows it above the input with a button to leave it out. A send bundles
// it only once it has loaded; a slow page never holds a message back.
// root is the composer, whose layout animates as the preview comes and goes.
func (a *App) composerLinkPreview(cx *core.Scope, cs *composerState, root *core.Ref) core.Node {
	key := stablePreviewKey(cx, func() (urlPreviewKey, bool) {
		_ = a.rev.Get()
		rid := a.selectedRoom.Get()
		u := matrix.LinkPreviewCandidate(cs.text.Get())
		if rid == "" || u == "" || u == cs.dismissedPreview.Get() || a.matrix == nil || !a.matrix.URLPreviewsAllowed(rid) {
			return urlPreviewKey{}, false
		}
		return urlPreviewKey{room: rid, url: u}, true
	})
	fetched := core.NewResource(cx, key, func(ctx context.Context, k urlPreviewKey, _ core.ResourceInfo) (*event.BeeperLinkPreview, error) {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(composerLinkPreviewDelay):
		}
		return a.matrix.LinkPreviewForSend(ctx, k.room, k.url)
	})
	cs.linkPreview = func() *event.BeeperLinkPreview {
		k, ok := key()
		if !ok {
			return nil
		}
		if p, ok := fetched.Get(); ok && p != nil && p.MatchedURL == k.url {
			return p
		}
		return nil
	}
	previewAt := func() *state.LinkPreview { return matrix.LinkPreviewState(cs.linkPreview()) }
	visible := func() bool { return previewAt() != nil }
	wasVisible, prevRoom := core.Untracked(cx, visible), core.Untracked(cx, a.selectedRoom.Get)
	cx.Effect(func() {
		now, room := visible(), a.selectedRoom.Get()
		cx.Untrack(func() {
			toggled := now != wasVisible && room == prevRoom
			wasVisible, prevRoom = now, room
			if toggled {
				cs.animateLayout(cx, root)
			}
		})
	})
	return core.Show{
		When: visible,
		Then: func(cx *core.Scope) core.Node {
			summary := a.linkPreviewSummary(previewAt, func() bool { return true }, func(pt core.Points) core.Points { return pt })
			dismiss := core.View{
				LabelFunc: func() string { return locales.ChatRemoveLinkPreview(cx) },
				Tooltip:   a.tooltipFunc(func() string { return locales.ChatRemoveLinkPreview(cx) }),
				OnPress: func(core.PressEvent) {
					if p := previewAt(); p != nil {
						cs.dismissedPreview.Set(p.URL)
					}
				},
				StyleFunc: func() core.Style {
					return core.Style{
						Width:          core.Pt(uiPt(24)),
						Height:         core.Pt(uiPt(24)),
						FlexShrink:     core.NoShrink,
						CornerRadius:   uiPt(999),
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
						Cursor:         core.CursorPointer,
						Hover:          &core.Style{Background: a.roles().Hover},
					}
				},
				Children: []core.Node{
					core.Icon{
						SVG: lucide.X(),
						StyleFunc: func() core.Style {
							return core.Style{FontSize: uiPt(13), Color: a.roles().TextMuted}
						},
					},
				},
			}
			return core.View{
				TestID: "composer-link-preview",
				StyleFunc: func() core.Style {
					p := a.roles()
					return core.Style{
						Height:      core.Pt(uiPt(linkPreviewCardHeight)),
						Direction:   core.Row,
						AlignItems:  core.AlignCenter,
						Gap:         uiPt(10),
						Padding:     edgesXY(uiPt(12), uiPt(7)),
						Background:  p.Sidebar,
						Borders:     core.Edges{Bottom: 1},
						BorderColor: p.Hairline,
					}
				},
				Children: append(summary, dismiss),
			}
		},
	}
}
