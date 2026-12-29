// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"
	"strings"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/matrix/media"
	"crychic/internal/state"
	"crychic/internal/theme"

	"github.com/nsgo-dev/nsgo/base"
	baselocales "github.com/nsgo-dev/nsgo/base/locales"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/id"
)

const (
	emojiPickerDefaultW core.Points = 368
	emojiPickerDefaultH core.Points = 460
	// stickerImagePct is how much of a sticker tile its picture fills.
	stickerImagePct = 62.0 / 72 * 100
)

type emojiPickerState struct {
	a              *App
	opts           emojiPickerOptions
	inlinePacks    *core.Memo[[]state.CustomEmojiPack]
	inlineIndex    *core.Memo[*matrix.EmoteIndex]
	stickerPacks   *core.Memo[[]state.CustomEmojiPack]
	recentEmoji    []string
	activeTab      *core.Signal[string]
	searchOpen     *core.Signal[bool]
	searchQuery    *core.Signal[string]
	customQuery    *core.Signal[string]
	stickerQuery   *core.Signal[string]
	skinTone       *core.Signal[base.EmojiSkinTone]
	skinToneOpen   *core.Signal[bool]
	skinToneTarget *core.Signal[*base.Emoji]
	showStickerTab bool
	showInlineTab  func() bool
	showTabs       bool
}

func (a *App) emojiPickerPanel(cx *core.Scope, opts emojiPickerOptions) core.Node {
	roomID := func() id.RoomID {
		if opts.RoomID != nil {
			return opts.RoomID()
		}
		return ""
	}
	// allInlinePacks includes packs hidden from the picker: a draft's
	// :shortcode: still resolves against them when it is sent.
	allInlinePacks := core.NewMemoFunc(cx, func() []state.CustomEmojiPack {
		if !opts.AllowCustomPacks {
			return nil
		}
		a.observeRoomList()
		a.observeService()
		return a.customEmojiPacks(roomID())
	}, equalPickerPacks)
	hiddenPacks := core.NewMemoFunc(cx, func() []config.HiddenStickerPack {
		if a.accountSnapshot == nil {
			return nil
		}
		return a.accountSnapshot.Get().HiddenStickerPacks
	}, slices.Equal)
	inlinePacks := core.NewMemoFunc(cx, func() []state.CustomEmojiPack {
		_ = hiddenPacks.Get()
		return a.visiblePickerPacks(allInlinePacks.Get())
	}, equalPickerPacks)
	inlineIndex := core.NewMemoFunc(cx, func() *matrix.EmoteIndex {
		return matrix.NewEmoteIndex(allInlinePacks.Get())
	}, nil)
	stickerPacks := core.NewMemoFunc(cx, func() []state.CustomEmojiPack {
		if !opts.AllowStickers {
			return nil
		}
		a.observeRoomList()
		a.observeService()
		_ = hiddenPacks.Get()
		return a.visiblePickerPacks(a.stickerPacks(roomID()))
	}, equalPickerPacks)

	showStickerTab := opts.AllowStickers
	showInlineTab := func() bool { return opts.AllowCustomPacks && len(inlinePacks.Get()) > 0 }
	showTabs := showStickerTab || showInlineTab()

	initialTab := "emoji"
	switch last := a.prefsStore.Get().LastPickerTab; {
	case last == "sticker" && showStickerTab, last == "inline" && showInlineTab():
		initialTab = last
	}
	searchOpen := opts.SearchOpen
	if searchOpen == nil {
		searchOpen = core.NewSignal(cx, !opts.OnDemandSearch)
	}

	p := &emojiPickerState{
		a:              a,
		opts:           opts,
		inlinePacks:    inlinePacks,
		inlineIndex:    inlineIndex,
		stickerPacks:   stickerPacks,
		recentEmoji:    a.syncedRecentEmoji(),
		activeTab:      core.NewSignal(cx, initialTab),
		searchOpen:     searchOpen,
		searchQuery:    core.NewSignal(cx, ""),
		customQuery:    core.NewSignal(cx, ""),
		stickerQuery:   core.NewSignal(cx, ""),
		skinTone:       core.NewSignal(cx, parseEmojiSkinTone(a.prefsStore.Get().EmojiSkinTone)),
		skinToneOpen:   core.NewSignal(cx, false),
		skinToneTarget: core.NewSignal[*base.Emoji](cx, nil),
		showStickerTab: showStickerTab,
		showInlineTab:  showInlineTab,
		showTabs:       showTabs,
	}

	var body core.Node
	if showTabs {
		body = core.Show{
			When: func() bool { return p.activeTab.Get() == "inline" && p.showInlineTab() },
			Then: p.customTab,
			Else: func(*core.Scope) core.Node {
				return core.Show{
					When: func() bool { return p.activeTab.Get() == "sticker" && p.showStickerTab },
					Then: p.stickerTab,
					Else: p.unicodeTab,
				}
			},
		}
	} else {
		body = p.unicodeTab(cx)
	}

	children := []core.Node{body}
	if bar := p.bottomBar(cx); bar != nil {
		children = append(children, bar...)
	}
	children = append(children, p.skinToneOverlay())

	return core.View{
		TestID: "emoji-picker-root",
		StyleFunc: func() core.Style {
			w, h := opts.Width, opts.Height
			if w <= 0 {
				w = emojiPickerDefaultW
			}
			if h <= 0 {
				h = emojiPickerDefaultH
			}
			return dockedPickerStyle(opts.Docked, core.Style{
				Direction:  core.Column,
				Position:   core.Relative,
				Width:      core.Pt(uiPt(w)),
				Height:     core.Pt(uiPt(h)),
				MaxHeight:  core.Pct(100),
				FlexShrink: core.Shrink(1),
				MinHeight:  core.Pt(0),
			})
		},
		Children: children,
	}
}

func (p *emojiPickerState) selectKey(key string) {
	if key != "" && p.opts.OnSelect != nil {
		p.opts.OnSelect(key)
	}
}

func (p *emojiPickerState) selectCustom(pack state.CustomEmojiPack, em state.CustomEmoji) {
	p.a.recordRecentInlineEmoji(pack, em)
	if p.opts.OnSelectCustom != nil {
		p.opts.OnSelectCustom(pack, em)
		return
	}
	p.selectKey(string(em.URL))
}

func (p *emojiPickerState) selectSticker(pack state.CustomEmojiPack, em state.CustomEmoji) {
	p.a.recordRecentSticker(pack, em)
	if p.opts.OnSelectSticker != nil {
		p.opts.OnSelectSticker(pack, em)
	}
}

func (p *emojiPickerState) autoFocus() bool {
	return p.opts.OnDemandSearch && p.searchOpen.GetUntracked()
}

func (p *emojiPickerState) barButtonStyle(active bool) core.Style {
	roles := p.a.roles()
	bg := core.Transparent
	if active {
		bg = roles.Active
	}
	return core.Style{
		Width:          core.Pt(uiPt(32)),
		Height:         core.Pt(uiPt(32)),
		CornerRadius:   uiPt(999),
		Background:     bg,
		AlignItems:     core.AlignCenter,
		JustifyContent: core.JustifyCenter,
		FlexShrink:     core.NoShrink,
		Cursor:         core.CursorPointer,
		Hover:          &core.Style{Background: roles.Hover},
		Active:         &core.Style{Background: roles.Active},
	}
}

func (p *emojiPickerState) emptyState(label func() string) core.Node {
	return core.View{
		Style: core.Style{
			FlexGrow:       1,
			Padding:        core.All(uiPt(24)),
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
		},
		Children: []core.Node{
			core.Text{
				ContentFunc: label,
				Style:       core.Style{FontSize: uiPt(13), Color: theme.ColorTextMuted},
			},
		},
	}
}

func (p *emojiPickerState) filterBar(query *core.Signal[string], placeholder, label func() string, onSubmit func()) core.Node {
	return core.Show{
		When: func() bool { return !p.opts.OnDemandSearch || p.searchOpen.Get() },
		Then: func(searchCx *core.Scope) core.Node {
			return p.a.adwSearchField(
				searchCx,
				query,
				label,
				placeholder,
				p.autoFocus(),
				onSubmit,
				func(value string) { query.Set(value) },
				core.Edges{Top: uiPt(6), Right: uiPt(8), Bottom: uiPt(4), Left: uiPt(8)},
			)
		},
	}
}

func (p *emojiPickerState) skinToneButton(cx *core.Scope) core.Node {
	toneLabel := func() string { return p.skinTone.Get().Label(cx) }
	return core.View{
		TestID:    "emoji-picker-skin-tone-button",
		LabelFunc: toneLabel,
		Tooltip:   p.a.tooltipFunc(toneLabel),
		Role:      core.RoleButton,
		NoFocus:   true,
		OnPress: func(core.PressEvent) {
			if p.skinToneOpen.GetUntracked() && p.skinToneTarget.GetUntracked() == nil {
				p.skinToneOpen.Set(false)
				return
			}
			p.skinToneTarget.Set(nil)
			p.skinToneOpen.Set(true)
		},
		StyleFunc: func() core.Style {
			roles := p.a.roles()
			bg := core.Transparent
			if p.skinToneOpen.Get() && p.skinToneTarget.Get() == nil {
				bg = roles.Active
			}
			return core.Style{
				Width:          core.Pt(uiPt(28)),
				Height:         core.Pt(uiPt(28)),
				CornerRadius:   uiPt(7),
				Background:     bg,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				FlexShrink:     core.NoShrink,
				Cursor:         core.CursorPointer,
				Hover:          &core.Style{Background: roles.Hover},
			}
		},
		Children: []core.Node{
			core.View{
				PointerEvents: core.PointerEventsNone,
				StyleFunc: func() core.Style {
					return core.Style{
						Width:        core.Pt(uiPt(14)),
						Height:       core.Pt(uiPt(14)),
						CornerRadius: uiPt(999),
						Background:   skinToneSwatchColor(p.skinTone.Get()),
						BorderWidth:  1,
						BorderColor:  p.a.roles().Border,
					}
				},
			},
		},
	}
}

func (p *emojiPickerState) unicodeTab(tabCx *core.Scope) core.Node {
	a := p.a
	hasRecent := len(filterRecentUnicodeEmojis(p.recentEmoji, nil)) > 0
	initialCat := parseEmojiCategory(a.prefsStore.Get().LastEmojiCategory)
	if initialCat == base.EmojiRecent && !hasRecent {
		initialCat = base.EmojiSmileys
	}
	activeCat := core.NewSignal(tabCx, initialCat)

	langs := func() []string {
		if l := a.language.Get(); l != "" {
			return []string{l}
		}
		if l := tabCx.Env().Locale(); l != "" {
			return []string{l}
		}
		return nil
	}
	itemsMemo := core.NewMemoFunc(tabCx, func() []unicodeEmojiItem {
		return buildUnicodeEmojiItems(p.recentEmoji, p.searchQuery.Get(), langs())
	}, nil)

	selectCategory, gridBody := newSectionGrid(tabCx, sectionGridSpec[base.EmojiCategory, unicodeEmojiItem]{
		TestID:      "emoji-picker-list",
		BaseTile:    uiPt(36),
		Gap:         uiPt(2),
		Cols:        8,
		ExtraCols:   4,
		Items:       itemsMemo.Get,
		Query:       p.searchQuery,
		Active:      activeCat,
		ItemKey:     func(it unicodeEmojiItem) any { return it.key },
		IsHeader:    func(it unicodeEmojiItem) bool { return it.isHeader },
		ItemSection: func(it unicodeEmojiItem) (base.EmojiCategory, bool) { return it.category, true },
		HeaderIndex: headerIndexForUnicodeCategory,
		HeaderLabel: func(rowCx *core.Scope, itemAt func() unicodeEmojiItem) string {
			return itemAt().category.Label(rowCx)
		},
		Empty: func(*core.Scope) core.Node {
			return p.emptyState(func() string { return baselocales.EmojiNoMatches(tabCx) })
		},
		RenderTile: func(_ *core.Scope, edge func() core.Points, itemAt func() (unicodeEmojiItem, bool)) core.Node {
			return p.unicodeTile(edge, func() (base.Emoji, bool) {
				it, ok := itemAt()
				return it.emoji, ok && it.emoji.Emoji != ""
			})
		},
		OnSectionSave: func(c base.EmojiCategory) {
			name := emojiCategoryName(c)
			if a.prefsStore.Get().LastEmojiCategory != name {
				a.prefsStore.Save(func(prefs *config.Preferences) { prefs.LastEmojiCategory = name })
			}
		},
	})

	submitFirstEmoji := func() {
		for _, item := range itemsMemo.GetUntracked() {
			if !item.isHeader {
				p.selectKey(item.emoji.WithSkinTone(p.skinTone.GetUntracked()).Emoji)
				return
			}
		}
		if p.opts.AllowFreeform {
			if q := strings.TrimSpace(p.searchQuery.GetUntracked()); q != "" {
				p.selectKey(q)
			}
		}
	}

	cats := base.EmojiCategories()
	if hasRecent {
		cats = append([]base.EmojiCategory{base.EmojiRecent}, cats...)
	}
	catNodes := make([]core.Node, 0, len(cats)+2)
	for _, c := range cats {
		cat := c
		catLabel := func() string { return cat.Label(tabCx) }
		catNodes = append(catNodes, core.View{
			LabelFunc: catLabel,
			Tooltip:   a.tooltipFunc(catLabel),
			TestID:    "emoji-cat-tab-" + emojiCategoryName(cat),
			Role:      core.RoleTab,
			NoFocus:   true,
			OnPress:   func(core.PressEvent) { selectCategory(cat) },
			StyleFunc: func() core.Style {
				roles := a.roles()
				selected := strings.TrimSpace(p.searchQuery.Get()) == "" && activeCat.Get() == cat
				bg := core.Transparent
				var hover *core.Style
				if selected {
					bg = roles.Selection
				} else {
					hover = &core.Style{Background: roles.Hover}
				}
				return core.Style{
					FlexGrow:       1,
					Height:         core.Pt(uiPt(28)),
					CornerRadius:   uiPt(7),
					Background:     bg,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					Cursor:         core.CursorPointer,
					Hover:          hover,
				}
			},
			Children: []core.Node{
				core.Icon{
					SVG: unicodeCategoryIcon(cat)(),
					StyleFunc: func() core.Style {
						roles := a.roles()
						col := roles.TextMuted
						if strings.TrimSpace(p.searchQuery.Get()) == "" && activeCat.Get() == cat {
							col = roles.Text
						}
						return core.Style{FontSize: uiPt(15), Color: col}
					},
				},
			},
		})
	}
	catNodes = append(catNodes,
		core.View{
			Style: core.Style{
				Width: core.Pt(1), Height: core.Pt(uiPt(16)), Margin: edgesXY(uiPt(2), 0),
				Background: theme.ColorHairline, FlexShrink: core.NoShrink,
			},
		},
		p.skinToneButton(tabCx),
	)

	categoryBar := core.View{
		Style: core.Style{
			Direction:    core.Row,
			AlignItems:   core.AlignCenter,
			Gap:          uiPt(2),
			Padding:      edgesXY(uiPt(8), uiPt(4)),
			Height:       core.Pt(uiPt(36)),
			Borders:      core.Edges{Bottom: 1},
			BorderColors: core.EdgeColors{Bottom: theme.ColorHairline},
			FlexShrink:   core.NoShrink,
		},
		Children: catNodes,
	}

	freeformBar := core.Show{
		When: func() bool {
			return p.opts.AllowFreeform && strings.TrimSpace(p.searchQuery.Get()) != ""
		},
		Then: func(barCx *core.Scope) core.Node {
			return core.View{
				Style: core.Style{
					Padding:      edgesXY(uiPt(8), uiPt(6)),
					Borders:      core.Edges{Top: 1},
					BorderColors: core.EdgeColors{Top: theme.ColorBorder},
					FlexShrink:   core.NoShrink,
				},
				Children: []core.Node{
					core.View{
						LabelFunc: func() string { return locales.PickerSendCustomReaction(barCx) },
						TestID:    "freeform-react-button",
						Role:      core.RoleButton,
						OnPress:   func(core.PressEvent) { p.selectKey(strings.TrimSpace(p.searchQuery.Get())) },
						Style: core.Style{
							Direction:    core.Row,
							AlignItems:   core.AlignCenter,
							Gap:          uiPt(8),
							Padding:      edgesXY(uiPt(10), uiPt(7)),
							CornerRadius: uiPt(7),
							Background:   theme.ColorFill,
							Cursor:       core.CursorPointer,
							Hover:        &core.Style{Background: theme.ColorFillStrong},
						},
						Children: []core.Node{
							core.Icon{SVG: lucide.Plus(), Style: core.Style{FontSize: uiPt(14), Color: theme.ColorTextSecondary, FlexShrink: core.NoShrink}},
							core.Text{
								ContentFunc: func() string { return locales.PickerReactWith(barCx, strings.TrimSpace(p.searchQuery.Get())) },
								MaxLines:    1,
								Style: core.Style{
									FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0),
									FontSize: uiPt(13), FontWeight: core.FontWeightMedium, Color: theme.ColorText,
								},
							},
						},
					},
				},
			}
		},
	}

	return core.View{
		Style: core.Style{Direction: core.Column, FlexGrow: 1, FlexBasis: core.Pt(0), MinHeight: core.Pt(0)},
		Children: []core.Node{
			p.filterBar(p.searchQuery, func() string { return baselocales.EmojiSearchPlaceholder(tabCx) }, func() string { return baselocales.EmojiSearch(tabCx) }, submitFirstEmoji),
			categoryBar,
			gridBody,
			freeformBar,
		},
	}
}

func (p *emojiPickerState) unicodeTile(edge func() core.Points, itemAt func() (base.Emoji, bool)) core.Node {
	openSkinPicker := func() {
		if em, ok := itemAt(); ok && em.HasSkinTones {
			cp := em
			p.skinToneTarget.Set(&cp)
			p.skinToneOpen.Set(true)
		}
	}
	tileLabel := func() string {
		em, ok := itemAt()
		if !ok {
			return ""
		}
		if em.Name != "" {
			return em.Name
		}
		return em.Emoji
	}
	return core.View{
		LabelFunc: tileLabel,
		Tooltip:   p.a.tooltipFunc(tileLabel),
		Role:      core.RoleButton,
		OnPress: func(core.PressEvent) {
			if em, ok := itemAt(); ok {
				p.selectKey(em.WithSkinTone(p.skinTone.GetUntracked()).Emoji)
			}
		},
		OnLongPress:   func(core.PressEvent) { openSkinPicker() },
		OnContextMenu: func(core.ContextMenuEvent) { openSkinPicker() },
		StyleFunc: func() core.Style {
			roles := p.a.roles()
			_, ok := itemAt()
			st := core.Style{
				Width:          core.Pt(edge()),
				Height:         core.Pt(edge()),
				CornerRadius:   uiPt(7),
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				Cursor:         core.CursorPointer,
				Hover:          &core.Style{Background: roles.Hover},
				Active:         &core.Style{Background: roles.Active},
			}
			if !ok {
				st.Display = core.DisplayNone
			}
			return st
		},
		Children: []core.Node{
			core.Text{
				ContentFunc: func() string {
					if em, ok := itemAt(); ok {
						return em.WithSkinTone(p.skinTone.Get()).Emoji
					}
					return ""
				},
				Style: core.Style{FontSize: uiPt(21), TextAlign: core.TextAlignCenter},
			},
		},
	}
}

type packPickerTabSpec struct {
	prefix            string
	listTestID        string
	packs             func() []state.CustomEmojiPack
	recent            func() []config.RecentCustomItem
	query             *core.Signal[string]
	savedPack         func() string
	savePack          func(string)
	filterPlaceholder func(*core.Scope) string
	filterLabel       func(*core.Scope) string
	emptyText         func(*core.Scope, bool) string
	baseTile          core.Points
	gap               core.Points
	cols              int
	extraCols         int
	showManage        bool
	onSelect          func(state.CustomEmojiPack, state.CustomEmoji)
	renderTile        func(rowCx *core.Scope, edge func() core.Points, itemAt func() (state.CustomEmojiPack, state.CustomEmoji, bool)) core.Node
}

func (p *emojiPickerState) customTab(tabCx *core.Scope) core.Node {
	a := p.a
	return p.packTab(tabCx, packPickerTabSpec{
		prefix:     "inline",
		listTestID: "custom-emoji-picker-list",
		packs:      p.inlinePacks.Get,
		recent: func() []config.RecentCustomItem {
			return availableRecentImages(p.inlinePacks.Get(), a.accountPrefs().Get().RecentInlineEmoji)
		},
		query:             p.customQuery,
		savedPack:         func() string { return a.accountPrefs().Get().LastInlinePack },
		savePack:          func(pk string) { a.accountPrefs().Save(func(ap *config.AccountPreferences) { ap.LastInlinePack = pk }) },
		filterPlaceholder: locales.PickerFilterCustomEmojis,
		filterLabel:       locales.PickerSearchCustomEmojis,
		emptyText:         func(cx *core.Scope, _ bool) string { return locales.PickerNoMatchingCustomEmojis(cx) },
		baseTile:          uiPt(40),
		gap:               uiPt(2),
		cols:              7,
		extraCols:         3,
		showManage:        true,
		onSelect:          p.selectCustom,
		renderTile:        p.customEmojiTile,
	})
}

func (p *emojiPickerState) stickerTab(tabCx *core.Scope) core.Node {
	a := p.a
	return p.packTab(tabCx, packPickerTabSpec{
		prefix:     "sticker",
		listTestID: "sticker-picker-list",
		packs:      p.stickerPacks.Get,
		recent: func() []config.RecentCustomItem {
			return availableRecentImages(p.stickerPacks.Get(), a.accountPrefs().Get().RecentStickers)
		},
		query:     p.stickerQuery,
		savedPack: func() string { return a.accountPrefs().Get().LastStickerPack },
		savePack: func(pk string) {
			a.accountPrefs().Save(func(ap *config.AccountPreferences) { ap.LastStickerPack = pk })
		},
		filterPlaceholder: locales.PickerFilterStickers,
		filterLabel:       locales.PickerSearchStickers,
		emptyText: func(cx *core.Scope, hasPacks bool) string {
			if hasPacks {
				return locales.PickerNoMatchingStickers(cx)
			}
			return locales.PickerNoStickerPacks(cx)
		},
		baseTile:   uiPt(72),
		gap:        uiPt(4),
		cols:       4,
		extraCols:  1,
		showManage: false,
		onSelect:   p.selectSticker,
		renderTile: p.stickerTile,
	})
}

func resolveInitialPack(saved string, hasRecent bool, packs []state.CustomEmojiPack) string {
	if saved == pickerRecentPackKey && hasRecent {
		return pickerRecentPackKey
	}
	if saved != "" {
		for _, pack := range packs {
			if pickerPackKey(pack) == saved {
				return saved
			}
		}
	}
	if hasRecent {
		return pickerRecentPackKey
	}
	if len(packs) > 0 {
		return pickerPackKey(packs[0])
	}
	return ""
}

func (p *emojiPickerState) packTab(tabCx *core.Scope, spec packPickerTabSpec) core.Node {
	hasRecent := func() bool { return len(spec.recent()) > 0 }
	initialPack := resolveInitialPack(spec.savedPack(), hasRecent(), spec.packs())
	activePack := core.NewSignal(tabCx, initialPack)

	sections := core.NewMemoFunc(tabCx, func() []pickerPackSection {
		return pickerGridSections(spec.packs(), spec.recent(), spec.query.Get(), true)
	}, equalPickerRows)
	itemsMemo := core.NewMemoFunc(tabCx, func() []pickerGridItem {
		return buildPickerGridItems(sections.Get())
	}, nil)

	selectPack, gridBody := newSectionGrid(tabCx, sectionGridSpec[string, pickerGridItem]{
		TestID:      spec.listTestID,
		BaseTile:    spec.baseTile,
		Gap:         spec.gap,
		Cols:        spec.cols,
		ExtraCols:   spec.extraCols,
		Items:       itemsMemo.Get,
		Query:       spec.query,
		Active:      activePack,
		ItemKey:     func(it pickerGridItem) any { return it.key },
		IsHeader:    func(it pickerGridItem) bool { return it.isHeader },
		ItemSection: func(it pickerGridItem) (string, bool) { return it.packKey, it.packKey != "" },
		HeaderIndex: headerIndexForPack,
		HeaderLabel: func(rowCx *core.Scope, itemAt func() pickerGridItem) string {
			item := itemAt()
			if item.packKey == pickerRecentPackKey {
				return locales.PickerRecent(rowCx)
			}
			if !item.isHeader || item.pack == nil {
				return ""
			}
			return item.pack.Name
		},
		Empty: func(emptyCx *core.Scope) core.Node {
			return p.emptyState(func() string {
				return spec.emptyText(emptyCx, len(spec.packs()) > 0 || hasRecent())
			})
		},
		RenderTile: func(rowCx *core.Scope, edge func() core.Points, itemAt func() (pickerGridItem, bool)) core.Node {
			return spec.renderTile(rowCx, edge, func() (state.CustomEmojiPack, state.CustomEmoji, bool) {
				item, ok := itemAt()
				if !ok || item.emoji == nil || item.pack == nil {
					return state.CustomEmojiPack{}, state.CustomEmoji{}, false
				}
				return *item.pack, *item.emoji, true
			})
		},
		OnSectionSave: func(pk string) {
			if pk != "" && spec.savedPack() != pk {
				spec.savePack(pk)
			}
		},
	})

	submitFirst := func() {
		for _, item := range itemsMemo.GetUntracked() {
			if !item.isHeader && item.pack != nil && item.emoji != nil {
				spec.onSelect(*item.pack, *item.emoji)
				return
			}
		}
	}

	return core.View{
		Style: core.Style{Direction: core.Column, FlexGrow: 1, FlexBasis: core.Pt(0), MinHeight: core.Pt(0)},
		Children: []core.Node{
			p.filterBar(spec.query, func() string { return spec.filterPlaceholder(tabCx) }, func() string { return spec.filterLabel(tabCx) }, submitFirst),
			p.packTabBar(tabCx, spec.prefix, hasRecent, spec.packs, activePack, spec.query, selectPack, spec.showManage),
			gridBody,
		},
	}
}

func (p *emojiPickerState) packTabBar(
	barCx *core.Scope,
	prefix string,
	hasRecent func() bool,
	packs func() []state.CustomEmojiPack,
	activePack *core.Signal[string],
	query *core.Signal[string],
	onSelect func(packKey string),
	showManage bool,
) core.Node {
	a := p.a
	makeTab := func(key, name func() string, testID string, child core.Node) core.Node {
		return core.View{
			LabelFunc: name,
			Tooltip:   a.tooltipFunc(name),
			TestID:    testID,
			Role:      core.RoleTab,
			NoFocus:   true,
			OnPress:   func(core.PressEvent) { onSelect(key()) },
			StyleFunc: func() core.Style {
				roles := a.roles()
				selected := strings.TrimSpace(query.Get()) == "" && activePack.Get() == key()
				bg := core.Transparent
				var hover *core.Style
				if selected {
					bg = roles.Selection
				} else {
					hover = &core.Style{Background: roles.Hover}
				}
				return core.Style{
					Width:          core.Pt(uiPt(32)),
					Height:         core.Pt(uiPt(32)),
					CornerRadius:   uiPt(7),
					Background:     bg,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					FlexShrink:     core.NoShrink,
					Cursor:         core.CursorPointer,
					Hover:          hover,
				}
			},
			Children: []core.Node{child},
		}
	}

	barChildren := []core.Node{
		core.Scroll{
			Horizontal:    true,
			HideIndicator: true,
			NoShrink:      true,
			TestID:        prefix + "-pack-tabs",
			Style: core.Style{
				FlexGrow:   1,
				FlexBasis:  core.Pt(0),
				MinWidth:   core.Pt(0),
				Height:     core.Pt(uiPt(38)),
				FlexShrink: core.NoShrink,
			},
			Children: []core.Node{
				core.View{
					Style: core.Style{
						Direction:  core.Row,
						AlignItems: core.AlignCenter,
						Gap:        uiPt(4),
						Padding:    edgesXY(uiPt(8), uiPt(3)),
						FlexShrink: core.NoShrink,
					},
					Children: []core.Node{
						core.Show{
							When: hasRecent,
							Then: func(cx *core.Scope) core.Node {
								return makeTab(
									func() string { return pickerRecentPackKey },
									func() string { return locales.PickerRecent(cx) },
									prefix+"-pack-tab-recent",
									core.Icon{
										SVG: lucide.Clock(),
										StyleFunc: func() core.Style {
											roles := a.roles()
											c := roles.TextMuted
											if strings.TrimSpace(query.Get()) == "" && activePack.Get() == pickerRecentPackKey {
												c = roles.Text
											}
											return core.Style{FontSize: uiPt(16), Color: c}
										},
									},
								)
							},
						},
						core.Each(packs, pickerPackKey, func(cx *core.Scope, pack func() state.CustomEmojiPack, _ func() int) core.Node {
							pk := pickerPackKey(pack())
							icon := a.trackMedia(cx, func() media.Ref {
								return media.Ref{MXC: pickerPackIconURL(pack()), Use: media.Inline, Size: customEmojiThumbMaxEdge}
							}, nil)
							return makeTab(
								func() string { return pickerPackKey(pack()) },
								func() string {
									if name := pack().Name; name != "" {
										return name
									}
									return locales.PickerPackFallback(cx)
								},
								prefix+"-pack-tab-"+pk,
								icon.View(mediaViewSpec{
									Fit:    core.Contain,
									Style:  core.Style{Width: core.Pt(uiPt(24)), Height: core.Pt(uiPt(24))},
									Failed: a.mediaFailedIcon(uiPt(16)),
									Placeholder: func(*core.Scope) core.Node {
										return core.Icon{SVG: lucide.Image(), Style: core.Style{FontSize: uiPt(16), Color: theme.ColorTextMuted}}
									},
								}),
							)
						}),
					},
				},
			},
		},
	}
	if showManage {
		barChildren = append(barChildren, core.View{
			Style: core.Style{Padding: core.Edges{Right: uiPt(6)}, FlexShrink: core.NoShrink},
			Children: []core.Node{
				a.adwIconButtonFunc(barCx, lucide.Settings, func() string { return locales.ImagePackManage(barCx) }, nil, func() {
					if p.opts.OnCancel != nil {
						p.opts.OnCancel()
					}
					a.openSettingsTab("stickers")
				}),
			},
		})
	}
	return core.View{
		Style: core.Style{
			Direction:    core.Row,
			AlignItems:   core.AlignCenter,
			Borders:      core.Edges{Bottom: 1},
			BorderColors: core.EdgeColors{Bottom: theme.ColorHairline},
			FlexShrink:   core.NoShrink,
		},
		Children: barChildren,
	}
}

func (p *emojiPickerState) customEmojiTile(tileCx *core.Scope, edge func() core.Points, itemAt func() (state.CustomEmojiPack, state.CustomEmoji, bool)) core.Node {
	a := p.a
	emoji := a.trackMedia(tileCx, func() media.Ref {
		_, em, ok := itemAt()
		if !ok {
			return media.Ref{}
		}
		return media.Ref{MXC: em.URL, MIME: em.MIME, Use: media.Emoji, Size: customEmojiThumbMaxEdge}
	}, nil)
	tileLabel := func() string {
		pack, em, ok := itemAt()
		if !ok {
			return ""
		}
		if p.opts.OnSelectCustom != nil {
			if token := p.inlineIndex.Get().TokenFor(pack, em); token != "" {
				return ":" + token + ":"
			}
		}
		return ":" + em.Shortcode + ":"
	}
	return core.View{
		LabelFunc: tileLabel,
		Tooltip:   a.tooltipFunc(tileLabel),
		Role:      core.RoleButton,
		OnPress: func(core.PressEvent) {
			if pack, em, ok := itemAt(); ok {
				p.selectCustom(pack, em)
			}
		},
		StyleFunc: func() core.Style {
			roles := a.roles()
			_, _, ok := itemAt()
			st := core.Style{
				Width:          core.Pt(edge()),
				Height:         core.Pt(edge()),
				CornerRadius:   uiPt(7),
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				Cursor:         core.CursorPointer,
				Hover:          &core.Style{Background: roles.Hover},
			}
			if !ok {
				st.Display = core.DisplayNone
			}
			return st
		},
		Children: []core.Node{
			emoji.View(mediaViewSpec{
				Fit:    core.Contain,
				Style:  core.Style{Width: core.Pct(70), Height: core.Pct(70)},
				Failed: a.mediaFailedIcon(uiPt(16)),
				Placeholder: func(*core.Scope) core.Node {
					return core.Icon{SVG: lucide.Image(), Style: core.Style{FontSize: uiPt(16), Color: theme.ColorTextMuted}}
				},
			}),
		},
	}
}

func (p *emojiPickerState) stickerTile(tileCx *core.Scope, edge func() core.Points, itemAt func() (state.CustomEmojiPack, state.CustomEmoji, bool)) core.Node {
	a := p.a
	sticker := a.trackMedia(tileCx, func() media.Ref {
		_, em, ok := itemAt()
		if !ok {
			return media.Ref{}
		}
		return media.Ref{MXC: em.URL, MIME: em.MIME, Use: media.Emoji, Size: stickerThumbMaxEdge}
	}, nil)
	tipFn := func() string {
		_, em, ok := itemAt()
		if !ok {
			return ""
		}
		if em.Body != "" {
			return em.Body
		}
		return em.Shortcode
	}
	return core.View{
		LabelFunc: func() string {
			if t := tipFn(); t != "" {
				return locales.PickerStickerLabel(tileCx, t)
			}
			return ""
		},
		Tooltip: a.tooltipFunc(tipFn),
		Role:    core.RoleButton,
		OnPress: func(core.PressEvent) {
			if pack, em, ok := itemAt(); ok {
				p.selectSticker(pack, em)
			}
		},
		StyleFunc: func() core.Style {
			roles := a.roles()
			_, _, ok := itemAt()
			st := core.Style{
				Width:          core.Pt(edge()),
				Height:         core.Pt(edge()),
				CornerRadius:   uiPt(9),
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				Cursor:         core.CursorPointer,
				Hover:          &core.Style{Background: roles.Hover},
			}
			if !ok {
				st.Display = core.DisplayNone
			}
			return st
		},
		// The placeholder stays mounted beside the picture, so a cell the
		// list reuses for another sticker builds nothing while it loads.
		Children: []core.Node{
			sticker.View(mediaViewSpec{
				Fit:   core.Contain,
				Style: core.Style{Width: core.Pct(stickerImagePct), Height: core.Pct(stickerImagePct)},
			}),
			core.Icon{
				SVGFunc: func() *core.SVG {
					if sticker.Failed() {
						return lucide.ImageOff()
					}
					return lucide.Image()
				},
				LabelFunc: func() string {
					if sticker.Failed() {
						return locales.ModalImageFailed(tileCx)
					}
					return ""
				},
				StyleFunc: func() core.Style {
					st := core.Style{FontSize: uiPt(22), Color: a.roles().TextFaint}
					if sticker.Shown() {
						st.Display = core.DisplayNone
					}
					return st
				},
			},
		},
	}
}

func (p *emojiPickerState) skinToneOverlay() core.Node {
	a := p.a
	return core.Show{
		When: p.skinToneOpen.Get,
		Then: func(toneCx *core.Scope) core.Node {
			toneButtons := make([]core.Node, 0, len(base.EmojiSkinTones()))
			for _, t := range base.EmojiSkinTones() {
				tone := t
				toneButtons = append(toneButtons, core.View{
					TestID:    "emoji-skin-tone-" + tone.Label(toneCx),
					LabelFunc: func() string { return tone.Label(toneCx) },
					Role:      core.RoleRadio,
					NoFocus:   true,
					OnPress: func(core.PressEvent) {
						target := p.skinToneTarget.GetUntracked()
						p.skinTone.Set(tone)
						if a.prefsStore.Get().EmojiSkinTone != int(tone) {
							a.prefsStore.Save(func(prefs *config.Preferences) { prefs.EmojiSkinTone = int(tone) })
						}
						p.skinToneOpen.Set(false)
						p.skinToneTarget.Set(nil)
						if target != nil {
							p.selectKey(target.WithSkinTone(tone).Emoji)
						}
					},
					StyleFunc: func() core.Style {
						roles := a.roles()
						bg := core.Transparent
						var hover *core.Style
						if p.skinTone.Get() == tone {
							bg = roles.Selection
						} else {
							hover = &core.Style{Background: roles.Hover}
						}
						return core.Style{
							Width:          core.Pt(uiPt(36)),
							Height:         core.Pt(uiPt(36)),
							CornerRadius:   uiPt(999),
							Background:     bg,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
							Cursor:         core.CursorPointer,
							Hover:          hover,
							Active:         &core.Style{Background: roles.Active},
						}
					},
					Children: []core.Node{
						core.Show{
							When: func() bool { return p.skinToneTarget.Get() != nil },
							Then: func(*core.Scope) core.Node {
								return core.Text{
									ContentFunc: func() string {
										if target := p.skinToneTarget.Get(); target != nil {
											return target.WithSkinTone(tone).Emoji
										}
										return ""
									},
									Style: core.Style{FontSize: uiPt(21), TextAlign: core.TextAlignCenter},
								}
							},
							Else: func(*core.Scope) core.Node {
								return core.View{
									StyleFunc: func() core.Style {
										return core.Style{
											Width:        core.Pt(uiPt(18)),
											Height:       core.Pt(uiPt(18)),
											CornerRadius: uiPt(999),
											Background:   skinToneSwatchColor(tone),
											BorderWidth:  1,
											BorderColor:  a.roles().Border,
										}
									},
								}
							},
						},
					},
				})
			}
			return core.View{
				TestID: "emoji-skin-tone-popover",
				OnPress: func(core.PressEvent) {
					p.skinToneOpen.Set(false)
					p.skinToneTarget.Set(nil)
				},
				StyleFunc: func() core.Style {
					align := core.AlignEnd
					pad := core.Edges{Top: uiPt(40), Right: uiPt(8), Left: uiPt(8)}
					if p.skinToneTarget.Get() != nil {
						align = core.AlignCenter
						pad = core.Edges{Top: uiPt(44), Left: uiPt(12), Right: uiPt(12)}
					}
					return core.Style{
						Position:       core.Absolute,
						Top:            core.Pt(0),
						Right:          core.Pt(0),
						Bottom:         core.Pt(0),
						Left:           core.Pt(0),
						ZIndex:         30,
						AlignItems:     align,
						JustifyContent: core.JustifyStart,
						Padding:        pad,
					}
				},
				Children: []core.Node{
					core.View{
						OnPress: func(core.PressEvent) {},
						Style: core.Style{
							Direction:    core.Row,
							AlignItems:   core.AlignCenter,
							Gap:          uiPt(4),
							Padding:      core.All(uiPt(5)),
							CornerRadius: uiPt(999),
							Background:   theme.ColorPopover,
							BorderWidth:  1,
							BorderColor:  theme.ColorBorder,
							Shadows:      []core.BoxShadow{{Offset: core.Point{Y: uiPt(4)}, Blur: uiPt(14), Color: theme.ColorShadow}},
						},
						Children: toneButtons,
					},
				},
			}
		},
	}
}

func (p *emojiPickerState) bottomBar(cx *core.Scope) []core.Node {
	a, opts := p.a, p.opts
	if !p.showTabs && !opts.OnDemandSearch && opts.OnBackspace == nil {
		return nil
	}

	tabButton := func(idStr string, label func() string) core.Node {
		return core.View{
			LabelFunc: label,
			TestID:    "emoji-picker-tab-" + idStr,
			Role:      core.RoleTab,
			NoFocus:   true,
			OnPress: func(core.PressEvent) {
				p.skinToneOpen.Set(false)
				p.skinToneTarget.Set(nil)
				p.activeTab.Set(idStr)
				if a.prefsStore.Get().LastPickerTab != idStr {
					a.prefsStore.Save(func(prefs *config.Preferences) { prefs.LastPickerTab = idStr })
				}
			},
			StyleFunc: func() core.Style {
				roles := a.roles()
				bg := core.Transparent
				var hover *core.Style
				if p.activeTab.Get() == idStr {
					bg = roles.Selection
				} else {
					hover = &core.Style{Background: roles.Hover}
				}
				return core.Style{
					Height:         core.Pt(uiPt(28)),
					Padding:        edgesXY(uiPt(11), 0),
					CornerRadius:   uiPt(8),
					Background:     bg,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					Cursor:         core.CursorPointer,
					Hover:          hover,
				}
			},
			Children: []core.Node{
				core.Text{
					ContentFunc: label,
					StyleFunc: func() core.Style {
						roles := a.roles()
						c, w := roles.TextSecondary, core.FontWeightMedium
						if p.activeTab.Get() == idStr {
							c, w = roles.Text, core.FontWeightSemibold
						}
						return core.Style{FontSize: uiPt(12.5), FontWeight: w, Color: c}
					},
				},
			},
		}
	}

	var leftSlot core.Node
	if opts.OnDemandSearch {
		leftSlot = core.View{
			TestID:    "emoji-picker-search-button",
			LabelFunc: func() string { return baselocales.EmojiSearch(cx) },
			Role:      core.RoleButton,
			NoFocus:   true,
			OnPress: func(core.PressEvent) {
				next := !p.searchOpen.GetUntracked()
				if !next {
					p.searchQuery.Set("")
					p.customQuery.Set("")
					p.stickerQuery.Set("")
					cx.DismissKeyboard()
				}
				p.searchOpen.Set(next)
			},
			StyleFunc: func() core.Style { return p.barButtonStyle(p.searchOpen.Get()) },
			Children: []core.Node{
				core.Icon{
					SVG: lucide.Search(),
					StyleFunc: func() core.Style {
						roles := a.roles()
						c := roles.TextSecondary
						if p.searchOpen.Get() {
							c = roles.Text
						}
						return core.Style{FontSize: uiPt(16), Color: c}
					},
				},
			},
		}
	} else {
		leftSlot = core.View{Style: core.Style{Width: core.Pt(uiPt(32)), FlexShrink: core.NoShrink}}
	}

	var centerTabs []core.Node
	if p.showTabs {
		centerTabs = append(centerTabs, tabButton("emoji", func() string { return locales.PickerTabEmoji(cx) }))
		if p.showStickerTab {
			centerTabs = append(centerTabs, tabButton("sticker", func() string { return locales.PickerTabSticker(cx) }))
		}
		centerTabs = append(centerTabs, core.Show{When: p.showInlineTab, Then: func(cx *core.Scope) core.Node {
			return tabButton("inline", func() string { return locales.PickerTabInline(cx) })
		}})
	}

	rightSlot := core.Show{
		When: func() bool { return p.activeTab.Get() == "sticker" && p.showStickerTab },
		Then: func(btnCx *core.Scope) core.Node {
			return a.adwIconButtonFunc(btnCx, lucide.Settings, func() string { return locales.ImagePackManage(btnCx) }, nil, func() {
				if opts.OnCancel != nil {
					opts.OnCancel()
				}
				a.openSettingsTab("stickers")
			})
		},
		Else: func(btnCx *core.Scope) core.Node {
			if opts.OnBackspace == nil {
				return core.View{Style: core.Style{Width: core.Pt(uiPt(32)), FlexShrink: core.NoShrink}}
			}
			return core.View{
				TestID:    "emoji-picker-backspace-button",
				LabelFunc: func() string { return locales.InputMenuDelete(btnCx) },
				Role:      core.RoleButton,
				NoFocus:   true,
				OnPress:   func(core.PressEvent) { opts.OnBackspace() },
				StyleFunc: func() core.Style { return p.barButtonStyle(false) },
				Children: []core.Node{
					core.Icon{SVG: lucide.Delete(), Style: core.Style{FontSize: uiPt(16), Color: theme.ColorTextSecondary}},
				},
			}
		},
	}

	nodes := []core.Node{
		core.View{
			TestID: "emoji-picker-bottom-bar",
			StyleFunc: func() core.Style {
				roles := a.roles()
				var bottomSafe core.Points
				if opts.BottomBarSafeInset != nil {
					bottomSafe = opts.BottomBarSafeInset()
				}
				st := core.Style{
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					Height:         core.Pt(uiPt(40) + bottomSafe),
					Padding:        core.Edges{Left: uiPt(8), Top: uiPt(4), Right: uiPt(8), Bottom: uiPt(4) + bottomSafe},
					Background:     roles.View,
					Borders:        core.Edges{Top: 1},
					BorderColors:   core.EdgeColors{Top: roles.Hairline},
					FlexShrink:     core.NoShrink,
				}
				if opts.BottomBarY != nil {
					if y := opts.BottomBarY(); y != nil {
						st.Animated = &core.AnimatedStyle{TranslateY: y}
					}
				}
				return st
			},
			Children: []core.Node{
				leftSlot,
				core.View{
					Style: core.Style{
						Direction:      core.Row,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
						Gap:            uiPt(4),
						FlexGrow:       1,
					},
					Children: centerTabs,
				},
				rightSlot,
			},
		},
	}
	if opts.BottomBarY != nil && opts.BottomBarSkirtHeight > 0 {
		nodes = append(nodes, core.View{
			PointerEvents: core.PointerEventsNone,
			StyleFunc: func() core.Style {
				y := opts.BottomBarY()
				if y == nil {
					return core.Style{Display: core.DisplayNone}
				}
				return core.Style{
					Position:   core.Absolute,
					Left:       core.Pt(0),
					Right:      core.Pt(0),
					Top:        core.Pct(100),
					Height:     core.Pt(opts.BottomBarSkirtHeight),
					Background: a.roles().View,
					Animated:   &core.AnimatedStyle{TranslateY: y},
				}
			},
		})
	}
	return nodes
}

// dockedPickerStyle lets a picker container fill the right sidebar or mobile
// panel instead of keeping its popover size.
func dockedPickerStyle(docked bool, st core.Style) core.Style {
	if !docked {
		return st
	}
	st.Width = core.Pct(100)
	st.Height = core.Style{}.Height
	st.FlexGrow = 1
	st.FlexBasis = core.Pt(0)
	st.MinHeight = core.Pt(0)
	return st
}
