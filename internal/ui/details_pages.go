// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"

	"crychic/internal/locales"
)

// detailsPage names a page of the room details dialog.
type detailsPage string

const (
	detailsPageMain        detailsPage = ""
	detailsPageEdit        detailsPage = "edit"
	detailsPageProfile     detailsPage = "profile"
	detailsPageAccess      detailsPage = "access"
	detailsPagePermissions detailsPage = "permissions"
	detailsPageStickers    detailsPage = "stickers"
	detailsPageAdvanced    detailsPage = "advanced"
)

func (p detailsPage) title(cx *core.Scope, isSpace bool) string {
	switch p {
	case detailsPageEdit:
		if isSpace {
			return locales.DetailsEditSpace(cx)
		}
		return locales.DetailsEditRoom(cx)
	case detailsPageProfile:
		return locales.DetailsYourProfile(cx)
	case detailsPageAccess:
		return locales.DetailsAccessPrivacy(cx)
	case detailsPagePermissions:
		return locales.DetailsPermissions(cx)
	case detailsPageStickers:
		return locales.DetailsCustomEmojiPacks(cx)
	case detailsPageAdvanced:
		return locales.DetailsAdvanced(cx)
	}
	return ""
}

// detailsPageContent lays out the groups of one details page.
func detailsPageContent(sections []core.Node, top core.Points) core.Node {
	return core.View{
		Style:    core.Style{Padding: core.Edges{Left: uiPt(16), Top: top, Right: uiPt(16), Bottom: uiPt(16)}, Gap: uiPt(16)},
		Children: sections,
	}
}

// detailsSubpage renders a details subpage: a header bar with a back button
// and the page title above its scrolling groups. The dialog's close button
// floats over the right end of the header.
func (a *App) detailsSubpage(cx *core.Scope, page detailsPage, isSpace bool, sections []core.Node) core.Node {
	return a.detailsSubpageWithFooter(cx, page, isSpace, sections, nil)
}

func (a *App) detailsSubpageWithFooter(cx *core.Scope, page detailsPage, isSpace bool, sections []core.Node, footer core.Node) core.Node {
	children := []core.Node{
		core.View{
			StyleFunc: func() core.Style {
				pad := core.Edges{Left: uiPt(headerBackInset), Right: uiPt(52)}
				if a.isMobileLayout() {
					pad = core.Edges{Left: uiPt(48), Right: uiPt(16)}
					if a.verticalBar.holdsBack() {
						pad.Left = uiPt(16)
					}
				}
				return core.Style{
					Height:      core.Pt(uiPt(headerBarHeight)),
					FlexShrink:  core.NoShrink,
					Direction:   core.Row,
					AlignItems:  core.AlignCenter,
					Gap:         uiPt(6),
					Padding:     pad,
					Borders:     core.Edges{Bottom: 1},
					BorderColor: a.roles().Hairline,
				}
			},
			Children: []core.Node{
				core.Show{
					When: func() bool { return !a.isMobileLayout() },
					Then: func(cx *core.Scope) core.Node {
						return a.adwIconButtonFunc(cx, lucide.ArrowLeft, func() string { return locales.CommonBack(cx) }, nil, func() {
							a.detailsPage.Set(detailsPageMain)
						})
					},
				},
				core.Text{
					ContentFunc:           func() string { return page.title(cx, isSpace) },
					MaxLines:              1,
					MaxFontSizeMultiplier: chromeMaxFontScale,
					StyleFunc: func() core.Style {
						return core.Style{
							FlexGrow:   1,
							MinWidth:   core.Pt(0),
							FontSize:   uiPt(14.5),
							FontWeight: core.FontWeightBold,
							Color:      a.roles().Text,
						}
					},
				},
			},
		},
		core.Scroll{
			Style:    core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
			Children: []core.Node{detailsPageContent(sections, uiPt(16))},
		},
	}
	if footer != nil {
		children = append(children, footer)
	}
	return core.View{
		Style:    core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
		Children: children,
	}
}

// detailsNavRow is a main page row that opens a subpage.
func (a *App) detailsNavRow(cx *core.Scope, page detailsPage, subtitle func() string) core.Node {
	return a.adwActionRowFunc(cx, func() string { return page.title(cx, false) }, subtitle, a.adwChevronIcon(), func() {
		a.detailsPage.Set(page)
	})
}
