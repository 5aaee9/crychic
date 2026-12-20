// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"fmt"
	"image"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/state"
)

const (
	callGridGap        core.Points = 10
	callStagePadX      core.Points = 16
	callStagePadY      core.Points = 6
	callMinTileW       core.Points = 132
	callMinTileH       core.Points = 96
	callFilmstripH     core.Points = 84
	callFilmstripTileW core.Points = 132
	callFilmstripTileH core.Points = 76
)

type callTileKind uint8

const (
	callTileParticipant callTileKind = iota
	callTileCamera
	callTileScreen
)

// callTile is one visual cell on the call stage.
// A member with both camera and screen share produces one camera tile and one
// screen tile so either can be pinned or spotlighted independently.
type callTile struct {
	ID         string
	Kind       callTileKind
	MemberID   string
	UserID     id.UserID
	Name       string
	AvatarMXC  id.ContentURIString
	ColorIdx   int
	Own        bool
	AudioMuted bool
	Stream     state.CallStream
}

// buildCallTiles turns room call members and active media streams into stable stage tiles.
func buildCallTiles(
	rc state.RoomCall,
	st state.ActiveCall,
	selfUser id.UserID,
	selfName string,
	selfAvatar id.ContentURIString,
) []callTile {
	camByMember := make(map[string]state.CallStream)
	var screenStreams []state.CallStream
	for _, s := range st.Streams {
		if s.Muted {
			continue
		}
		switch s.Kind {
		case state.CallStreamCamera:
			if _, exists := camByMember[s.MemberID]; !exists {
				camByMember[s.MemberID] = s
			}
		case state.CallStreamScreen:
			screenStreams = append(screenStreams, s)
		}
	}

	tiles := make([]callTile, 0, len(rc.Participants)+len(screenStreams)+1)
	byMember := make(map[string]state.CallParticipant, len(rc.Participants))
	hasLocal := false

	for _, p := range rc.Participants {
		byMember[p.MemberID] = p
		isLocal := (st.LocalMemberID != "" && p.MemberID == st.LocalMemberID) || (st.LocalMemberID == "" && p.Own)
		if isLocal {
			hasLocal = true
		}
		muted := p.AudioMuted
		if isLocal {
			muted = st.Muted
		}
		t := callTile{
			ID:         "member:" + p.MemberID,
			Kind:       callTileParticipant,
			MemberID:   p.MemberID,
			UserID:     p.UserID,
			Name:       p.Name,
			AvatarMXC:  p.AvatarMXC,
			ColorIdx:   p.ColorIdx,
			Own:        isLocal || p.Own,
			AudioMuted: muted,
		}
		if cam, ok := camByMember[p.MemberID]; ok {
			t.Kind = callTileCamera
			t.Stream = cam
		}
		tiles = append(tiles, t)
	}

	// While connecting before room state sync arrives, keep the local user visible.
	if st.Active() && !hasLocal {
		localID := st.LocalMemberID
		if localID == "" {
			localID = "local"
		}
		name := selfName
		if name == "" && selfUser != "" {
			name = string(selfUser)
		}
		t := callTile{
			ID:         "member:" + localID,
			Kind:       callTileParticipant,
			MemberID:   localID,
			UserID:     selfUser,
			Name:       name,
			AvatarMXC:  selfAvatar,
			ColorIdx:   state.ColorIndexFor(string(selfUser)),
			Own:        true,
			AudioMuted: st.Muted,
		}
		if cam, ok := camByMember[localID]; ok {
			t.Kind = callTileCamera
			t.Stream = cam
		}
		tiles = append(tiles, t)
	}

	for _, s := range screenStreams {
		p, ok := byMember[s.MemberID]
		name := p.Name
		if !ok {
			if s.MemberID == st.LocalMemberID {
				name = selfName
			}
			if name == "" {
				name = s.MemberID
			}
		}
		tiles = append(tiles, callTile{
			ID:        "stream:" + s.ID,
			Kind:      callTileScreen,
			MemberID:  s.MemberID,
			UserID:    p.UserID,
			Name:      name,
			AvatarMXC: p.AvatarMXC,
			ColorIdx:  p.ColorIdx,
			Own:       p.Own || (st.LocalMemberID != "" && s.MemberID == st.LocalMemberID),
			Stream:    s,
		})
	}
	return tiles
}

// resolveCallSpotlight picks the tile that should occupy the spotlight pane,
// or nil when the stage should render in grid/audio presence mode. An
// automatic screen-share pick stays on current while that tile remains, so
// feed reordering cannot move the spotlight between two shares.
func resolveCallSpotlight(tiles []callTile, layout callLayoutMode, pinnedID, current string) *callTile {
	if len(tiles) == 0 {
		return nil
	}
	if pinnedID != "" {
		for i := range tiles {
			if tiles[i].ID == pinnedID {
				return &tiles[i]
			}
		}
	}
	if layout == callLayoutGrid {
		return nil
	}
	// Auto-spotlight any active screen share even when layout is Auto.
	for i := range tiles {
		if tiles[i].Kind == callTileScreen && tiles[i].ID == current {
			return &tiles[i]
		}
	}
	for i := range tiles {
		if tiles[i].Kind == callTileScreen {
			return &tiles[i]
		}
	}
	if layout == callLayoutSpotlight {
		return &tiles[0]
	}
	return nil
}

// computeCallGrid returns optimal column count and tile dimensions for video or
// mixed-media tiles inside a container of size (width, height).
func computeCallGrid(count int, width, height core.Points, hasVideo bool) (cols int, tileW, tileH core.Points) {
	if count <= 0 {
		return 1, uiPt(callMinTileW), uiPt(callMinTileH)
	}
	availW := width - uiPt(2*callStagePadX)
	if availW < uiPt(callMinTileW) {
		availW = uiPt(callMinTileW)
	}
	availH := height - uiPt(2*callStagePadY)
	if availH < uiPt(callMinTileH) {
		availH = uiPt(callMinTileH)
	}

	maxCols := int((availW + uiPt(callGridGap)) / uiPt(callMinTileW+callGridGap))
	if maxCols < 1 {
		maxCols = 1
	}
	if maxCols > count {
		maxCols = count
	}

	bestCols := 1
	bestW, bestH := uiPt(callMinTileW), uiPt(callMinTileH)
	bestScore := -1.0

	maxRatio := 1.65
	if hasVideo {
		maxRatio = 16.0 / 9.0
	}

	for c := 1; c <= maxCols; c++ {
		rows := (count + c - 1) / c
		w := core.Points(math.Floor(float64(availW-core.Points(c-1)*uiPt(callGridGap)) / float64(c)))
		h := core.Points(math.Floor(float64(availH-core.Points(rows-1)*uiPt(callGridGap)) / float64(rows)))
		fitsVertically := h >= uiPt(callMinTileH)
		if h < uiPt(callMinTileH) {
			h = uiPt(callMinTileH)
		}
		if maxH := core.Points(math.Floor(float64(w) * 0.78)); h > maxH && maxH >= uiPt(callMinTileH) {
			h = maxH
		}
		if maxW := core.Points(math.Floor(float64(h) * maxRatio)); w > maxW && maxW >= uiPt(callMinTileW) {
			w = maxW
		}
		if count == 1 && !hasVideo && w > uiPt(340) {
			w = uiPt(340)
			if h > uiPt(220) {
				h = uiPt(220)
			}
		}
		score := float64(w * h)
		if fitsVertically {
			score += 1e9
		}
		if score > bestScore {
			bestScore = score
			bestCols = c
			bestW = w
			bestH = h
		}
	}
	return bestCols, bestW, bestH
}

func (a *App) activeRoomCallTiles(roomID id.RoomID) []callTile {
	rc := a.roomCall(roomID)
	st := a.activeCall.Get()
	var selfUser id.UserID
	var selfName string
	var selfAvatar id.ContentURIString
	if a.store != nil {
		a.store.WithRLock(func(s *state.Store) {
			selfUser = s.Account.UserID
			selfName = s.Account.DisplayName
			selfAvatar = s.Account.AvatarMXC
		})
	}
	return buildCallTiles(rc, st, selfUser, selfName, selfAvatar)
}

func (a *App) renderCallStreamSurface(cx *core.Scope, stream state.CallStream) core.Node {
	if a.calls != nil {
		notify := make(chan struct{}, 1)
		read, release := a.calls.WatchVideo(stream.ID, notify)
		if read != nil {
			frame := core.NewSignal[*image.RGBA](cx, read())
			done := make(chan struct{})
			cx.Cleanup(func() { close(done); release() })
			go func() {
				for {
					select {
					case <-done:
						return
					case <-notify:
						posted := make(chan struct{})
						cx.Post(func() { defer close(posted); frame.Set(read()) })
						select {
						case <-done:
							return
						case <-posted:
						}
					}
				}
			}()
			return core.Image{TestID: "call-stream-surface-" + stream.ID, SourceFunc: func() core.ImageSource { return core.ImageSource{Pixels: frame.Get(), Frozen: true} }, ResizeMode: core.Contain, Style: core.Style{Width: core.Pct(100), Height: core.Pct(100)}}
		}
	}
	icon := lucide.Video
	if stream.Kind == state.CallStreamScreen {
		icon = lucide.Monitor
	}
	return core.View{
		TestID: "call-stream-surface-" + stream.ID,
		StyleFunc: func() core.Style {
			return core.Style{
				Width:          core.Pct(100),
				Height:         core.Pct(100),
				Background:     a.roles().Rail,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				Gap:            uiPt(6),
			}
		},
		Children: []core.Node{
			core.Icon{
				SVG:       icon(),
				StyleFunc: func() core.Style { return core.Style{FontSize: uiPt(26), Color: a.roles().TextSecondary} },
			},
			core.Show{
				When: func() bool { return stream.Width > 0 && stream.Height > 0 },
				Then: func(*core.Scope) core.Node {
					return core.Text{
						Content: fmt.Sprintf("%dx%d", stream.Width, stream.Height),
						StyleFunc: func() core.Style {
							return core.Style{FontSize: uiPt(11.5), Color: a.roles().TextMuted}
						},
					}
				},
			},
		},
	}
}

func (a *App) callStageHeader(cx *core.Scope, roomID func() id.RoomID, tiles func() []callTile) core.Node {
	showLayoutToggle := func() bool {
		return len(tiles()) > 1 && (a.activeCall.Get().HasVideoStreams() || a.callPinnedTile.Get() != "" || a.callLayout.Get() == callLayoutSpotlight)
	}
	return core.View{
		StyleFunc: func() core.Style {
			return core.Style{
				Height:         core.Pt(uiPt(34)),
				FlexShrink:     core.NoShrink,
				Direction:      core.Row,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifySpaceBetween,
				Padding:        edgesXY(uiPt(14), 0),
				Gap:            uiPt(8),
			}
		},
		Children: []core.Node{
			// Quiet status line: permanent signal button + duration + member count + optional notices.
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(8), FlexGrow: 1, MinWidth: core.Pt(0)},
				Children: []core.Node{
					a.callStatsButton(cx, core.PlaceBottom, core.AlignStart, "call-stage-stats"),
					core.Text{
						TestID:      "call-stage-status",
						ContentFunc: func() string { return a.callStatusText(locales.For(cx)) },
						MaxLines:    1,
						StyleFunc: func() core.Style {
							return core.Style{FontSize: uiPt(12.5), FontWeight: core.FontWeightMedium, Color: a.roles().TextSecondary, FlexShrink: core.NoShrink}
						},
					},
					core.Text{
						ContentFunc: func() string {
							n := len(a.roomCall(roomID()).Participants)
							if n == 0 {
								n = len(tiles())
							}
							return locales.CallMembers(cx, n)
						},
						MaxLines: 1,
						StyleFunc: func() core.Style {
							return core.Style{FontSize: uiPt(12), Color: a.roles().TextMuted, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}
						},
					},
					a.callNoticesButton(cx, "call-stage-notices"),
				},
			},
			// Right stage view controls: .flat 32x32 buttons matching the room header.
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(2), FlexShrink: core.NoShrink},
				Children: []core.Node{
					core.Show{
						When: showLayoutToggle,
						Then: func(cx *core.Scope) core.Node {
							isSpotlight := func() bool {
								return resolveCallSpotlight(tiles(), a.callLayout.Get(), a.callPinnedTile.Get(), "") != nil
							}
							btn := a.adwIconButtonFunc(cx,
								func() *core.SVG {
									if isSpotlight() {
										return lucide.LayoutGrid()
									}
									return lucide.LayoutPanelTop()
								},
								func() string {
									if isSpotlight() {
										return locales.CallLayoutGrid(cx)
									}
									return locales.CallLayoutSpotlight(cx)
								},
								nil,
								func() { a.toggleCallLayout(tiles()) },
							)
							btn.TestID = "call-stage-layout-toggle"
							return btn
						},
					},
					func() core.Node {
						expanded := func() bool { return a.callStage.Get() == callStageExpanded }
						btn := a.adwIconButtonFunc(cx,
							func() *core.SVG {
								if expanded() {
									return lucide.Minimize2()
								}
								return lucide.Maximize2()
							},
							func() string {
								if expanded() {
									return locales.CallRestoreStage(cx)
								}
								return locales.CallExpandStage(cx)
							},
							expanded,
							a.toggleExpandCallStage,
						)
						btn.TestID = "call-stage-expand"
						return btn
					}(),
					func() core.Node {
						btn := a.adwIconButtonFunc(cx,
							lucide.ChevronUp,
							func() string { return locales.CallHideStage(cx) },
							nil,
							func() { a.callStage.Set(callStageCollapsed) },
						)
						btn.TestID = "call-stage-collapse"
						return btn
					}(),
				},
			},
		},
	}
}

func (a *App) callTileDisplayName(cx *core.Scope, t callTile) string {
	name := t.Name
	if t.Own && name != "" {
		name = name + " (" + locales.CallYou(cx) + ")"
	}
	if t.Kind == callTileScreen {
		return name + " · " + locales.CallScreenShareBadge(cx)
	}
	return name
}

// callAudioParticipantView renders a borderless, card-free voice presence item:
// circular avatar with accent speaking ring, clean name underneath, and inline
// monochrome muted indicator.
func (a *App) callAudioParticipantView(cx *core.Scope, item func() callTile, dense func() bool) core.Node {
	level := speakingRing(cx, func() bool {
		return a.activeCall.Get().Speaking[item().MemberID]
	})
	tileLabel := func() string { return a.callTileDisplayName(cx, item()) }

	user := func() id.UserID { return item().UserID }
	return a.callPeerAudioMenu(cx, user, core.Untracked(cx, item).Own, nil, core.View{
		TestID:    "call-tile-" + core.Untracked(cx, item).ID,
		LabelFunc: tileLabel,
		OnPress: func(e core.PressEvent) {
			t := item()
			if e.Clicks == 2 {
				a.toggleExpandCallStage()
				return
			}
			a.togglePinCallTile(t.ID)
		},
		StyleFunc: func() core.Style {
			return core.Style{
				Direction:      core.Column,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				Gap:            uiPt(6),
				Padding:        edgesXY(uiPt(10), uiPt(6)),
				CornerRadius:   uiPt(10),
				Cursor:         core.CursorPointer,
				Hover:          &core.Style{Background: a.roles().Hover},
			}
		},
		Children: []core.Node{
			core.View{
				StyleFunc: func() core.Style {
					ring := core.Interpolate(level, core.Interpolation{
						Input:  []float64{0, 1},
						Colors: []core.Color{core.Transparent, a.roles().Accent},
					})
					return core.Style{
						CornerRadius: uiPt(999),
						BorderWidth:  uiPt(2.5),
						Padding:      core.All(uiPt(2)),
						Animated:     &core.AnimatedStyle{BorderColor: ring},
					}
				},
				Children: []core.Node{
					core.Show{
						When: dense,
						Then: func(cx *core.Scope) core.Node {
							return a.adwAvatar(cx,
								func() id.ContentURIString { return item().AvatarMXC },
								func() string { return state.AbbrFor(item().Name) },
								func() int { return item().ColorIdx },
								uiPt(44), uiPt(999), uiPt(16))
						},
						Else: func(cx *core.Scope) core.Node {
							return a.adwAvatar(cx,
								func() id.ContentURIString { return item().AvatarMXC },
								func() string { return state.AbbrFor(item().Name) },
								func() int { return item().ColorIdx },
								uiPt(56), uiPt(999), uiPt(20))
						},
					},
				},
			},
			core.View{
				Style: core.Style{
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					Gap:            uiPt(4),
					MaxWidth:       core.Pt(uiPt(124)),
				},
				Children: []core.Node{
					core.Text{
						ContentFunc: tileLabel,
						MaxLines:    1,
						StyleFunc: func() core.Style {
							return core.Style{
								FontSize:   uiPt(12.5),
								FontWeight: core.FontWeightMedium,
								Color:      a.roles().Text,
								FlexShrink: core.Shrink(1),
								MinWidth:   core.Pt(0),
							}
						},
					},
					core.Show{
						When: func() bool { return item().AudioMuted },
						Then: func(*core.Scope) core.Node {
							return core.Icon{
								SVG: lucide.MicOff(),
								StyleFunc: func() core.Style {
									return core.Style{FontSize: uiPt(12), Color: a.roles().TextMuted, FlexShrink: core.NoShrink}
								},
							}
						},
					},
					a.callPeerMutedIcon(cx, user, uiPt(12)),
					a.callReceiveHealthIcon(cx, func() string { return item().MemberID }, uiPt(12)),
				},
			},
		},
	})
}

// callMediaTileView renders a borderless rounded surface for video, screen share,
// spotlight, or filmstrip tiles.
func (a *App) callMediaTileView(cx *core.Scope, item func() callTile, style func() core.Style, compact bool) core.Node {
	hovered := core.NewSignal(cx, false)
	level := speakingRing(cx, func() bool {
		t := item()
		return t.Kind != callTileScreen && a.activeCall.Get().Speaking[t.MemberID]
	})
	isPinned := func() bool {
		id := item().ID
		return id != "" && a.callPinnedTile.Get() == id
	}
	tileLabel := func() string { return a.callTileDisplayName(cx, item()) }
	streamID := core.NewMemo(cx, func() string {
		if t := item(); t.Kind == callTileCamera || t.Kind == callTileScreen {
			return t.Stream.ID
		}
		return ""
	})

	avatarSize := uiPt(core.Points(54))
	avatarFont := uiPt(core.Points(20))
	if compact {
		avatarSize = uiPt(34)
		avatarFont = uiPt(13)
	}

	user := func() id.UserID { return item().UserID }
	t0 := core.Untracked(cx, item)
	return a.callPeerAudioMenu(cx, user, t0.Own || t0.Kind == callTileScreen, style, core.View{
		TestID:    "call-tile-" + t0.ID,
		LabelFunc: tileLabel,
		OnMouseEnter: func(core.MouseEvent) {
			hovered.Set(true)
		},
		OnMouseLeave: func(core.MouseEvent) {
			hovered.Set(false)
		},
		OnPress: func(e core.PressEvent) {
			t := item()
			if e.Clicks == 2 {
				a.toggleExpandCallStage()
				return
			}
			a.togglePinCallTile(t.ID)
		},
		StyleFunc: func() core.Style {
			p := a.roles()
			st := style()
			st.Position = core.Relative
			st.Overflow = core.Hidden
			st.CornerRadius = uiPt(10)
			st.Background = p.Fill
			if item().Kind == callTileCamera || item().Kind == callTileScreen {
				st.Background = p.Rail
			}
			st.AlignItems = core.AlignCenter
			st.JustifyContent = core.JustifyCenter
			st.Cursor = core.CursorPointer
			return st
		},
		Children: []core.Node{
			// Rebuild when the tile's stream changes so the surface never
			// keeps watching the previous stream.
			core.Dynamic(func(cx *core.Scope) core.Node {
				if streamID.Get() != "" {
					return a.renderCallStreamSurface(cx, core.Untracked(cx, item).Stream)
				}
				return core.View{
					StyleFunc: func() core.Style {
						ring := core.Interpolate(level, core.Interpolation{
							Input:  []float64{0, 1},
							Colors: []core.Color{core.Transparent, a.roles().Accent},
						})
						return core.Style{
							CornerRadius: uiPt(999),
							BorderWidth:  uiPt(2.5),
							Padding:      core.All(uiPt(2)),
							Animated:     &core.AnimatedStyle{BorderColor: ring},
						}
					},
					Children: []core.Node{
						a.adwAvatar(cx,
							func() id.ContentURIString { return item().AvatarMXC },
							func() string { return state.AbbrFor(item().Name) },
							func() int { return item().ColorIdx },
							avatarSize, uiPt(999), avatarFont),
					},
				}
			}),
			// Subtle borderless label overlay at bottom of media tile.
			core.View{
				Style: core.Style{
					Position:       core.Absolute,
					Left:           core.Pt(uiPt(8)),
					Right:          core.Pt(uiPt(8)),
					Bottom:         core.Pt(uiPt(8)),
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					Gap:            uiPt(6),
				},
				Children: []core.Node{
					core.View{
						StyleFunc: func() core.Style {
							return core.Style{
								Direction:    core.Row,
								AlignItems:   core.AlignCenter,
								Gap:          uiPt(5),
								Padding:      edgesXY(uiPt(8), uiPt(3)),
								CornerRadius: uiPt(6),
								Background:   a.roles().Popover,
								FlexShrink:   core.Shrink(1),
								MinWidth:     core.Pt(0),
							}
						},
						Children: []core.Node{
							core.Show{
								When: func() bool { return item().Kind == callTileScreen },
								Then: func(*core.Scope) core.Node {
									return core.Icon{
										SVG: lucide.Monitor(),
										StyleFunc: func() core.Style {
											return core.Style{FontSize: uiPt(12), Color: a.roles().TextSecondary, FlexShrink: core.NoShrink}
										},
									}
								},
							},
							core.Text{
								ContentFunc: tileLabel,
								MaxLines:    1,
								StyleFunc: func() core.Style {
									return core.Style{
										FontSize:   uiPt(12),
										FontWeight: core.FontWeightMedium,
										Color:      a.roles().Text,
										FlexShrink: core.Shrink(1),
										MinWidth:   core.Pt(0),
									}
								},
							},
							core.Show{
								When: func() bool { return item().AudioMuted && item().Kind != callTileScreen },
								Then: func(*core.Scope) core.Node {
									return core.Icon{
										SVG: lucide.MicOff(),
										StyleFunc: func() core.Style {
											return core.Style{FontSize: uiPt(12), Color: a.roles().TextSecondary, FlexShrink: core.NoShrink}
										},
									}
								},
							},
							a.callPeerMutedIcon(cx, user, uiPt(12)),
							a.callReceiveHealthIcon(cx, func() string {
								if t := item(); t.Kind != callTileScreen {
									return t.MemberID
								}
								return ""
							}, uiPt(12)),
						},
					},
					core.Show{
						When: func() bool { return hovered.Get() || isPinned() },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								LabelFunc: func() string {
									if isPinned() {
										return locales.CallUnpin(cx)
									}
									return locales.CallPin(cx)
								},
								Tooltip: a.tooltipFunc(func() string {
									if isPinned() {
										return locales.CallUnpin(cx)
									}
									return locales.CallPin(cx)
								}),
								OnPress: func(core.PressEvent) { a.togglePinCallTile(item().ID) },
								StyleFunc: func() core.Style {
									p := a.roles()
									bg := p.Popover
									if isPinned() {
										bg = p.Active
									}
									return core.Style{
										Width:          core.Pt(uiPt(24)),
										Height:         core.Pt(uiPt(24)),
										CornerRadius:   uiPt(6),
										Background:     bg,
										AlignItems:     core.AlignCenter,
										JustifyContent: core.JustifyCenter,
										FlexShrink:     core.NoShrink,
										Hover:          &core.Style{Background: p.Hover},
									}
								},
								Children: []core.Node{
									core.Icon{
										SVGFunc: func() *core.SVG {
											if isPinned() {
												return lucide.PinOff()
											}
											return lucide.Pin()
										},
										StyleFunc: func() core.Style { return core.Style{FontSize: uiPt(12), Color: a.roles().TextSecondary} },
									},
								},
							}
						},
					},
				},
			},
		},
	})
}

// roomCallStage renders the active call's interactive stage inside its room.
func (a *App) roomCallStage(cx *core.Scope) core.Node {
	roomID := a.selectedRoom.Get
	canvasSize := core.NewSignal(cx, core.Size{Width: uiPt(640), Height: uiPt(120)})

	return core.Show{
		When: func() bool { return a.callStageVisible(roomID()) },
		Then: func(cx *core.Scope) core.Node {
			tilesMemo := core.NewMemoFunc(cx, func() []callTile {
				return a.activeRoomCallTiles(roomID())
			}, slices.Equal[[]callTile])

			var lastSpotlight string
			spotlightID := core.NewMemo(cx, func() string {
				sp := resolveCallSpotlight(tilesMemo.Get(), a.callLayout.Get(), a.callPinnedTile.Get(), lastSpotlight)
				lastSpotlight = ""
				if sp != nil {
					lastSpotlight = sp.ID
				}
				return lastSpotlight
			})

			spotlightTile := func() callTile {
				id := spotlightID.Get()
				for _, t := range tilesMemo.Get() {
					if t.ID == id {
						return t
					}
				}
				ts := tilesMemo.Get()
				if len(ts) > 0 {
					return ts[0]
				}
				return callTile{}
			}

			filmstripTiles := core.NewMemoFunc(cx, func() []callTile {
				spID := spotlightID.Get()
				if spID == "" {
					return nil
				}
				ts := tilesMemo.Get()
				out := make([]callTile, 0, len(ts))
				for _, t := range ts {
					if t.ID != spID {
						out = append(out, t)
					}
				}
				return out
			}, slices.Equal[[]callTile])

			type callGridSize struct{ w, h core.Points }
			gridDims := core.NewMemo(cx, func() callGridSize {
				sz := canvasSize.Get()
				_, w, h := computeCallGrid(len(tilesMemo.Get()), sz.Width, sz.Height, a.activeCall.Get().HasVideoStreams())
				return callGridSize{w: w, h: h}
			})

			hasVideo := func() bool { return a.activeCall.Get().HasVideoStreams() }
			denseAudio := func() bool { return len(tilesMemo.Get()) > 4 }

			return core.View{
				TestID: "call-stage",
				StyleFunc: func() core.Style {
					p := a.roles()
					st := core.Style{
						Direction:   core.Column,
						Background:  p.Sidebar,
						Borders:     core.Edges{Bottom: 1},
						BorderColor: p.Hairline,
						Overflow:    core.Hidden,
					}
					if a.callStage.Get() == callStageExpanded {
						st.FlexGrow = 1
						st.MinHeight = core.Pt(0)
						st.Borders = core.Edges{}
					} else {
						st.FlexShrink = core.NoShrink
						st.Height = core.Pt(a.clampedCallStageHeight(cx))
					}
					return st
				},
				Children: []core.Node{
					a.callStageHeader(cx, roomID, tilesMemo.Get),
					// Stage canvas: Spotlight+Filmstrip, Video Grid, or Light Audio Presence.
					core.View{
						OnLayout: func(b core.Bounds) {
							if b.Size.Width > 0 && b.Size.Height > 0 {
								cur := canvasSize.GetUntracked()
								if math.Abs(float64(cur.Width-b.Size.Width)) >= 1 || math.Abs(float64(cur.Height-b.Size.Height)) >= 1 {
									canvasSize.Set(b.Size)
								}
							}
						},
						Style: core.Style{
							FlexGrow:  1,
							MinHeight: core.Pt(0),
							Direction: core.Column,
							Overflow:  core.Hidden,
						},
						Children: []core.Node{
							core.Show{
								When: func() bool { return spotlightID.Get() != "" },
								Then: func(cx *core.Scope) core.Node {
									return core.View{
										TestID: "call-stage-spotlight",
										Style: core.Style{
											FlexGrow:  1,
											MinHeight: core.Pt(0),
											Direction: core.Column,
											Padding:   edgesXY(uiPt(callStagePadX), uiPt(4)),
											Gap:       uiPt(8),
										},
										Children: []core.Node{
											core.View{
												Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), Width: core.Pct(100)},
												Children: []core.Node{
													// Remount when the spotlight moves to another tile so
													// nothing from the previous tile carries over.
													core.Dynamic(func(cx *core.Scope) core.Node {
														spotlightID.Get()
														return a.callMediaTileView(cx, spotlightTile, func() core.Style {
															return core.Style{Width: core.Pct(100), Height: core.Pct(100)}
														}, false)
													}),
												},
											},
											core.Show{
												When: func() bool { return len(filmstripTiles.Get()) > 0 },
												Then: func(cx *core.Scope) core.Node {
													return core.Scroll{
														TestID:        "call-stage-filmstrip",
														Horizontal:    true,
														HideIndicator: true,
														Style:         core.Style{Height: core.Pt(uiPt(callFilmstripH)), FlexShrink: core.NoShrink, Width: core.Pct(100)},
														Children: []core.Node{
															core.View{
																Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(8), Height: core.Pt(uiPt(callFilmstripH)), FlexShrink: core.NoShrink},
																Children: []core.Node{
																	core.Each(filmstripTiles.Get, func(t callTile) string { return t.ID },
																		func(cx *core.Scope, item func() callTile, _ func() int) core.Node {
																			return a.callMediaTileView(cx, item, func() core.Style {
																				return core.Style{
																					Width:      core.Pt(uiPt(callFilmstripTileW)),
																					Height:     core.Pt(uiPt(callFilmstripTileH)),
																					FlexShrink: core.NoShrink,
																				}
																			}, true)
																		}),
																},
															},
														},
													}
												},
											},
										},
									}
								},
								Else: func(cx *core.Scope) core.Node {
									return core.Show{
										When: hasVideo,
										Then: func(cx *core.Scope) core.Node {
											return core.Scroll{
												TestID: "call-stage-grid",
												Style:  core.Style{FlexGrow: 1, MinHeight: core.Pt(0), Width: core.Pct(100)},
												Children: []core.Node{
													core.View{
														Style: core.Style{
															Direction:      core.Row,
															Wrap:           core.Wrap,
															JustifyContent: core.JustifyCenter,
															AlignItems:     core.AlignCenter,
															AlignContent:   core.AlignCenter,
															Gap:            uiPt(callGridGap),
															Padding:        edgesXY(uiPt(callStagePadX), uiPt(callStagePadY)),
															MinHeight:      core.Pct(100),
														},
														Children: []core.Node{
															core.Each(tilesMemo.Get, func(t callTile) string { return t.ID },
																func(cx *core.Scope, item func() callTile, _ func() int) core.Node {
																	return a.callMediaTileView(cx, item, func() core.Style {
																		d := gridDims.Get()
																		return core.Style{
																			Width:      core.Pt(d.w),
																			Height:     core.Pt(d.h),
																			FlexShrink: core.NoShrink,
																		}
																	}, false)
																}),
														},
													},
												},
											}
										},
										Else: func(cx *core.Scope) core.Node {
											return core.Scroll{
												TestID: "call-stage-grid",
												Style:  core.Style{FlexGrow: 1, MinHeight: core.Pt(0), Width: core.Pct(100)},
												Children: []core.Node{
													core.View{
														Style: core.Style{
															Direction:      core.Row,
															Wrap:           core.Wrap,
															JustifyContent: core.JustifyCenter,
															AlignItems:     core.AlignCenter,
															AlignContent:   core.AlignCenter,
															ColumnGap:      uiPt(20),
															RowGap:         uiPt(12),
															Padding:        edgesXY(uiPt(callStagePadX), uiPt(4)),
															MinHeight:      core.Pct(100),
														},
														Children: []core.Node{
															core.Each(tilesMemo.Get, func(t callTile) string { return t.ID },
																func(cx *core.Scope, item func() callTile, _ func() int) core.Node {
																	return a.callAudioParticipantView(cx, item, denseAudio)
																}),
														},
													},
												},
											}
										},
									}
								},
							},
						},
					},
					// Integrated flat control bar at the bottom of the stage.
					core.View{
						Style: core.Style{
							FlexShrink:     core.NoShrink,
							Direction:      core.Row,
							JustifyContent: core.JustifyCenter,
							Padding:        core.Edges{Left: uiPt(12), Right: uiPt(12), Top: uiPt(4), Bottom: uiPt(10)},
						},
						Children: []core.Node{
							a.callStageControlBar(cx),
						},
					},
				},
			}
		},
	}
}

// callStageResizeHandle sits between the docked call stage and the chat timeline.
func (a *App) callStageResizeHandle(cx *core.Scope) core.Node {
	var start core.Points
	hovered := core.NewSignal(cx, base.HandleIdle)
	return core.Show{
		When: func() bool {
			return a.callStageVisible(a.selectedRoom.Get()) && a.callStage.Get() == callStageDocked
		},
		Then: func(cx *core.Scope) core.Node {
			return base.ResizeHandle{
				Axis:          base.Vertical,
				Thickness:     uiPt(6),
				Label:         locales.CallResizeStage(cx),
				TestID:        "call-stage-resize",
				OnStateChange: hovered.Set,
				OnDragStart:   func() { start = a.clampedCallStageHeight(cx) },
				OnDragMove:    func(d core.Points) { a.setCallStageHeight(cx, start+d) },
				OnDragEnd:     func(d core.Points) { a.setCallStageHeight(cx, start+d) },
				OnDoublePress: a.resetCallStageHeight,
				StyleFunc: func() core.Style {
					p := a.roles()
					h := core.Points(1)
					bg := p.Hairline
					if st := hovered.Get(); st == base.HandleHovered || st == base.HandleDragging {
						h = uiPt(2)
						bg = p.FillStronger
					}
					return core.Style{
						Width:      core.Pct(100),
						Height:     core.Pt(h),
						Background: bg,
					}
				},
			}
		},
	}
}
