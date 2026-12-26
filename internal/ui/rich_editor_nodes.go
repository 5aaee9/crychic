// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"strings"

	"github.com/caelyreth/untie"
	"github.com/nsgo-dev/nsgo-rich/diagram"
	"github.com/nsgo-dev/nsgo-rich/formula"
	"github.com/nsgo-dev/nsgo/base/richeditor"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix/media"
	"crychic/internal/mxrich"
	"crychic/internal/state"
)

func (a *App) richEditorNodeViews(
	cx *core.Scope,
	opts richEditorOptions,
	textScale func() float32,
	fontSize func() core.Points,
	lineHeight func() core.Points,
	openMath func(pos int, display bool, initial string),
) map[string]richeditor.NodeView {
	return map[string]richeditor.NodeView{
		mxrich.NodeMathInline:  a.richMathInlineNodeView(textScale, fontSize, openMath),
		mxrich.NodeMathBlock:   a.richMathBlockNodeView(textScale, fontSize, openMath),
		"codeBlock":            a.richCodeBlockNodeView(textScale),
		mxrich.NodeMention:     a.richMentionNodeView(opts.RoomID, textScale),
		mxrich.NodeRoomMention: a.richRoomMentionNodeView(textScale),
		mxrich.NodeCustomEmote: a.richCustomEmoteNodeView(textScale, lineHeight),
	}
}

func (a *App) richMathInlineNodeView(
	textScale func() float32,
	fontSize func() core.Points,
	openMath func(pos int, display bool, initial string),
) richeditor.NodeView {
	return func(cx *core.Scope, props richeditor.NodeProps) core.Node {
		texFn := func() string {
			if n := props.Node(); n != nil {
				return strings.TrimSpace(n.AttrStr("tex"))
			}
			return ""
		}
		drawable := func() bool {
			tex := texFn()
			return tex != "" && drawableFormula(tex, untie.Inline)
		}
		return core.View{
			TestID:  "rich-editor-math-inline",
			Tooltip: a.tooltipFunc(func() string { return locales.InputMenuEditFormula(cx) }),
			OnPress: func(core.PressEvent) {
				if openMath != nil {
					openMath(props.Pos(), false, texFn())
				}
			},
			StyleFunc: func() core.Style {
				p := a.roles()
				st := core.Style{
					Direction:    core.Row,
					AlignItems:   core.AlignCenter,
					Padding:      core.Symmetric(uiPt(1), uiPt(4)),
					CornerRadius: uiPt(5),
					Background:   p.Fill,
					FontSize:     fontSize(),
					Color:        p.Text,
					Cursor:       core.CursorPointer,
					Hover:        &core.Style{Background: p.FillStrong},
				}
				if props.Selected() {
					st.OutlineWidth = 1.5
					st.OutlineColor = p.Accent
				}
				return st
			},
			Children: []core.Node{
				core.Show{
					When: drawable,
					Then: func(*core.Scope) core.Node {
						return formula.View{
							SourceFunc: texFn,
							Display:    false,
							ErrorStyle: core.Style{FontFamily: a.effectiveMonoFontFamily()},
							TestID:     "formula",
						}
					},
					Else: func(*core.Scope) core.Node {
						return core.Text{
							ContentFunc: func() string {
								if t := texFn(); t != "" {
									return "$" + t + "$"
								}
								return "$…$"
							},
							MaxLines: 1,
							StyleFunc: func() core.Style {
								p := a.roles()
								color := p.Danger
								if texFn() == "" {
									color = p.TextMuted
								}
								return core.Style{
									FontFamily: a.effectiveMonoFontFamily(),
									FontSize:   scalePt(uiPt(12.5), textScale()),
									Color:      color,
								}
							},
						}
					},
				},
			},
		}
	}
}

func (a *App) richMathBlockNodeView(
	textScale func() float32,
	fontSize func() core.Points,
	openMath func(pos int, display bool, initial string),
) richeditor.NodeView {
	return func(cx *core.Scope, props richeditor.NodeProps) core.Node {
		texFn := func() string {
			if n := props.Node(); n != nil {
				return strings.TrimSpace(n.AttrStr("tex"))
			}
			return ""
		}
		drawable := func() bool {
			tex := texFn()
			return tex != "" && drawableFormula(tex, untie.Display)
		}
		return core.View{
			TestID:  "rich-editor-math-block",
			Tooltip: a.tooltipFunc(func() string { return locales.InputMenuEditFormula(cx) }),
			OnPress: func(core.PressEvent) {
				if openMath != nil {
					openMath(props.Pos(), true, texFn())
				}
			},
			StyleFunc: func() core.Style {
				p := a.roles()
				st := core.Style{
					Direction:    core.Column,
					AlignItems:   core.AlignStart,
					Padding:      core.Symmetric(uiPt(8), uiPt(12)),
					CornerRadius: uiPt(8),
					Background:   p.Fill,
					BorderWidth:  1,
					BorderColor:  p.Hairline,
					FontSize:     fontSize(),
					Color:        p.Text,
					Cursor:       core.CursorPointer,
					Hover:        &core.Style{Background: p.FillStrong},
				}
				if props.Selected() {
					st.BorderColor = p.Accent
				}
				return st
			},
			Children: []core.Node{
				core.Show{
					When: drawable,
					Then: func(*core.Scope) core.Node {
						return formula.View{
							SourceFunc: texFn,
							Display:    true,
							ErrorStyle: core.Style{FontFamily: a.effectiveMonoFontFamily()},
							TestID:     "formula",
						}
					},
					Else: func(*core.Scope) core.Node {
						return core.Text{
							ContentFunc: func() string {
								if t := texFn(); t != "" {
									return t
								}
								return locales.InputMenuMathPlaceholder(cx)
							},
							StyleFunc: func() core.Style {
								p := a.roles()
								color := p.Danger
								if texFn() == "" {
									color = p.TextMuted
								}
								return core.Style{
									FontFamily: a.effectiveMonoFontFamily(),
									FontSize:   scalePt(uiPt(12.5), textScale()),
									Color:      color,
								}
							},
						}
					},
				},
			},
		}
	}
}

func (a *App) richCodeBlockNodeView(textScale func() float32) richeditor.NodeView {
	return func(cx *core.Scope, props richeditor.NodeProps) core.Node {
		langFn := func() string {
			if n := props.Node(); n != nil {
				return strings.TrimSpace(n.AttrStr("language"))
			}
			return ""
		}
		codeFn := func() string {
			if n := props.Node(); n != nil {
				return n.TextContent()
			}
			return ""
		}
		isMermaid := func() bool {
			return strings.EqualFold(langFn(), mermaidLanguage)
		}
		validDiagram := core.NewMemo(cx, func() bool {
			if !isMermaid() {
				return false
			}
			src := strings.TrimSpace(codeFn())
			return src != "" && drawableDiagram(src)
		})
		return core.View{
			StyleFunc: func() core.Style {
				p := a.roles()
				return core.Style{
					Direction:    core.Column,
					Background:   p.Fill,
					BorderWidth:  1,
					BorderColor:  p.Hairline,
					CornerRadius: uiPt(8),
					Padding:      core.Symmetric(uiPt(8), uiPt(10)),
					Gap:          uiPt(6),
				}
			},
			Children: []core.Node{
				core.Show{
					When: func() bool { return langFn() != "" },
					Then: func(*core.Scope) core.Node {
						return core.Text{
							ContentFunc: langFn,
							MaxLines:    1,
							StyleFunc: func() core.Style {
								return core.Style{
									FontFamily: a.effectiveMonoFontFamily(),
									FontSize:   scalePt(uiPt(11), textScale()),
									Color:      a.roles().TextMuted,
								}
							},
						}
					},
				},
				props.Content,
				core.Show{
					When: validDiagram.Get,
					Then: func(*core.Scope) core.Node {
						return core.View{
							PointerEvents: core.PointerEventsNone,
							StyleFunc: func() core.Style {
								p := a.roles()
								return core.Style{
									Borders:      core.Edges{Top: 1},
									BorderColors: core.EdgeColors{Top: p.Hairline},
									Padding:      core.Edges{Top: uiPt(8)},
									AlignItems:   core.AlignStart,
								}
							},
							Children: []core.Node{
								diagram.View{
									SourceFunc: codeFn,
									FontSize:   scalePt(uiPt(12.5), textScale()),
									ThemeFunc:  a.diagramTheme,
									NoLinks:    true,
									NoImages:   true,
									ErrorStyle: core.Style{FontFamily: a.effectiveMonoFontFamily()},
									TestID:     "diagram",
								},
							},
						}
					},
				},
			},
		}
	}
}

func (a *App) richMentionNodeView(roomIDFn func() id.RoomID, textScale func() float32) richeditor.NodeView {
	return func(cx *core.Scope, props richeditor.NodeProps) core.Node {
		resolve := func() (uid id.UserID, name, abbr string, mxc id.ContentURIString, colorIdx int) {
			n := props.Node()
			if n == nil {
				return "", "", "", "", 0
			}
			rawID := n.AttrStr("id")
			uid = id.UserID(rawID)
			name = strings.TrimSpace(n.AttrStr("label"))
			if rawID == "@room" {
				return "@room", "@room", "@", "", 0
			}
			var rid id.RoomID
			if roomIDFn != nil {
				rid = roomIDFn()
			}
			if a.rev != nil {
				_ = a.rev.Get()
			}
			if a.store != nil && uid != "" {
				a.store.WithRLock(func(st *state.Store) {
					if rid != "" {
						for _, m := range st.Members[rid] {
							if m.UserID == uid {
								if m.DisplayName != "" {
									name = m.DisplayName
								}
								mxc = m.AvatarMXC
								colorIdx = m.ColorIndex
								abbr = m.Abbr
								return
							}
						}
					}
					if st.Account.UserID == uid {
						if name == "" && st.Account.DisplayName != "" {
							name = st.Account.DisplayName
						}
						mxc = st.Account.AvatarMXC
					}
				})
			}
			if name == "" {
				name = rawID
			}
			if abbr == "" {
				abbr = state.AbbrFor(name)
			}
			return uid, name, abbr, mxc, colorIdx
		}

		isRoom := func() bool {
			n := props.Node()
			return n != nil && n.AttrStr("id") == "@room"
		}

		return core.View{
			TestID: "rich-editor-mention",
			StyleFunc: func() core.Style {
				p := a.roles()
				st := core.Style{
					Direction:    core.Row,
					AlignItems:   core.AlignCenter,
					Gap:          uiPt(4),
					MaxWidth:     core.Pt(uiPt(entityPillMaxWidth)),
					Padding:      core.Edges{Left: uiPt(3), Top: 1, Right: uiPt(7), Bottom: 1},
					CornerRadius: uiPt(entityPillCapsuleRadius),
					Overflow:     core.Hidden,
					Background:   p.Fill,
				}
				if isRoom() {
					st.Padding.Left = uiPt(7)
				}
				if props.Selected() {
					st.Background = p.FillStrong
					st.OutlineWidth = 1.5
					st.OutlineColor = p.Accent
				}
				return st
			},
			Children: []core.Node{
				core.Show{
					When: func() bool { return !isRoom() },
					Then: func(avCx *core.Scope) core.Node {
						return a.adwAvatar(
							avCx,
							func() id.ContentURIString { _, _, _, mxc, _ := resolve(); return mxc },
							func() string { _, _, abbr, _, _ := resolve(); return abbr },
							func() int { _, _, _, _, idx := resolve(); return idx },
							uiPt(entityPillAvatarSize),
							uiPt(entityPillCapsuleRadius),
							uiPt(8),
						)
					},
				},
				core.Text{
					ContentFunc: func() string {
						_, name, _, _, _ := resolve()
						return name
					},
					MaxLines: 1,
					StyleFunc: func() core.Style {
						p := a.roles()
						color := p.Text
						if isRoom() {
							color = p.Accent
						}
						return core.Style{
							FlexShrink: core.Shrink(1),
							MinWidth:   core.Pt(0),
							MaxWidth:   core.Pt(uiPt(entityPillTextMaxWidth)),
							FontSize:   scalePt(uiPt(13), textScale()),
							LineHeight: max(uiPt(16), scalePt(uiPt(16), textScale())),
							FontWeight: core.FontWeightSemibold,
							Color:      color,
						}
					},
				},
			},
		}
	}
}

func (a *App) richRoomMentionNodeView(textScale func() float32) richeditor.NodeView {
	return func(cx *core.Scope, props richeditor.NodeProps) core.Node {
		resolve := func() resolvedRoomPill {
			n := props.Node()
			if n == nil {
				return resolvedRoomPill{}
			}
			return a.resolveRoomTarget(n.AttrStr("target"), n.AttrStr("label"))
		}
		return core.View{
			TestID: "rich-editor-room-mention",
			StyleFunc: func() core.Style {
				p := a.roles()
				r := resolve()
				radius := uiPt(entityPillCapsuleRadius)
				if r.isSpace {
					radius = uiPt(entityPillSpaceRadius)
				}
				st := core.Style{
					Direction:    core.Row,
					AlignItems:   core.AlignCenter,
					Gap:          uiPt(4),
					MaxWidth:     core.Pt(uiPt(entityPillMaxWidth)),
					Padding:      core.Edges{Left: uiPt(3), Top: 1, Right: uiPt(7), Bottom: 1},
					CornerRadius: radius,
					Overflow:     core.Hidden,
					Background:   p.Fill,
				}
				if props.Selected() {
					st.Background = p.FillStrong
					st.OutlineWidth = 1.5
					st.OutlineColor = p.Accent
				}
				return st
			},
			Children: []core.Node{
				core.Show{
					When: func() bool { return resolve().known },
					Then: func(avCx *core.Scope) core.Node {
						r := resolve()
						radius := uiPt(entityPillCapsuleRadius)
						if r.isSpace {
							radius = uiPt(spacePillAvatarRadius)
						}
						return a.adwAvatar(
							avCx,
							func() id.ContentURIString { return resolve().mxc },
							func() string { return resolve().abbr },
							func() int { return resolve().colorIdx },
							uiPt(entityPillAvatarSize),
							radius,
							uiPt(8),
						)
					},
					Else: func(*core.Scope) core.Node {
						return core.View{
							StyleFunc: func() core.Style {
								return core.Style{
									Width:          core.Pt(uiPt(entityPillAvatarSize)),
									Height:         core.Pt(uiPt(entityPillAvatarSize)),
									CornerRadius:   uiPt(entityPillCapsuleRadius),
									Background:     a.roles().FillStrong,
									AlignItems:     core.AlignCenter,
									JustifyContent: core.JustifyCenter,
								}
							},
							Children: []core.Node{
								core.Icon{
									SVG: lucide.Hash(),
									StyleFunc: func() core.Style {
										return core.Style{FontSize: uiPt(10), Color: a.roles().TextSecondary}
									},
								},
							},
						}
					},
				},
				core.Text{
					ContentFunc: func() string { return resolve().name },
					MaxLines:    1,
					StyleFunc: func() core.Style {
						return core.Style{
							FlexShrink: core.Shrink(1),
							MinWidth:   core.Pt(0),
							MaxWidth:   core.Pt(uiPt(entityPillTextMaxWidth)),
							FontSize:   scalePt(uiPt(13), textScale()),
							LineHeight: max(uiPt(16), scalePt(uiPt(16), textScale())),
							FontWeight: core.FontWeightSemibold,
							Color:      a.roles().Text,
						}
					},
				},
			},
		}
	}
}

func (a *App) richCustomEmoteNodeView(textScale func() float32, lineHeight func() core.Points) richeditor.NodeView {
	return func(cx *core.Scope, props richeditor.NodeProps) core.Node {
		srcFn := func() id.ContentURIString {
			n := props.Node()
			if n == nil {
				return ""
			}
			raw := n.AttrStr("src")
			if !mxrich.IsValidMXC(raw) {
				return ""
			}
			return id.ContentURIString(raw)
		}
		shortcodeFn := func() string {
			n := props.Node()
			if n == nil {
				return ""
			}
			sc := strings.Trim(strings.TrimSpace(n.AttrStr("shortcode")), ":")
			if sc == "" {
				sc = strings.TrimSpace(n.AttrStr("alt"))
			}
			if sc == "" {
				return ":emote:"
			}
			return ":" + sc + ":"
		}
		picture := a.trackMedia(cx, func() media.Ref {
			mxc := srcFn()
			if mxc == "" {
				return media.Ref{}
			}
			return media.Ref{MXC: mxc, Use: media.Emoji, Size: customEmojiThumbMaxEdge}
		}, nil)
		fallback := func(*core.Scope) core.Node {
			return core.Text{
				ContentFunc: shortcodeFn,
				MaxLines:    1,
				StyleFunc: func() core.Style {
					return core.Style{
						FontSize: scalePt(uiPt(12), textScale()),
						Color:    a.roles().TextSecondary,
					}
				},
			}
		}
		return core.View{
			TestID:  "rich-editor-emote",
			Tooltip: a.tooltipFunc(shortcodeFn),
			StyleFunc: func() core.Style {
				p := a.roles()
				edge := lineHeight()
				if edge <= 0 {
					edge = scalePt(uiPt(20), textScale())
				}
				st := core.Style{
					Width:          core.Pt(edge),
					Height:         core.Pt(edge),
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					CornerRadius:   uiPt(4),
				}
				if props.Selected() {
					st.OutlineWidth = 1.5
					st.OutlineColor = p.Accent
				}
				return st
			},
			Children: []core.Node{
				picture.View(mediaViewSpec{
					Fit:         core.Contain,
					Style:       fillBox,
					Failed:      fallback,
					Placeholder: fallback,
				}),
			},
		}
	}
}
