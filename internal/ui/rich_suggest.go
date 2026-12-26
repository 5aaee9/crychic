// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base/richeditor"
	"github.com/nsgo-dev/nsgo/core"

	"crychic/internal/mxrich"
)

type richSuggestMatch struct {
	key     string
	trigger string
	from    int
	to      int
	query   string
}

type richSuggestSpec struct {
	key         string
	trigger     string
	allowSpaces bool
	atStart     bool
}

var composerRichSuggestSpecs = []richSuggestSpec{
	{key: "suggest-slash", trigger: "/", allowSpaces: true, atStart: true},
	{key: "suggest-mention", trigger: "@"},
	{key: "suggest-room", trigger: "#"},
	{key: "suggest-emoji", trigger: ":"},
}

// composerRichSuggest wires Crychic's four autocomplete triggers (/, @, #, :)
// to richeditor.Suggestion plugins and renders the Libadwaita autocomplete
// popup anchored at the trigger's caret bounds.
func (a *App) composerRichSuggest(
	cx *core.Scope,
	handle *richEditorHandle,
	composing *core.Signal[bool],
	itemsFn func(trigger, query string) []composerSuggestItem,
) ([]*richeditor.Plugin, core.Node, func() bool) {
	rev := core.NewSignal(cx, 0)

	activeMatch := func() (richSuggestMatch, bool) {
		_ = rev.Get()
		if handle == nil || handle.session == nil {
			return richSuggestMatch{}, false
		}
		return activeRichSuggestOf(handle.session.State())
	}

	itemsMemo := core.NewMemoFunc(cx, func() []composerSuggestItem {
		m, ok := activeMatch()
		if !ok || itemsFn == nil {
			return nil
		}
		return itemsFn(m.trigger, m.query)
	}, nil)

	highlight := core.NewSignal(cx, 0)
	shown := func() bool {
		_, ok := activeMatch()
		return ok && len(itemsMemo.Get()) > 0
	}
	shownUntracked := func() bool {
		if handle == nil || handle.session == nil {
			return false
		}
		if _, ok := activeRichSuggestOf(handle.session.State()); !ok {
			return false
		}
		return len(itemsMemo.GetUntracked()) > 0
	}

	var previousItems []composerSuggestItem
	var previousQuery, previousTrigger string
	cx.Effect(func() {
		m, _ := activeMatch()
		items := itemsMemo.Get()
		cx.Untrack(func() {
			next := 0
			index := highlight.GetUntracked()
			if m.query == previousQuery && m.trigger == previousTrigger && index < len(previousItems) {
				itemID := previousItems[index].ID
				if found := slices.IndexFunc(items, func(item composerSuggestItem) bool { return item.ID == itemID }); found >= 0 {
					next = found
				}
			}
			highlight.Set(next)
		})
		previousItems, previousQuery, previousTrigger = items, m.query, m.trigger
	})

	stepHighlight := func(delta int) {
		items := itemsMemo.GetUntracked()
		if len(items) == 0 {
			return
		}
		cur := highlight.GetUntracked()
		next := (cur + delta) % len(items)
		if next < 0 {
			next += len(items)
		}
		highlight.Set(next)
	}

	dismiss := func() {
		if handle == nil || handle.session == nil {
			return
		}
		m, ok := activeRichSuggestOf(handle.session.State())
		if !ok {
			return
		}
		handle.session.Run(richeditor.ExitSuggestion(m.key))
	}

	acceptAt := func(idx int) {
		if handle == nil || handle.session == nil {
			return
		}
		items := itemsMemo.GetUntracked()
		if idx < 0 || idx >= len(items) {
			return
		}
		m, ok := activeRichSuggestOf(handle.session.State())
		if !ok {
			return
		}
		applyRichSuggestItem(handle.session, m, items[idx])
	}

	// Track every session state transition so activeMatch stays reactive.
	watcher := &richeditor.Plugin{
		Key: "crychic-suggest-watcher",
		Apply: func(_ *richeditor.Transaction, _ any, _, _ *richeditor.State) any {
			rev.Update(func(n int) int { return n + 1 })
			return nil
		},
	}

	plugins := make([]*richeditor.Plugin, 0, len(composerRichSuggestSpecs)+1)
	for _, spec := range composerRichSuggestSpecs {
		sp := spec
		opts := richeditor.SuggestionOptions{
			Key:         sp.key,
			Char:        sp.trigger,
			AllowSpaces: sp.allowSpaces,
			Allow: func(s *richeditor.State, from, to int) bool {
				if sp.atStart {
					if from != 1 {
						return false
					}
					if strings.HasPrefix(s.Doc.TextBetween(from, to, "", ""), "//") {
						return false
					}
				}
				if codeMark := s.Schema.Marks["code"]; codeMark != nil && from < to && s.Doc.RangeHasMark(from, to, codeMark) {
					return false
				}
				return true
			},
			OnKey: func(key string) bool {
				if composing != nil && composing.GetUntracked() {
					return false
				}
				if !shownUntracked() {
					return false
				}
				m, ok := activeRichSuggestOf(handle.session.State())
				if !ok || m.key != sp.key {
					return false
				}
				switch key {
				case "Tab", "ArrowDown":
					stepHighlight(1)
					return true
				case "Shift-Tab", "ArrowUp":
					stepHighlight(-1)
					return true
				case "Enter":
					acceptAt(highlight.GetUntracked())
					return true
				case "Shift-Enter":
					return true
				}
				return false
			},
		}
		if sp.atStart {
			opts.AllowedPrefixes = []string{}
		}
		p := richeditor.Suggestion(opts)
		origEsc := p.TakesEscape
		origKey := p.HandleKeyDown
		p.TakesEscape = func(s *richeditor.State) bool {
			return origEsc != nil && origEsc(s) && shownUntracked()
		}
		p.HandleKeyDown = func(v *richeditor.Session, key string) bool {
			if key == "Escape" && !shownUntracked() {
				return false
			}
			return origKey != nil && origKey(v, key)
		}
		plugins = append(plugins, p)
	}
	plugins = append(plugins, watcher)

	anchorBounds := func() core.Bounds {
		m, ok := activeMatch()
		if ok {
			if b := handle.PageBounds(m.from); b.Size.Height > 0 {
				return b
			}
		}
		if handle != nil && handle.boxRef != nil {
			if b, ok := handle.boxRef.Bounds(); ok {
				return b
			}
		}
		return core.Bounds{}
	}

	popup := core.Show{
		When: shown,
		Then: func(popCx *core.Scope) core.Node {
			return core.Overlay{
				AnchorBounds: anchorBounds,
				Placement:    core.PlaceTop,
				Align:        core.AlignStart,
				Offset:       uiPt(6),
				Margin:       uiPt(8),
				HoldToRoom:   true,
				OnCancel:     dismiss,
				TestID:       "composer-suggest-popup",
				Role:         core.RoleListbox,
				StyleFunc: func() core.Style {
					p := a.roles()
					return core.Style{
						Width:        core.Pt(uiPt(340)),
						MaxHeight:    core.Pt(uiPt(248)),
						Padding:      core.All(uiPt(5)),
						CornerRadius: uiPt(10),
						Background:   p.Popover,
						BorderWidth:  1,
						BorderColor:  p.Border,
						Overflow:     core.Hidden,
						Shadows:      []core.BoxShadow{{Offset: core.Point{Y: uiPt(6)}, Blur: uiPt(18), Color: p.Shadow}},
						Transition: core.Transition{
							Duration:   120 * time.Millisecond,
							Easing:     snappyCurve,
							Properties: core.TransitionOpacity | core.TransitionTransform,
						},
					}
				},
				Children: []core.Node{
					core.Scroll{
						Style:    core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
						Behavior: core.ScrollBehavior{KeyboardShouldPersistTaps: core.KeyboardTapsHandled},
						Children: []core.Node{
							core.Each(
								itemsMemo.Get,
								func(it composerSuggestItem) string { return it.ID },
								func(rowCx *core.Scope, itemFn func() composerSuggestItem, idxFn func() int) core.Node {
									var rowRef core.Ref
									rowCx.Effect(func() {
										if highlight.Get() == idxFn() {
											rowRef.Reveal(core.RevealOptions{Vertical: core.ScrollAlignNearest})
										}
									})
									desktop := !core.Untracked(rowCx, func() bool { return touchInput(rowCx) })
									downed := false
									return core.View{
										Ref:       &rowRef,
										LabelFunc: func() string { return itemFn().Label },
										Role:      core.RoleOption,
										NoFocus:   true,
										OnPressDown: func(core.PressEvent) {
											if desktop {
												downed = true
												acceptAt(idxFn())
											}
										},
										OnPress: func(core.PressEvent) {
											if !downed {
												acceptAt(idxFn())
											}
											downed = false
										},
										StyleFunc: func() core.Style {
											p := a.roles()
											bg := core.Transparent
											if highlight.Get() == idxFn() {
												bg = p.Active
											}
											return core.Style{
												Direction:    core.Row,
												AlignItems:   core.AlignCenter,
												Gap:          uiPt(9),
												Padding:      edgesXY(uiPt(10), uiPt(6)),
												CornerRadius: uiPt(7),
												Background:   bg,
												Cursor:       core.CursorPointer,
												Hover:        &core.Style{Background: p.Hover},
											}
										},
										Children: []core.Node{
											a.composerSuggestLeading(itemFn),
											core.View{
												Style: core.Style{
													Direction:  core.Column,
													FlexGrow:   1,
													FlexShrink: core.Shrink(1),
													MinWidth:   core.Pt(0),
													Gap:        1,
												},
												Children: []core.Node{
													core.View{
														Style: core.Style{
															Direction:  core.Row,
															AlignItems: core.AlignCenter,
															Gap:        uiPt(6),
														},
														Children: []core.Node{
															core.Text{
																ContentFunc: func() string { return itemFn().Label },
																MaxLines:    1,
																StyleFunc: func() core.Style {
																	return core.Style{
																		FontSize:   uiPt(13),
																		FontWeight: core.FontWeightSemibold,
																		Color:      a.roles().Text,
																		FlexShrink: core.NoShrink,
																	}
																},
															},
															core.Show{
																When: func() bool { return itemFn().Usage != "" },
																Then: func(*core.Scope) core.Node {
																	return core.Text{
																		ContentFunc: func() string { return itemFn().Usage },
																		MaxLines:    1,
																		StyleFunc: func() core.Style {
																			return core.Style{
																				FontSize:   uiPt(12),
																				Color:      a.roles().TextMuted,
																				FlexShrink: core.Shrink(1),
																				MinWidth:   core.Pt(0),
																			}
																		},
																	}
																},
															},
														},
													},
													core.Show{
														When: func() bool { return itemFn().Description != "" },
														Then: func(*core.Scope) core.Node {
															return core.Text{
																ContentFunc: func() string { return itemFn().Description },
																MaxLines:    1,
																StyleFunc: func() core.Style {
																	return core.Style{
																		FontSize: uiPt(11.5),
																		Color:    a.roles().TextSubtle,
																	}
																},
															}
														},
													},
												},
											},
										},
									}
								},
							),
						},
					},
				},
			}
		},
	}

	return plugins, popup, shown
}

func activeRichSuggestOf(s *richeditor.State) (richSuggestMatch, bool) {
	if s == nil {
		return richSuggestMatch{}, false
	}
	var best richSuggestMatch
	found := false
	for _, spec := range composerRichSuggestSpecs {
		st := richeditor.SuggestionStateOf(s, spec.key)
		if st == nil || !st.Active {
			continue
		}
		if !found || st.From > best.from {
			best = richSuggestMatch{
				key:     spec.key,
				trigger: spec.trigger,
				from:    st.From,
				to:      st.To,
				query:   st.Query,
			}
			found = true
		}
	}
	return best, found
}

func applyRichSuggestItem(sess *richeditor.Session, m richSuggestMatch, item composerSuggestItem) {
	st := sess.State()
	schema := st.Schema
	from, to := m.from, m.to
	if from < 0 || to < from || to > st.Doc.Content.Size {
		return
	}

	var nodes []*richeditor.Node
	switch m.trigger {
	case "@":
		uid := strings.TrimSpace(item.Insert)
		if mt := schema.Nodes[mxrich.NodeMention]; mt != nil && strings.HasPrefix(uid, "@") {
			label := item.Label
			if uid == "@room" {
				label = ""
			}
			if n := mt.Create(richeditor.Attrs{"id": uid, "label": label}, nil, nil); n != nil {
				nodes = append(nodes, n)
				if strings.HasSuffix(item.Insert, " ") {
					nodes = append(nodes, schema.Text(" "))
				}
			}
		}
	case "#":
		target := strings.TrimSpace(item.Insert)
		if rt := schema.Nodes[mxrich.NodeRoomMention]; rt != nil && (strings.HasPrefix(target, "#") || strings.HasPrefix(target, "!")) {
			if n := rt.Create(richeditor.Attrs{
				"target":  target,
				"label":   item.Label,
				"eventId": "",
				"via":     "",
			}, nil, nil); n != nil {
				nodes = append(nodes, n)
				if strings.HasSuffix(item.Insert, " ") {
					nodes = append(nodes, schema.Text(" "))
				}
			}
		}
	case ":":
		if et := schema.Nodes[mxrich.NodeCustomEmote]; et != nil && item.EmoteMXC != "" && mxrich.IsValidMXC(string(item.EmoteMXC)) {
			token := strings.Trim(strings.TrimSpace(item.Insert), ":")
			if token != "" {
				if n := et.Create(richeditor.Attrs{
					"src":       string(item.EmoteMXC),
					"shortcode": token,
					"alt":       item.Label,
				}, nil, nil); n != nil {
					nodes = append(nodes, n)
					if strings.HasSuffix(item.Insert, " ") {
						nodes = append(nodes, schema.Text(" "))
					}
				}
			}
		}
	}

	var tr *richeditor.Transaction
	if len(nodes) > 0 {
		tr = st.Tr().ReplaceWith(from, to, nodes...)
		pos := from
		for _, n := range nodes {
			pos += n.NodeSize()
		}
		if pos <= tr.Doc.Content.Size {
			tr.SetSelection(richeditor.TextSelectionAt(tr.Doc, pos, pos))
		}
	} else {
		tr = st.Tr().InsertText(item.Insert, from, to)
	}
	sess.Dispatch(tr.ScrollIntoView())
	sess.Run(richeditor.ExitSuggestion(m.key))
}
