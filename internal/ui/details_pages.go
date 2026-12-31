// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"github.com/nsgo-dev/nsgo/base"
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

func (p detailsPage) testID() string {
	if p == detailsPageMain {
		return "details-page-main"
	}
	return "details-page-" + string(p)
}

func (a *App) currentDetailsPage() detailsPage {
	routes := a.detailsNav.Routes()
	if len(routes) == 0 {
		return detailsPageMain
	}
	return routes[len(routes)-1]
}

func (a *App) setDetailsPage(page detailsPage) {
	if a.detailsNav == nil {
		return
	}
	same := func(x, y detailsPage) bool { return x == y }
	if page == detailsPageMain {
		a.detailsNav.SetRoutesKeeping(same, detailsPageMain)
		return
	}
	a.detailsNav.SetRoutesKeeping(same, detailsPageMain, page)
}

func (a *App) pushDetailsPage(page detailsPage) {
	if a.detailsNav == nil || page == detailsPageMain || a.currentDetailsPage() == page {
		return
	}
	a.detailsNav.Push(page)
}

func (a *App) popDetailsPage() bool {
	if a.detailsNav == nil || a.detailsNav.Depth() == 0 {
		return false
	}
	a.detailsNav.Pop(1)
	return true
}

func (a *App) resetDetailsNav() {
	if a.detailsNav == nil {
		return
	}
	a.detailsNav.PopToRoot()
}

// HeaderHidden is fixed at mount. Keep the same header owner across rotation
// so the stack and its scroll positions survive the move to a card.
func (a *App) nativeDetailsHeaders(cx *core.Scope) bool {
	return core.Untracked(cx, func() bool {
		env := cx.Env()
		return env.OS() == core.OSIOS && !env.Simulated() && env.Idiom() == core.IdiomPhone &&
			env.VerticalBarEdge() == core.VerticalBarUnspecified && a.isMobileLayout()
	})
}

func (p detailsPage) supportsNativeHeader() bool {
	switch p {
	case detailsPageAccess, detailsPageStickers, detailsPageAdvanced:
		return true
	default:
		return false
	}
}

func (a *App) useNativeDetailsHeader(screen *base.NavPage, closePopup func()) {
	screen.HeaderHidden = false
	screen.HeaderRight = core.Show{
		When: func() bool { return !a.isMobileLayout() },
		Then: func(cx *core.Scope) core.Node { return a.adwCloseButton(cx, closePopup) },
	}
}

func (a *App) detailsNavPage(cx *core.Scope, page detailsPage, isSpace bool, content core.Node) base.NavPage {
	var children []core.Node
	if content != nil {
		children = []core.Node{content}
	}
	return base.NavPage{
		TestID:       page.testID(),
		HeaderHidden: true,
		TitleFunc: func() string {
			if page == detailsPageMain {
				return locales.DetailsTitle(cx)
			}
			return page.title(cx, isSpace)
		},
		StyleFunc: func() core.Style {
			bg := a.roles().Sidebar
			if a.isMobileLayout() {
				bg = a.roles().View
			}
			return core.Style{
				FlexGrow:   1,
				MinHeight:  core.Pt(0),
				Direction:  core.Column,
				Background: bg,
			}
		},
		Children: children,
	}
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
	return a.detailsList(cx, func() string { return page.title(cx, isSpace) }, func() { a.popDetailsPage() }, sections, footer)
}

func detailsScroll(sections []core.Node) core.Scroll {
	return core.Scroll{
		Style:    core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
		Children: []core.Node{detailsPageContent(sections, uiPt(16))},
	}
}

func (a *App) detailsList(cx *core.Scope, title func() string, back func(), sections []core.Node, footer core.Node) core.Node {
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
						return a.adwIconButtonFunc(cx, lucide.ArrowLeft, func() string { return locales.CommonBack(cx) }, nil, back)
					},
				},
				paneTitle(cx, title),
			},
		},
		detailsScroll(sections),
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
		a.pushDetailsPage(page)
	})
}
