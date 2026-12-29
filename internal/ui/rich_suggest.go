// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/base/richeditor"
	"github.com/nsgo-dev/nsgo/core"

	"crychic/internal/mxrich"

	"crychic/internal/theme"
)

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
// to a base.SuggestList. It binds handle to the list, so call it before
// richEditor renders with that handle.
func (a *App) composerRichSuggest(
	cx *core.Scope,
	handle *richEditorHandle,
	_ *core.Signal[bool],
	itemsFn func(trigger, query string) []composerSuggestItem,
) ([]*richeditor.Plugin, core.Node, func() bool) {
	plugins := make([]*richeditor.Plugin, len(composerRichSuggestSpecs))
	keys := make([]string, len(composerRichSuggestSpecs))
	for i, spec := range composerRichSuggestSpecs {
		plugins[i], keys[i] = richSuggestPlugin(spec), spec.key
	}

	var suggest *core.Suggest
	var accepted composerSuggestItem
	var hasAccepted bool
	suggest = core.NewSuggest(cx, core.SuggestOptions{OnAccept: func(from, to int, _ string) {
		if !hasAccepted {
			return
		}
		hasAccepted = false
		applyRichSuggestItem(handle.editorRef.Session(), suggest.Trigger(), from, to, accepted)
	}})
	handle.suggest = &richeditor.SuggestBinding{Suggest: suggest, Keys: keys}

	items := core.NewMemoFunc(cx, func() []composerSuggestItem {
		if !suggest.Open() {
			return nil
		}
		return itemsFn(suggest.Trigger(), suggest.Query())
	}, nil)
	shown := func() bool { return suggest.Open() && len(items.Get()) > 0 }

	list := base.SuggestList{
		Suggest:    suggest,
		TrackItems: true,
		Items: func(string) []base.SuggestItem {
			current := items.Get()
			rows := make([]base.SuggestItem, len(current))
			for i, it := range current {
				rows[i] = base.SuggestItem{ID: it.ID, Label: it.Label, Insert: it.Insert}
			}
			return rows
		},
		ItemKey:     func(it base.SuggestItem) string { return it.ID },
		TabBehavior: base.SuggestTabCycle,
		OnAccept: func(it base.SuggestItem, index int) string {
			// Accept closes the query, which empties items, before it edits.
			cur := items.GetUntracked()
			if index < 0 || index >= len(cur) {
				hasAccepted = false
				return ""
			}
			accepted = cur[index]
			hasAccepted = true
			return it.Text()
		},
		RenderItem: func(_ base.SuggestItem, index int) core.Node {
			cur := items.Get()
			if index < 0 || index >= len(cur) {
				return core.Group{}
			}
			return a.composerSuggestRow(cur[index])
		},
		Placement: core.PlaceTop,
		Align:     core.AlignStart,
		Offset:    uiPt(6),
		Margin:    uiPt(8),
		TestID:    "composer-suggest-popup",
		PopupStyle: core.Style{
			Width:        core.Pt(uiPt(340)),
			MaxHeight:    core.Pt(uiPt(248)),
			Padding:      core.All(uiPt(5)),
			CornerRadius: uiPt(10),
			Background:   theme.ColorPopover,
			BorderWidth:  1,
			BorderColor:  theme.ColorBorder,
			Overflow:     core.Hidden,
			Shadows:      []core.BoxShadow{{Offset: core.Point{Y: uiPt(6)}, Blur: uiPt(18), Color: theme.ColorShadow}},
			Transition:   motionTransitionSuggest(),
		},
		ItemStyle: core.Style{
			Direction:    core.Row,
			AlignItems:   core.AlignCenter,
			Gap:          uiPt(9),
			Padding:      edgesXY(uiPt(10), uiPt(6)),
			CornerRadius: uiPt(7),
			Cursor:       core.CursorPointer,
			Hover:        &core.Style{Background: theme.ColorHover},
			Focus:        &core.Style{Background: theme.ColorActive},
		},
	}
	// The composer binds Escape with FocusWithin, which wins over the list's
	// own binding, so the list needs a newer focus-local one.
	escape := core.Show{
		When: func() bool { return shown() && !suggest.Composing() },
		Then: func(keyCx *core.Scope) core.Node {
			keyCx.OnKeyWith("escape", core.KeyOptions{When: core.KeyAlways, FocusWithin: handle.boxRef}, suggest.Close)
			return nil
		},
	}
	return plugins, core.Group{list, escape}, shown
}

func richSuggestPlugin(spec richSuggestSpec) *richeditor.Plugin {
	opts := richeditor.SuggestionOptions{
		Key:         spec.key,
		Char:        spec.trigger,
		AllowSpaces: spec.allowSpaces,
		Allow: func(s *richeditor.State, from, to int) bool {
			if spec.atStart && (from != 1 || strings.HasPrefix(s.Doc.TextBetween(from, to, "", ""), "//")) {
				return false
			}
			codeMark := s.Schema.Marks["code"]
			return codeMark == nil || from >= to || !s.Doc.RangeHasMark(from, to, codeMark)
		},
	}
	if spec.atStart {
		opts.AllowedPrefixes = []string{}
	}
	p := richeditor.Suggestion(opts)
	// SuggestList takes Escape while it has rows. A match without rows must
	// leave Escape to the composer, so the plugin claims no keys.
	p.HandleKeyDown, p.TakesEscape = nil, nil
	return p
}

func (a *App) composerSuggestRow(it composerSuggestItem) core.Node {
	title := []core.Node{core.Text{
		Content:  it.Label,
		MaxLines: 1,
		Style: core.Style{
			FontSize:   uiPt(13),
			FontWeight: core.FontWeightSemibold,
			Color:      theme.ColorText,
			FlexShrink: core.NoShrink,
		},
	}}
	if it.Usage != "" {
		title = append(title, core.Text{
			Content:  it.Usage,
			MaxLines: 1,
			Style: core.Style{
				FontSize:   uiPt(12),
				Color:      theme.ColorTextMuted,
				FlexShrink: core.Shrink(1),
				MinWidth:   core.Pt(0),
			},
		})
	}
	lines := []core.Node{core.View{
		Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(6)},
		Children: title,
	}}
	if it.Description != "" {
		lines = append(lines, core.Text{
			Content:  it.Description,
			MaxLines: 1,
			Style:    core.Style{FontSize: uiPt(11.5), Color: theme.ColorTextSubtle},
		})
	}
	return core.Group{
		a.composerSuggestLeading(func() composerSuggestItem { return it }),
		core.View{
			Style: core.Style{
				Direction:  core.Column,
				FlexGrow:   1,
				FlexShrink: core.Shrink(1),
				MinWidth:   core.Pt(0),
				Gap:        1,
			},
			Children: lines,
		},
	}
}

func applyRichSuggestItem(sess *richeditor.Session, trigger string, from, to int, item composerSuggestItem) {
	if sess == nil {
		return
	}
	st := sess.State()
	schema := st.Schema

	var nodes []*richeditor.Node
	switch trigger {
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
	// A slash query may hold spaces, so the inserted command still matches it.
	for _, spec := range composerRichSuggestSpecs {
		if spec.trigger == trigger {
			sess.Run(richeditor.ExitSuggestion(spec.key))
		}
	}
}
