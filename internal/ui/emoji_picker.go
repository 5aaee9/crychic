// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"strings"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/matrix/media"
	"crychic/internal/state"

	"github.com/nsgo-dev/nsgo/base"
	baselocales "github.com/nsgo-dev/nsgo/base/locales"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/id"
)

const (
	emojiPickerDefaultW core.Points = 368
	emojiPickerDefaultH core.Points = 460
)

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
		_ = a.rev.Get()
		if !opts.AllowCustomPacks {
			return nil
		}
		return a.customEmojiPacks(roomID())
	}, equalPickerPacks)
	inlinePacks := core.NewMemoFunc(cx, func() []state.CustomEmojiPack {
		return a.visiblePickerPacks(allInlinePacks.Get())
	}, equalPickerPacks)
	inlineIndex := core.NewMemoFunc(cx, func() *matrix.EmoteIndex {
		return matrix.NewEmoteIndex(allInlinePacks.Get())
	}, nil)
	stickerPacks := core.NewMemoFunc(cx, func() []state.CustomEmojiPack {
		_ = a.rev.Get()
		if !opts.AllowStickers {
			return nil
		}
		return a.visiblePickerPacks(a.stickerPacks(roomID()))
	}, equalPickerPacks)
	showStickerTab := opts.AllowStickers
	showInlineTab := func() bool { return opts.AllowCustomPacks && len(inlinePacks.Get()) > 0 }
	showTabs := showStickerTab || showInlineTab()

	recentEmoji := a.syncedRecentEmoji()
	initialTab := "emoji"
	switch last := a.prefsStore.Get().LastPickerTab; {
	case last == "sticker" && showStickerTab, last == "inline" && showInlineTab():
		initialTab = last
	}
	activeTab := core.NewSignal(cx, initialTab) // "emoji", "sticker", or "inline"
	// A search field takes focus when opened to type in, when the mobile search
	// button is pressed, or once a tab is pressed — never on hover.
	tabPressed := false
	searchOpen := opts.SearchOpen
	if searchOpen == nil {
		searchOpen = core.NewSignal(cx, !opts.OnDemandSearch)
	}
	autoFocus := func() bool {
		if opts.OnDemandSearch {
			return searchOpen.GetUntracked()
		}
		return tabPressed || (!opts.Docked && !opts.NoAutoFocus)
	}
	searchQuery := core.NewSignal(cx, "")
	customQuery := core.NewSignal(cx, "")
	stickerQuery := core.NewSignal(cx, "")

	adaptiveGrid := func() bool { return true }

	skinTone := core.NewSignal(cx, parseEmojiSkinTone(a.prefsStore.Get().EmojiSkinTone))
	skinToneOpen := core.NewSignal(cx, false)
	skinToneTarget := core.NewSignal[*base.Emoji](cx, nil)

	skinToneButton := func(btnCx *core.Scope) core.Node {
		toneLabel := func() string { return skinTone.Get().Label(btnCx) }
		return core.View{
			TestID:    "emoji-picker-skin-tone-button",
			LabelFunc: toneLabel,
			Tooltip:   a.tooltipFunc(toneLabel),
			Role:      core.RoleButton,
			NoFocus:   true,
			OnPress: func(core.PressEvent) {
				if skinToneOpen.GetUntracked() && skinToneTarget.GetUntracked() == nil {
					skinToneOpen.Set(false)
					return
				}
				skinToneTarget.Set(nil)
				skinToneOpen.Set(true)
			},
			StyleFunc: func() core.Style {
				p := a.roles()
				bg := core.Transparent
				if skinToneOpen.Get() && skinToneTarget.Get() == nil {
					bg = p.Active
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
					Hover:          &core.Style{Background: p.Hover},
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
							Background:   skinToneSwatchColor(skinTone.Get()),
							BorderWidth:  1,
							BorderColor:  a.roles().Border,
						}
					},
				},
			},
		}
	}

	selectKey := func(key string) {
		if key != "" && opts.OnSelect != nil {
			opts.OnSelect(key)
		}
	}

	pickerEmptyState := func(label func() string) core.Node {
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
					StyleFunc: func() core.Style {
						return core.Style{FontSize: uiPt(13), Color: a.roles().TextMuted}
					},
				},
			},
		}
	}

	pickerSectionHeader := func(r core.ListRow, label func() string) core.Node {
		return core.View{
			StyleFunc: func() core.Style {
				topPad := uiPt(core.Points(8))
				if r.Index() == 0 {
					topPad = uiPt(6)
				}
				return core.Style{Padding: core.Edges{Left: uiPt(12), Right: uiPt(12), Top: topPad, Bottom: uiPt(4)}}
			},
			Children: []core.Node{
				core.Text{
					ContentFunc: label,
					MaxLines:    1,
					StyleFunc: func() core.Style {
						return core.Style{
							FontSize:   uiPt(11.5),
							FontWeight: core.FontWeightSemibold,
							Color:      a.roles().TextMuted,
						}
					},
				},
			},
		}
	}

	pickerBarButtonStyle := func(active bool) core.Style {
		p := a.roles()
		bg := core.Transparent
		if active {
			bg = p.Active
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
			Hover:          &core.Style{Background: p.Hover},
			Active:         &core.Style{Background: p.Active},
		}
	}

	pickerFilterBar := func(barCx *core.Scope, query *core.Signal[string], placeholder, label func() string, onSubmit func()) core.Node {
		return core.Show{
			When: func() bool { return !opts.OnDemandSearch || searchOpen.Get() },
			Then: func(searchCx *core.Scope) core.Node {
				return a.adwSearchField(
					searchCx,
					query,
					label,
					placeholder,
					autoFocus(),
					onSubmit,
					func(value string) { query.Set(value) },
					core.Edges{Top: uiPt(6), Right: uiPt(8), Bottom: uiPt(4), Left: uiPt(8)},
				)
			},
		}
	}

	// Unicode Emoji Tab (owned by Crychic using nsgo/base emoji data)
	emojiTab := func(tabCx *core.Scope) core.Node {
		hasRecent := len(filterRecentUnicodeEmojis(recentEmoji, nil)) > 0
		initialCat := parseEmojiCategory(a.prefsStore.Get().LastEmojiCategory)
		if initialCat == base.EmojiRecent && !hasRecent {
			initialCat = base.EmojiSmileys
		}
		activeCat := core.NewSignal(tabCx, initialCat)
		listRef := new(core.Ref)
		appliedInitial := false
		pinnedCat := initialCat
		hasPinnedCat := true
		pinnedCatSeen := false
		gridWidth := core.NewSignal(tabCx, core.Points(0))
		grid := core.NewMemoFunc(tabCx, func() pickerGrid {
			return pickerGridFor(adaptiveGrid(), gridWidth.Get(), uiPt(36), uiPt(2), 8, 4)
		}, func(a, b pickerGrid) bool { return a == b })
		tileEdge := func() core.Points { return grid.Get().tile }

		langs := func() []string {
			if l := a.language.Get(); l != "" {
				return []string{l}
			}
			if l := tabCx.Env().Locale(); l != "" {
				return []string{l}
			}
			return nil
		}

		rowsMemo := core.NewMemoFunc(tabCx, func() []unicodeEmojiRow {
			return buildUnicodeEmojiRows(recentEmoji, searchQuery.Get(), langs(), grid.Get().cols)
		}, equalUnicodeEmojiRows)

		saveEmojiCat := func(c base.EmojiCategory) {
			name := emojiCategoryName(c)
			if a.prefsStore.Get().LastEmojiCategory != name {
				a.prefsStore.Save(func(p *config.Preferences) {
					p.LastEmojiCategory = name
				})
			}
		}

		selectCategory := func(cat base.EmojiCategory) {
			if searchQuery.GetUntracked() != "" {
				searchQuery.Set("")
			}
			pinnedCat = cat
			hasPinnedCat = true
			pinnedCatSeen = false
			activeCat.Set(cat)
			saveEmojiCat(cat)
			rows := rowsMemo.GetUntracked()
			if idx := headerIndexForUnicodeCategory(rows, cat); idx >= 0 {
				if idx == 0 {
					pinnedCatSeen = true
				}
				listRef.ScrollToIndexAt(idx, 0, 0, false)
			}
		}

		submitFirstEmoji := func() {
			for _, row := range rowsMemo.GetUntracked() {
				if !row.isHeader && len(row.items) > 0 {
					em := row.items[0].WithSkinTone(skinTone.GetUntracked())
					selectKey(em.Emoji)
					return
				}
			}
			if opts.AllowFreeform {
				if q := strings.TrimSpace(searchQuery.GetUntracked()); q != "" {
					selectKey(q)
				}
			}
		}

		cats := base.EmojiCategories()
		if hasRecent {
			cats = append([]base.EmojiCategory{base.EmojiRecent}, cats...)
		}
		catNodes := make([]core.Node, 0, len(cats))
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
					p := a.roles()
					selected := strings.TrimSpace(searchQuery.Get()) == "" && activeCat.Get() == cat
					bg := core.Transparent
					var hover *core.Style
					if selected {
						bg = p.Selection
					} else {
						hover = &core.Style{Background: p.Hover}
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
							p := a.roles()
							col := p.TextMuted
							if strings.TrimSpace(searchQuery.Get()) == "" && activeCat.Get() == cat {
								col = p.Text
							}
							return core.Style{FontSize: uiPt(15), Color: col}
						},
					},
				},
			})
		}

		catNodes = append(catNodes,
			core.View{
				StyleFunc: func() core.Style {
					return core.Style{
						Width:      core.Pt(1),
						Height:     core.Pt(uiPt(16)),
						Margin:     edgesXY(uiPt(2), 0),
						Background: a.roles().Hairline,
						FlexShrink: core.NoShrink,
					}
				},
			},
			skinToneButton(tabCx),
		)

		categoryBar := core.View{
			StyleFunc: func() core.Style {
				p := a.roles()
				return core.Style{
					Direction:    core.Row,
					AlignItems:   core.AlignCenter,
					Gap:          uiPt(2),
					Padding:      edgesXY(uiPt(8), uiPt(4)),
					Height:       core.Pt(uiPt(36)),
					Borders:      core.Edges{Bottom: 1},
					BorderColors: core.EdgeColors{Bottom: p.Hairline},
					FlexShrink:   core.NoShrink,
				}
			},
			Children: catNodes,
		}

		unicodeTile := func(edge func() core.Points, itemAt func() (base.Emoji, bool)) core.Node {
			openSkinPicker := func() {
				em, ok := itemAt()
				if ok && em.HasSkinTones {
					cp := em
					skinToneTarget.Set(&cp)
					skinToneOpen.Set(true)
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
				Tooltip:   a.tooltipFunc(tileLabel),
				Role:      core.RoleButton,
				OnPress: func(core.PressEvent) {
					em, ok := itemAt()
					if !ok {
						return
					}
					selectKey(em.WithSkinTone(skinTone.GetUntracked()).Emoji)
				},
				OnLongPress: func(core.PressEvent) {
					openSkinPicker()
				},
				OnContextMenu: func(core.ContextMenuEvent) {
					openSkinPicker()
				},
				StyleFunc: func() core.Style {
					p := a.roles()
					_, ok := itemAt()
					st := core.Style{
						Width:          core.Pt(edge()),
						Height:         core.Pt(edge()),
						CornerRadius:   uiPt(7),
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
						Cursor:         core.CursorPointer,
						Hover:          &core.Style{Background: p.Hover},
						Active:         &core.Style{Background: p.Active},
					}
					if !ok {
						st.Display = core.DisplayNone
					}
					return st
				},
				Children: []core.Node{
					core.Text{
						ContentFunc: func() string {
							em, ok := itemAt()
							if !ok {
								return ""
							}
							return em.WithSkinTone(skinTone.Get()).Emoji
						},
						StyleFunc: func() core.Style {
							return core.Style{
								FontSize:  uiPt(21),
								TextAlign: core.TextAlignCenter,
							}
						},
					},
				},
			}
		}

		return core.View{
			OnLayout: func(b core.Bounds) {
				if w := b.Size.Width; w != gridWidth.GetUntracked() {
					gridWidth.Set(w)
				}
			},
			Style: core.Style{
				Direction: core.Column,
				FlexGrow:  1,
				FlexBasis: core.Pt(0),
				MinHeight: core.Pt(0),
			},
			Children: []core.Node{
				pickerFilterBar(tabCx, searchQuery, func() string { return baselocales.EmojiSearchPlaceholder(tabCx) }, func() string { return baselocales.EmojiSearch(tabCx) }, submitFirstEmoji),
				categoryBar,
				core.Show{
					When: func() bool { return len(rowsMemo.Get()) == 0 },
					Then: func(*core.Scope) core.Node {
						return pickerEmptyState(func() string { return baselocales.EmojiNoMatches(tabCx) })
					},
					Else: func(*core.Scope) core.Node {
						return core.List{
							Ref:              listRef,
							TestID:           "emoji-picker-list",
							EstimatedSize:    uiPt(38),
							RetainNearbyRows: true,
							Count:            func() int { return len(rowsMemo.Get()) },
							Key: func(i int) any {
								rows := rowsMemo.GetUntracked()
								if i >= 0 && i < len(rows) {
									return rows[i].key
								}
								return i
							},
							RowType: func(i int) any {
								rows := rowsMemo.GetUntracked()
								if i >= 0 && i < len(rows) && rows[i].isHeader {
									return "header"
								}
								return grid.GetUntracked().cols
							},
							OnLayout: func(b core.Bounds) {
								if appliedInitial || b.Size.Width <= 0 {
									return
								}
								appliedInitial = true
								if idx := headerIndexForUnicodeCategory(rowsMemo.GetUntracked(), initialCat); idx > 0 {
									listRef.ScrollToIndexAt(idx, 0, 0, false)
								} else {
									pinnedCatSeen = true
								}
							},
							OnViewableItemsChange: func(vi core.ViewableItems) {
								if strings.TrimSpace(searchQuery.GetUntracked()) != "" || len(vi.Viewable) == 0 {
									return
								}
								rows := rowsMemo.GetUntracked()
								if hasPinnedCat {
									for _, tok := range vi.Viewable {
										if tok.Index >= 0 && tok.Index < len(rows) && rows[tok.Index].category == pinnedCat {
											pinnedCatSeen = true
											return
										}
									}
									if !pinnedCatSeen {
										return
									}
									hasPinnedCat = false
									pinnedCatSeen = false
								}
								minIdx := vi.Viewable[0].Index
								for _, tok := range vi.Viewable[1:] {
									if tok.Index < minIdx {
										minIdx = tok.Index
									}
								}
								if minIdx >= 0 && minIdx < len(rows) {
									if cat := rows[minIdx].category; activeCat.GetUntracked() != cat {
										activeCat.Set(cat)
										saveEmojiCat(cat)
									}
								}
							},
							Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
							Row: func(rowCx *core.Scope, r core.ListRow) core.Node {
								rowAt := func() unicodeEmojiRow {
									rows := rowsMemo.Get()
									if idx := r.Index(); idx >= 0 && idx < len(rows) {
										return rows[idx]
									}
									return unicodeEmojiRow{}
								}
								if r.Type() == "header" {
									return pickerSectionHeader(r, func() string { return rowAt().category.Label(rowCx) })
								}
								cols := grid.GetUntracked().cols
								tiles := make([]core.Node, cols)
								for col := range cols {
									c := col
									tiles[c] = unicodeTile(tileEdge, func() (base.Emoji, bool) {
										row := rowAt()
										if row.isHeader || c >= len(row.items) {
											return base.Emoji{}, false
										}
										return row.items[c], true
									})
								}
								return core.View{
									Style: core.Style{
										Direction: core.Row,
										Gap:       uiPt(2),
										Padding:   core.Edges{Left: uiPt(8), Right: uiPt(8), Bottom: uiPt(2)},
									},
									Children: tiles,
								}
							},
						}
					},
				},
				core.Show{
					When: func() bool {
						return opts.AllowFreeform && strings.TrimSpace(searchQuery.Get()) != ""
					},
					Then: func(*core.Scope) core.Node {
						return core.View{
							StyleFunc: func() core.Style {
								p := a.roles()
								return core.Style{
									Padding:      edgesXY(uiPt(8), uiPt(6)),
									Borders:      core.Edges{Top: 1},
									BorderColors: core.EdgeColors{Top: p.Border},
									FlexShrink:   core.NoShrink,
								}
							},
							Children: []core.Node{
								core.View{
									LabelFunc: func() string { return locales.PickerSendCustomReaction(cx) },
									TestID:    "freeform-react-button",
									Role:      core.RoleButton,
									OnPress: func(core.PressEvent) {
										selectKey(strings.TrimSpace(searchQuery.Get()))
									},
									StyleFunc: func() core.Style {
										p := a.roles()
										return core.Style{
											Direction:    core.Row,
											AlignItems:   core.AlignCenter,
											Gap:          uiPt(8),
											Padding:      edgesXY(uiPt(10), uiPt(7)),
											CornerRadius: uiPt(7),
											Background:   p.Fill,
											Cursor:       core.CursorPointer,
											Hover:        &core.Style{Background: p.FillStrong},
										}
									},
									Children: []core.Node{
										core.Icon{
											SVG: lucide.Plus(),
											StyleFunc: func() core.Style {
												return core.Style{
													FontSize:   uiPt(14),
													Color:      a.roles().TextSecondary,
													FlexShrink: core.NoShrink,
												}
											},
										},
										core.Text{
											ContentFunc: func() string {
												return locales.PickerReactWith(cx, strings.TrimSpace(searchQuery.Get()))
											},
											MaxLines: 1,
											StyleFunc: func() core.Style {
												return core.Style{
													FlexGrow:   1,
													FlexShrink: core.Shrink(1),
													MinWidth:   core.Pt(0),
													FontSize:   uiPt(13),
													FontWeight: core.FontWeightMedium,
													Color:      a.roles().Text,
												}
											},
										},
									},
								},
							},
						}
					},
				},
			},
		}
	}

	customEmojiTile := func(tileCx *core.Scope, edge func() core.Points, itemAt func() (state.CustomEmojiPack, state.CustomEmoji, bool)) core.Node {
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
			if opts.OnSelectCustom != nil {
				if token := inlineIndex.Get().TokenFor(pack, em); token != "" {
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
				pack, em, ok := itemAt()
				if !ok {
					return
				}
				a.recordRecentInlineEmoji(pack, em)
				if opts.OnSelectCustom != nil {
					opts.OnSelectCustom(pack, em)
					return
				}
				selectKey(string(em.URL))
			},
			StyleFunc: func() core.Style {
				p := a.roles()
				_, _, ok := itemAt()
				st := core.Style{
					Width:          core.Pt(edge()),
					Height:         core.Pt(edge()),
					CornerRadius:   uiPt(7),
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					Cursor:         core.CursorPointer,
					Hover:          &core.Style{Background: p.Hover},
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
						return core.Icon{
							SVG: lucide.Image(),
							StyleFunc: func() core.Style {
								return core.Style{FontSize: uiPt(16), Color: a.roles().TextMuted}
							},
						}
					},
				}),
			},
		}
	}

	pickerPackTabBar := func(
		barCx *core.Scope,
		prefix string,
		hasRecent func() bool,
		packs func() []state.CustomEmojiPack,
		activePack *core.Signal[string],
		query *core.Signal[string],
		onSelect func(packKey string),
		showManage bool,
	) core.Node {
		makeTab := func(key func() string, name func() string, testID string, child core.Node) core.Node {
			return core.View{
				LabelFunc: name,
				Tooltip:   a.tooltipFunc(name),
				TestID:    testID,
				Role:      core.RoleTab,
				NoFocus:   true,
				OnPress: func(core.PressEvent) {
					onSelect(key())
				},
				StyleFunc: func() core.Style {
					p := a.roles()
					selected := strings.TrimSpace(query.Get()) == "" && activePack.Get() == key()
					bg := core.Transparent
					var hover *core.Style
					if selected {
						bg = p.Selection
					} else {
						hover = &core.Style{Background: p.Hover}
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
												p := a.roles()
												c := p.TextMuted
												if strings.TrimSpace(query.Get()) == "" && activePack.Get() == pickerRecentPackKey {
													c = p.Text
												}
												return core.Style{FontSize: uiPt(16), Color: c}
											},
										},
									)
								},
							},
							core.Each(packs, func(p state.CustomEmojiPack) string { return pickerPackKey(p) }, func(cx *core.Scope, pack func() state.CustomEmojiPack, _ func() int) core.Node {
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
											return core.Icon{
												SVG: lucide.Image(),
												StyleFunc: func() core.Style {
													return core.Style{FontSize: uiPt(16), Color: a.roles().TextMuted}
												},
											}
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
						if opts.OnCancel != nil {
							opts.OnCancel()
						}
						a.openSettingsTab("stickers")
					}),
				},
			})
		}
		return core.View{
			StyleFunc: func() core.Style {
				p := a.roles()
				return core.Style{
					Direction:    core.Row,
					AlignItems:   core.AlignCenter,
					Borders:      core.Edges{Bottom: 1},
					BorderColors: core.EdgeColors{Bottom: p.Hairline},
					FlexShrink:   core.NoShrink,
				}
			},
			Children: barChildren,
		}
	}

	resolveInitialPack := func(saved string, hasRecent bool, packs []state.CustomEmojiPack) string {
		if saved == pickerRecentPackKey && hasRecent {
			return pickerRecentPackKey
		}
		if saved != "" {
			for _, p := range packs {
				if pickerPackKey(p) == saved {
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

	headerIndexForPack := func(rows []pickerGridRow, pk string) int {
		for i, r := range rows {
			if r.header != "" && r.packKey == pk {
				return i
			}
		}
		return -1
	}

	customTab := func(tabCx *core.Scope) core.Node {
		curPrefs := a.accountPrefs().Get()
		recentInline := func() []config.RecentCustomItem {
			return availableRecentImages(inlinePacks.Get(), a.accountPrefs().Get().RecentInlineEmoji)
		}
		hasRecent := func() bool { return len(recentInline()) > 0 }
		initialPack := resolveInitialPack(curPrefs.LastInlinePack, hasRecent(), inlinePacks.Get())
		activePack := core.NewSignal(tabCx, initialPack)
		listRef := new(core.Ref)
		appliedInitial := false
		pinnedPack := initialPack
		pinnedSeen := false
		gridWidth := core.NewSignal(tabCx, core.Points(0))
		grid := core.NewMemoFunc(tabCx, func() pickerGrid {
			return pickerGridFor(adaptiveGrid(), gridWidth.Get(), uiPt(40), uiPt(2), 7, 3)
		}, func(a, b pickerGrid) bool { return a == b })
		inlineEdge := func() core.Points { return grid.Get().tile }

		rowsMemo := core.NewMemoFunc(tabCx, func() []pickerGridRow {
			return buildPickerGridRows(inlinePacks.Get(), recentInline(), customQuery.Get(), grid.Get().cols, true)
		}, equalPickerRows)

		saveInlinePack := func(pk string) {
			if pk != "" && a.accountPrefs().Get().LastInlinePack != pk {
				a.accountPrefs().Save(func(p *config.AccountPreferences) {
					p.LastInlinePack = pk
				})
			}
		}

		selectInlinePack := func(pk string) {
			if customQuery.GetUntracked() != "" {
				customQuery.Set("")
			}
			pinnedPack = pk
			pinnedSeen = false
			activePack.Set(pk)
			saveInlinePack(pk)
			rows := rowsMemo.GetUntracked()
			if idx := headerIndexForPack(rows, pk); idx >= 0 {
				if idx == 0 {
					pinnedSeen = true
				}
				listRef.ScrollToIndexAt(idx, 0, 0, false)
			}
		}
		reopenPackAfterFilter(tabCx, customQuery, activePack, selectInlinePack)

		submitFirstInline := func() {
			for _, row := range rowsMemo.GetUntracked() {
				if row.header == "" && len(row.items) > 0 {
					em := row.items[0]
					pack := row.pack
					if len(row.itemPacks) > 0 {
						pack = row.itemPacks[0]
					}
					a.recordRecentInlineEmoji(pack, em)
					if opts.OnSelectCustom != nil {
						opts.OnSelectCustom(pack, em)
						return
					}
					selectKey(string(em.URL))
					return
				}
			}
		}

		return core.View{
			OnLayout: func(b core.Bounds) {
				if w := b.Size.Width; w != gridWidth.GetUntracked() {
					gridWidth.Set(w)
				}
			},
			Style: core.Style{
				Direction: core.Column,
				FlexGrow:  1,
				FlexBasis: core.Pt(0),
				MinHeight: core.Pt(0),
			},
			Children: []core.Node{
				pickerFilterBar(tabCx, customQuery, func() string { return locales.PickerFilterCustomEmojis(tabCx) }, func() string { return locales.PickerSearchCustomEmojis(tabCx) }, submitFirstInline),
				pickerPackTabBar(tabCx, "inline", hasRecent, inlinePacks.Get, activePack, customQuery, selectInlinePack, true),
				// Virtualized pack grid (only visible rows mount and fetch thumbnails)
				core.Show{
					When: func() bool { return len(rowsMemo.Get()) == 0 },
					Then: func(*core.Scope) core.Node {
						return pickerEmptyState(func() string { return locales.PickerNoMatchingCustomEmojis(cx) })
					},
					Else: func(*core.Scope) core.Node {
						return core.List{
							Ref:              listRef,
							TestID:           "custom-emoji-picker-list",
							EstimatedSize:    uiPt(42),
							RetainNearbyRows: true,
							Count:            func() int { return len(rowsMemo.Get()) },
							Key: func(i int) any {
								rows := rowsMemo.GetUntracked()
								if i >= 0 && i < len(rows) {
									return rows[i].key
								}
								return i
							},
							RowType: func(i int) any {
								rows := rowsMemo.GetUntracked()
								if i >= 0 && i < len(rows) && rows[i].header != "" {
									return "header"
								}
								// Cells recycle by column count, as it follows the width.
								return grid.GetUntracked().cols
							},
							OnLayout: func(b core.Bounds) {
								if appliedInitial || b.Size.Width <= 0 {
									return
								}
								appliedInitial = true
								if initialPack != "" {
									if idx := headerIndexForPack(rowsMemo.GetUntracked(), initialPack); idx > 0 {
										listRef.ScrollToIndexAt(idx, 0, 0, false)
										return
									}
								}
								pinnedSeen = true
							},
							OnViewableItemsChange: func(vi core.ViewableItems) {
								if strings.TrimSpace(customQuery.GetUntracked()) != "" || len(vi.Viewable) == 0 {
									return
								}
								rows := rowsMemo.GetUntracked()
								if pinnedPack != "" {
									for _, tok := range vi.Viewable {
										if tok.Index >= 0 && tok.Index < len(rows) && rows[tok.Index].packKey == pinnedPack {
											pinnedSeen = true
											return
										}
									}
									if !pinnedSeen {
										return
									}
									pinnedPack = ""
									pinnedSeen = false
								}
								minIdx := vi.Viewable[0].Index
								for _, tok := range vi.Viewable[1:] {
									if tok.Index < minIdx {
										minIdx = tok.Index
									}
								}
								if minIdx >= 0 && minIdx < len(rows) {
									if pk := rows[minIdx].packKey; pk != "" && activePack.GetUntracked() != pk {
										activePack.Set(pk)
										saveInlinePack(pk)
									}
								}
							},
							Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
							Row: func(rowCx *core.Scope, r core.ListRow) core.Node {
								rowAt := func() pickerGridRow {
									rows := rowsMemo.Get()
									if idx := r.Index(); idx >= 0 && idx < len(rows) {
										return rows[idx]
									}
									return pickerGridRow{}
								}
								if r.Type() == "header" {
									return pickerSectionHeader(r, func() string {
										row := rowAt()
										if row.packKey == pickerRecentPackKey {
											return locales.PickerRecent(rowCx)
										}
										return row.header
									})
								}
								inlineCols := grid.GetUntracked().cols
								tiles := make([]core.Node, inlineCols)
								for col := range inlineCols {
									c := col
									tiles[c] = customEmojiTile(rowCx, inlineEdge, func() (state.CustomEmojiPack, state.CustomEmoji, bool) {
										row := rowAt()
										if row.header != "" || c >= len(row.items) {
											return state.CustomEmojiPack{}, state.CustomEmoji{}, false
										}
										pack := row.pack
										if c < len(row.itemPacks) {
											pack = row.itemPacks[c]
										}
										return pack, row.items[c], true
									})
								}
								return core.View{
									Style: core.Style{
										Direction: core.Row,
										Gap:       uiPt(2),
										Padding:   core.Edges{Left: uiPt(8), Right: uiPt(8), Bottom: uiPt(2)},
									},
									Children: tiles,
								}
							},
						}
					},
				},
			},
		}
	}

	stickerTile := func(tileCx *core.Scope, edge func() core.Points, itemAt func() (state.CustomEmojiPack, state.CustomEmoji, bool)) core.Node {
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
					return locales.PickerStickerLabel(cx, t)
				}
				return ""
			},
			Tooltip: a.tooltipFunc(tipFn),
			Role:    core.RoleButton,
			OnPress: func(core.PressEvent) {
				pack, em, ok := itemAt()
				if !ok {
					return
				}
				a.recordRecentSticker(pack, em)
				if opts.OnSelectSticker != nil {
					opts.OnSelectSticker(pack, em)
				}
			},
			StyleFunc: func() core.Style {
				p := a.roles()
				_, _, ok := itemAt()
				st := core.Style{
					Width:          core.Pt(edge()),
					Height:         core.Pt(edge()),
					CornerRadius:   uiPt(9),
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					Cursor:         core.CursorPointer,
					Hover:          &core.Style{Background: p.Hover},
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
							return locales.ModalImageFailed(cx)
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

	stickerTab := func(tabCx *core.Scope) core.Node {
		curPrefs := a.accountPrefs().Get()
		recentStickers := func() []config.RecentCustomItem {
			return availableRecentImages(stickerPacks.Get(), a.accountPrefs().Get().RecentStickers)
		}
		hasRecent := func() bool { return len(recentStickers()) > 0 }
		initialPack := resolveInitialPack(curPrefs.LastStickerPack, hasRecent(), stickerPacks.Get())
		activePack := core.NewSignal(tabCx, initialPack)
		listRef := new(core.Ref)
		appliedInitial := false
		pinnedPack := initialPack
		pinnedSeen := false
		gridWidth := core.NewSignal(tabCx, core.Points(0))
		grid := core.NewMemoFunc(tabCx, func() pickerGrid {
			return pickerGridFor(adaptiveGrid(), gridWidth.Get(), uiPt(72), uiPt(4), 4, 1)
		}, func(a, b pickerGrid) bool { return a == b })
		stickerEdge := func() core.Points { return grid.Get().tile }

		rowsMemo := core.NewMemoFunc(tabCx, func() []pickerGridRow {
			return buildPickerGridRows(stickerPacks.Get(), recentStickers(), stickerQuery.Get(), grid.Get().cols, true)
		}, equalPickerRows)

		saveStickerPack := func(pk string) {
			if pk != "" && a.accountPrefs().Get().LastStickerPack != pk {
				a.accountPrefs().Save(func(p *config.AccountPreferences) {
					p.LastStickerPack = pk
				})
			}
		}

		selectStickerPack := func(pk string) {
			if stickerQuery.GetUntracked() != "" {
				stickerQuery.Set("")
			}
			pinnedPack = pk
			pinnedSeen = false
			activePack.Set(pk)
			saveStickerPack(pk)
			rows := rowsMemo.GetUntracked()
			if idx := headerIndexForPack(rows, pk); idx >= 0 {
				if idx == 0 {
					pinnedSeen = true
				}
				listRef.ScrollToIndexAt(idx, 0, 0, false)
			}
		}
		reopenPackAfterFilter(tabCx, stickerQuery, activePack, selectStickerPack)

		submitFirstSticker := func() {
			for _, row := range rowsMemo.GetUntracked() {
				if row.header == "" && len(row.items) > 0 {
					pack := row.pack
					if len(row.itemPacks) > 0 {
						pack = row.itemPacks[0]
					}
					em := row.items[0]
					a.recordRecentSticker(pack, em)
					if opts.OnSelectSticker != nil {
						opts.OnSelectSticker(pack, em)
					}
					return
				}
			}
		}

		return core.View{
			OnLayout: func(b core.Bounds) {
				if w := b.Size.Width; w != gridWidth.GetUntracked() {
					gridWidth.Set(w)
				}
			},
			Style: core.Style{
				Direction: core.Column,
				FlexGrow:  1,
				FlexBasis: core.Pt(0),
				MinHeight: core.Pt(0),
			},
			Children: []core.Node{
				pickerFilterBar(tabCx, stickerQuery, func() string { return locales.PickerFilterStickers(tabCx) }, func() string { return locales.PickerSearchStickers(tabCx) }, submitFirstSticker),
				pickerPackTabBar(tabCx, "sticker", hasRecent, stickerPacks.Get, activePack, stickerQuery, selectStickerPack, false),
				core.Show{
					When: func() bool { return len(rowsMemo.Get()) == 0 },
					Then: func(*core.Scope) core.Node {
						hasPacks := len(stickerPacks.Get()) > 0 || hasRecent()
						return pickerEmptyState(func() string {
							if hasPacks {
								return locales.PickerNoMatchingStickers(cx)
							}
							return locales.PickerNoStickerPacks(cx)
						})
					},
					Else: func(*core.Scope) core.Node {
						return core.List{
							Ref:              listRef,
							TestID:           "sticker-picker-list",
							EstimatedSize:    uiPt(76),
							RetainNearbyRows: true,
							Count:            func() int { return len(rowsMemo.Get()) },
							Key: func(i int) any {
								rows := rowsMemo.GetUntracked()
								if i >= 0 && i < len(rows) {
									return rows[i].key
								}
								return i
							},
							RowType: func(i int) any {
								rows := rowsMemo.GetUntracked()
								if i >= 0 && i < len(rows) && rows[i].header != "" {
									return "header"
								}
								// Cells recycle by column count, as it follows the width.
								return grid.GetUntracked().cols
							},
							OnLayout: func(b core.Bounds) {
								if appliedInitial || b.Size.Width <= 0 {
									return
								}
								appliedInitial = true
								if initialPack != "" {
									if idx := headerIndexForPack(rowsMemo.GetUntracked(), initialPack); idx > 0 {
										listRef.ScrollToIndexAt(idx, 0, 0, false)
										return
									}
								}
								pinnedSeen = true
							},
							OnViewableItemsChange: func(vi core.ViewableItems) {
								if strings.TrimSpace(stickerQuery.GetUntracked()) != "" || len(vi.Viewable) == 0 {
									return
								}
								rows := rowsMemo.GetUntracked()
								if pinnedPack != "" {
									for _, tok := range vi.Viewable {
										if tok.Index >= 0 && tok.Index < len(rows) && rows[tok.Index].packKey == pinnedPack {
											pinnedSeen = true
											return
										}
									}
									if !pinnedSeen {
										return
									}
									pinnedPack = ""
									pinnedSeen = false
								}
								minIdx := vi.Viewable[0].Index
								for _, tok := range vi.Viewable[1:] {
									if tok.Index < minIdx {
										minIdx = tok.Index
									}
								}
								if minIdx >= 0 && minIdx < len(rows) {
									if pk := rows[minIdx].packKey; pk != "" && activePack.GetUntracked() != pk {
										activePack.Set(pk)
										saveStickerPack(pk)
									}
								}
							},
							Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
							Row: func(rowCx *core.Scope, r core.ListRow) core.Node {
								rowAt := func() pickerGridRow {
									rows := rowsMemo.Get()
									if idx := r.Index(); idx >= 0 && idx < len(rows) {
										return rows[idx]
									}
									return pickerGridRow{}
								}
								if r.Type() == "header" {
									return pickerSectionHeader(r, func() string {
										row := rowAt()
										if row.packKey == pickerRecentPackKey {
											return locales.PickerRecent(rowCx)
										}
										return row.header
									})
								}
								stickerCols := grid.GetUntracked().cols
								tiles := make([]core.Node, stickerCols)
								for col := range stickerCols {
									c := col
									tiles[c] = stickerTile(rowCx, stickerEdge, func() (state.CustomEmojiPack, state.CustomEmoji, bool) {
										row := rowAt()
										if row.header != "" || c >= len(row.items) {
											return state.CustomEmojiPack{}, state.CustomEmoji{}, false
										}
										pack := row.pack
										if c < len(row.itemPacks) {
											pack = row.itemPacks[c]
										}
										return pack, row.items[c], true
									})
								}
								return core.View{
									Style: core.Style{
										Direction: core.Row,
										Gap:       uiPt(4),
										Padding:   core.Edges{Left: uiPt(8), Right: uiPt(8), Bottom: uiPt(4)},
									},
									Children: tiles,
								}
							},
						}
					},
				},
			},
		}
	}

	tabButton := func(idStr string, label func() string) core.Node {
		return core.View{
			LabelFunc: label,
			TestID:    "emoji-picker-tab-" + idStr,
			Role:      core.RoleTab,
			NoFocus:   true,
			OnPress: func(core.PressEvent) {
				tabPressed = true
				skinToneOpen.Set(false)
				skinToneTarget.Set(nil)
				activeTab.Set(idStr)
				if a.prefsStore.Get().LastPickerTab != idStr {
					a.prefsStore.Save(func(p *config.Preferences) {
						p.LastPickerTab = idStr
					})
				}
			},
			StyleFunc: func() core.Style {
				p := a.roles()
				selected := activeTab.Get() == idStr
				bg := core.Transparent
				var hover *core.Style
				if selected {
					bg = p.Selection
				} else {
					hover = &core.Style{Background: p.Hover}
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
						p := a.roles()
						c := p.TextSecondary
						w := core.FontWeightMedium
						if activeTab.Get() == idStr {
							c = p.Text
							w = core.FontWeightSemibold
						}
						return core.Style{
							FontSize:   uiPt(12.5),
							FontWeight: w,
							Color:      c,
						}
					},
				},
			},
		}
	}

	// Floating global skin-tone selector (from bottom-bar swatch button, or
	// long-press on mobile / right-click on desktop on any skin-tone emoji).
	skinToneOverlay := core.Show{
		When: skinToneOpen.Get,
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
						target := skinToneTarget.GetUntracked()
						skinTone.Set(tone)
						if a.prefsStore.Get().EmojiSkinTone != int(tone) {
							a.prefsStore.Save(func(p *config.Preferences) {
								p.EmojiSkinTone = int(tone)
							})
						}
						skinToneOpen.Set(false)
						skinToneTarget.Set(nil)
						if target != nil {
							selectKey(target.WithSkinTone(tone).Emoji)
						}
					},
					StyleFunc: func() core.Style {
						p := a.roles()
						selected := skinTone.Get() == tone
						bg := core.Transparent
						var hover *core.Style
						if selected {
							bg = p.Selection
						} else {
							hover = &core.Style{Background: p.Hover}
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
							Active:         &core.Style{Background: p.Active},
						}
					},
					Children: []core.Node{
						core.Show{
							When: func() bool { return skinToneTarget.Get() != nil },
							Then: func(*core.Scope) core.Node {
								return core.Text{
									ContentFunc: func() string {
										if target := skinToneTarget.Get(); target != nil {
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
					skinToneOpen.Set(false)
					skinToneTarget.Set(nil)
				},
				StyleFunc: func() core.Style {
					// Anchor from the top so the selector is always visible in
					// both collapsed (half) and expanded (full) mobile sheets as
					// well as desktop popovers: right under the top-right swatch
					// button when opened from it, or top-center on emoji long-press.
					align := core.AlignEnd
					pad := core.Edges{Top: uiPt(40), Right: uiPt(8), Left: uiPt(8)}
					if skinToneTarget.Get() != nil {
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
						StyleFunc: func() core.Style {
							p := a.roles()
							return core.Style{
								Direction:    core.Row,
								AlignItems:   core.AlignCenter,
								Gap:          uiPt(4),
								Padding:      core.All(uiPt(5)),
								CornerRadius: uiPt(999),
								Background:   p.Popover,
								BorderWidth:  1,
								BorderColor:  p.Border,
								Shadows:      []core.BoxShadow{{Offset: core.Point{Y: uiPt(4)}, Blur: uiPt(14), Color: p.Shadow}},
							}
						},
						Children: toneButtons,
					},
				},
			}
		},
	}

	var body core.Node
	if showTabs {
		body = core.Show{
			When: func() bool { return activeTab.Get() == "inline" && showInlineTab() },
			Then: customTab,
			Else: func(*core.Scope) core.Node {
				return core.Show{
					When: func() bool { return activeTab.Get() == "sticker" && showStickerTab },
					Then: stickerTab,
					Else: emojiTab,
				}
			},
		}
	} else {
		body = emojiTab(cx)
	}

	children := []core.Node{body}

	// Compact bottom bar: symmetric left/right slots so tabs stay centered.
	showBottomBar := showTabs || opts.OnDemandSearch || opts.OnBackspace != nil
	if showBottomBar {
		var leftSlot core.Node
		if opts.OnDemandSearch {
			leftSlot = core.View{
				TestID:    "emoji-picker-search-button",
				LabelFunc: func() string { return baselocales.EmojiSearch(cx) },
				Role:      core.RoleButton,
				NoFocus:   true,
				OnPress: func(core.PressEvent) {
					next := !searchOpen.GetUntracked()
					if !next {
						searchQuery.Set("")
						customQuery.Set("")
						stickerQuery.Set("")
						cx.DismissKeyboard()
					}
					searchOpen.Set(next)
				},
				StyleFunc: func() core.Style {
					return pickerBarButtonStyle(searchOpen.Get())
				},
				Children: []core.Node{
					core.Icon{
						SVG: lucide.Search(),
						StyleFunc: func() core.Style {
							p := a.roles()
							c := p.TextSecondary
							if searchOpen.Get() {
								c = p.Text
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
		if showTabs {
			centerTabs = append(centerTabs, tabButton("emoji", func() string { return locales.PickerTabEmoji(cx) }))
			if showStickerTab {
				centerTabs = append(centerTabs, tabButton("sticker", func() string { return locales.PickerTabSticker(cx) }))
			}
			centerTabs = append(centerTabs, core.Show{When: showInlineTab, Then: func(cx *core.Scope) core.Node {
				return tabButton("inline", func() string { return locales.PickerTabInline(cx) })
			}})
		}

		rightSlot := core.Show{
			When: func() bool { return activeTab.Get() == "sticker" && showStickerTab },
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
					OnPress: func(core.PressEvent) {
						opts.OnBackspace()
					},
					StyleFunc: func() core.Style {
						return pickerBarButtonStyle(false)
					},
					Children: []core.Node{
						core.Icon{
							SVG: lucide.Delete(),
							StyleFunc: func() core.Style {
								return core.Style{FontSize: uiPt(16), Color: a.roles().TextSecondary}
							},
						},
					},
				}
			},
		}

		children = append(children, core.View{
			TestID: "emoji-picker-bottom-bar",
			StyleFunc: func() core.Style {
				p := a.roles()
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
					Background:     p.View,
					Borders:        core.Edges{Top: 1},
					BorderColors:   core.EdgeColors{Top: p.Hairline},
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
		})
		if opts.BottomBarY != nil && opts.BottomBarSkirtHeight > 0 {
			children = append(children, core.View{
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
	}

	children = append(children, skinToneOverlay)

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

// stickerImagePct is how much of a sticker tile its picture fills.
const stickerImagePct = 62.0 / 72 * 100

// pickerGrid is a sticker or emoji grid's column count and tile edge.
type pickerGrid struct {
	cols int
	tile core.Points
}

// pickerGridFor lays a docked grid out across width: its tiles grow from
// base until one more column fits at base, up to extra more columns than the
// popover's cols, and then keep growing. The popover keeps its fixed grid.
func pickerGridFor(docked bool, width, base, gap core.Points, cols, extra int) pickerGrid {
	const pad = 8 // each side of a grid row
	inner := width - uiPt(2*pad)
	if !docked || inner <= 0 {
		return pickerGrid{cols: cols, tile: base}
	}
	n := max(cols, min(int((inner+gap)/(base+gap)), cols+extra))
	return pickerGrid{cols: n, tile: (inner - gap*core.Points(n-1)) / core.Points(n)}
}

// reopenPackAfterFilter returns to the active pack once query is cleared: the
// list comes back at its top, which would replace the remembered pack.
func reopenPackAfterFilter(cx *core.Scope, query, activePack *core.Signal[string], selectPack func(string)) {
	filtering := false
	cx.Effect(func() {
		was := filtering
		filtering = strings.TrimSpace(query.Get()) != ""
		if was && !filtering {
			selectPack(activePack.GetUntracked())
		}
	})
}
