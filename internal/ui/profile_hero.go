// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"math"
	"strings"
	"sync"

	"crychic/internal/matrix/media"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/matrix/mxerr"
	"crychic/internal/state"
	"crychic/internal/theme"
)

// adwMatrixIDHandle renders a Matrix ID or alias under a profile name as one
// freely selectable line, its server part (with the colon) a step dimmer.
func (a *App) adwMatrixIDHandle(uid string) core.Node {
	localpart, server := uid, ""
	if idx := strings.IndexByte(uid, ':'); idx > 0 {
		localpart, server = uid[:idx], uid[idx:]
	}
	spans := []core.Span{{Content: localpart}}
	if server != "" {
		spans = append(spans, core.Span{
			Content:   server,
			StyleFunc: func() core.Style { return core.Style{Color: a.roles().TextSubtle} },
		})
	}
	return core.Text{
		LabelFunc:  func() string { return uid },
		Spans:      spans,
		Selectable: core.SelectableOn,
		MaxLines:   1,
		StyleFunc: func() core.Style {
			return core.Style{MinWidth: core.Pt(0), FontSize: uiPt(13), Color: a.roles().TextMuted}
		},
	}
}

// profileAbout places a bio or topic under a profile's address, set off a
// little from the lines around it.
func (a *App) profileAbout(cx *core.Scope, testID string, body core.Node) core.Node {
	return core.View{
		TestID:   testID,
		Style:    core.Style{MinWidth: core.Pt(0), Margin: core.Edges{Top: uiPt(4), Bottom: uiPt(2)}},
		Children: []core.Node{body},
	}
}

// adwProfileStatusLine renders "status · trailing…" under a profile's bio:
// the user's custom status message, then optional trailing facts (already
// separated, e.g. a member avatar stack and "Encrypted"). Presence sits on
// the address line instead. The line disappears when all parts are empty.
func (a *App) adwProfileStatusLine(status func() string, trailing ...core.Node) core.Node {
	hasStatus := func() bool { return strings.TrimSpace(status()) != "" }
	children := []core.Node{
		core.Show{
			When: hasStatus,
			Then: func(cx *core.Scope) core.Node {
				return core.View{
					Tooltip: a.tooltipFunc(status),
					Style:   core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
					Children: []core.Node{
						core.Text{
							ContentFunc: func() string { return strings.TrimSpace(status()) },
							Selectable:  core.SelectableOn,
							MaxLines:    1,
							StyleFunc: func() core.Style {
								return core.Style{FontSize: uiPt(12), Color: a.roles().TextSecondary}
							},
						},
					},
				}
			},
		},
	}
	if len(trailing) > 0 {
		children = append(children, core.Show{When: hasStatus, Then: func(*core.Scope) core.Node { return a.adwMetaSeparator() }})
		children = append(children, trailing...)
	}
	return core.Show{
		When: func() bool { return len(trailing) > 0 || hasStatus() },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(6), MinWidth: core.Pt(0)},
				Children: children,
			}
		},
	}
}

// presenceLabel names a user's Matrix presence, or "" when it is unknown.
func presenceLabel(cx *core.Scope, p state.PresenceState) string {
	switch p {
	case state.PresenceOnline:
		return locales.DetailsPresenceOnline(cx)
	case state.PresenceUnavailable:
		return locales.DetailsPresenceIdle(cx)
	case state.PresenceOffline:
		return locales.DetailsPresenceOffline(cx)
	default:
		return ""
	}
}

// presenceColor is the indicator color for a user's Matrix presence.
func presenceColor(p theme.Roles, s state.PresenceState) core.Color {
	switch s {
	case state.PresenceOnline:
		return p.Success
	case state.PresenceUnavailable:
		return p.Warning
	default:
		return p.TextMuted
	}
}

// userPresenceLabel and userPresenceDot bind presence helpers to uid.
func (a *App) userPresenceLabel(cx *core.Scope, uid id.UserID) func() string {
	return func() string { return presenceLabel(cx, a.userPresence(uid)) }
}

func (a *App) userPresenceDot(uid id.UserID) func(theme.Roles) core.Color {
	return func(p theme.Roles) core.Color { return presenceColor(p, a.userPresence(uid)) }
}

// adwMetaSeparator is the "·" between items on a profile header meta line.
func (a *App) adwMetaSeparator() core.Node {
	return core.Text{
		Content: "·",
		StyleFunc: func() core.Style {
			return core.Style{FontSize: uiPt(12), Color: a.roles().TextSubtle, FlexShrink: core.NoShrink}
		},
	}
}

// adwMetaText is a short muted fact on a profile header meta line.
func (a *App) adwMetaText(text string) core.Node {
	return core.Text{
		Content:  text,
		MaxLines: 1,
		StyleFunc: func() core.Style {
			return core.Style{FontSize: uiPt(12), Color: a.roles().TextMuted, FlexShrink: core.NoShrink}
		},
	}
}

// adwProfileName is the selectable display name at the top of a profile
// header.
func (a *App) adwProfileName(name func() string) core.Node {
	return core.Text{
		ContentFunc: name,
		Selectable:  core.SelectableOn,
		MaxLines:    2,
		StyleFunc: func() core.Style {
			return core.Style{FontSize: uiPt(17), FontWeight: core.FontWeightBold, Color: a.roles().Text}
		},
	}
}

// adwProfilePronouns renders a profile's pronouns summary in muted text, or
// nothing when it is empty.
func (a *App) adwProfilePronouns(pronouns func() string) core.Node {
	return core.Show{
		When: func() bool { return pronouns != nil && matrix.CleanPronounsSummary(pronouns()) != "" },
		Then: func(cx *core.Scope) core.Node {
			return core.Text{
				TestID:        "profile-pronouns",
				ContentFunc:   func() string { return matrix.CleanPronounsSummary(pronouns()) },
				Selectable:    core.SelectableOn,
				MaxLines:      1,
				EllipsizeMode: core.EllipsizeTail,
				StyleFunc: func() core.Style {
					return core.Style{
						FontSize:   uiPt(14),
						FontWeight: core.FontWeightMedium,
						Color:      a.roles().TextMuted,
						FlexShrink: core.Shrink(1),
						MinWidth:   core.Pt(0),
					}
				},
			}
		},
	}
}

// Profile card geometry. The banner fills the dialog's width at the ratio
// its MSC recommends (3:1 for users, 16:9 for rooms and spaces); the avatar
// overlaps its bottom edge and the name block sits below, like a social
// profile card. As the card scrolls away the banner condenses into a 48pt
// bar: the avatar shrinks and slips behind the banner's lower edge, and the
// name fades into the bar. Everything follows the scroll offset, so there is
// one avatar on screen at all times and no animation runs on its own.
const (
	profileBarHeight   core.Points = 48
	profileAvatarSize  core.Points = 76
	profileAvatarRing  core.Points = 4
	profileAvatarAbove core.Points = 40 // how far the avatar rises into the banner
)

// profileBannerHeight is the banner's height for a card width: 3:1, as
// MSC4427 recommends. Room banners (16:9 in MSC4221) are cropped to it in
// the view only.
func profileBannerHeight(width core.Points) core.Points {
	h := width / 3
	return max(uiPt(core.Points(110)), min(h, uiPt(220)))
}

// profileCard is the shared header of the user, room/space and Settings
// profile views.
type profileCard struct {
	// Banner is the MSC4427/MSC4221 banner; "" shows the logo wall.
	Banner func() id.ContentURIString
	// Seed varies the logo wall per user, room or space.
	Seed string
	// Room shows a room banner's lower part, where its subject usually sits.
	Room bool
	// Avatar is the avatar node, drawn at profileAvatarSize.
	Avatar core.Node
	// AvatarRadius is profileAvatarSize/2 for circles, smaller for spaces.
	AvatarRadius core.Points
	// Meta are the name and meta lines below the avatar.
	Meta []core.Node
	// Trailing sits right of the avatar under the banner, e.g. an edit button.
	Trailing []core.Node
	// OnBanner runs when the banner is pressed: nil keeps it inert. It
	// receives whether a real banner (not the logo wall) is shown.
	OnBanner func(hasBanner bool)
	// BannerTooltip names what pressing the banner does.
	BannerTooltip func() string
	// OnAvatar runs when the avatar is pressed: nil keeps it inert. It
	// receives the avatar's view and how far inside it the picture sits,
	// with its corner radius, for the image viewer to grow it out of.
	OnAvatar func(ref *core.Ref, inset, radius core.Points)
	// AvatarTooltip names what pressing the avatar does.
	AvatarTooltip func() string
	// BannerBusy shows a spinner over the banner, e.g. while uploading.
	BannerBusy func() bool
	// Offset is the scroll view's vertical offset; nil keeps the card still.
	Offset func() core.Points
	// Width is the card's laid-out width, fed back by OnWidth.
	Width func() core.Points
	// OnWidth reports the card's width after layout.
	OnWidth func(core.Points)
	// Inset is the horizontal padding of the content under the banner.
	Inset core.Points
	// Rounded rounds the banner's corners, for cards inside padded pages.
	Rounded bool
}

// profileCollapse returns how far (0..1) the card has collapsed into the
// bar for a scroll offset and banner height.
func profileCollapse(offset, bannerH core.Points) float32 {
	travel := bannerH - uiPt(profileBarHeight)
	if travel <= 0 {
		return 1
	}
	return clamp01(float32(offset / travel))
}

// adwProfileCard renders c. See profileCard.
func (a *App) adwProfileCard(cx *core.Scope, c profileCard) core.Node {
	offset := func() core.Points {
		if c.Offset == nil {
			return 0
		}
		return max(0, c.Offset())
	}
	bannerH := func() core.Points {
		w := uiPt(core.Points(420))
		if c.Width != nil && c.Width() > 0 {
			w = c.Width()
		}
		return profileBannerHeight(w)
	}
	hasBanner := func() bool { return c.Banner != nil && c.Banner() != "" }

	bannerChildren := []core.Node{
		a.profileBannerImage(cx, c.Banner, c.Seed, c.Room),
	}
	if c.BannerBusy != nil {
		bannerChildren = append(bannerChildren, core.Show{
			When: c.BannerBusy,
			Then: func(cx *core.Scope) core.Node {
				return core.View{
					Style: core.Style{
						Position: core.Absolute, Top: core.Pt(0), Left: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0),
						Background: core.RGBA(0x000000, 0.35), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter,
					},
					Children: []core.Node{nsui.Spinner{Size: uiPt(22), LineWidth: uiPt(2.5), Tint: func() core.Color { return core.RGB(0xffffff) }}},
				}
			},
		})
	}
	banner := core.View{
		TestID:  "profile-banner",
		Tooltip: a.profileCardTooltip(c.BannerTooltip),
		OnPress: func(core.PressEvent) {
			if c.OnBanner != nil && (c.BannerBusy == nil || !c.BannerBusy()) {
				c.OnBanner(hasBanner())
			}
		},
		LabelFunc: c.BannerTooltip,
		StyleFunc: func() core.Style {
			st := core.Style{
				Position:   core.Relative,
				Height:     core.Pt(bannerH()),
				Overflow:   core.Hidden,
				Background: a.roles().Card,
			}
			if c.Rounded {
				st.CornerRadius = uiPt(12)
			}
			if c.OnBanner != nil && (hasBanner() || (c.BannerTooltip != nil && c.BannerTooltip() != "")) {
				st.Cursor = core.CursorPointer
			}
			return st
		},
		Children: bannerChildren,
	}

	avatarBox := uiPt(profileAvatarSize + 2*profileAvatarRing)
	avatarRole := core.RoleNone
	if c.OnAvatar != nil {
		avatarRole = core.RoleButton
	}
	avatarRef := &core.Ref{}
	avatar := core.View{
		TestID:    "profile-avatar",
		Ref:       avatarRef,
		Role:      avatarRole,
		LabelFunc: c.AvatarTooltip,
		Tooltip:   a.profileCardTooltip(c.AvatarTooltip),
		OnPress: func(core.PressEvent) {
			if c.OnAvatar != nil {
				c.OnAvatar(avatarRef, uiPt(profileAvatarRing), c.AvatarRadius)
			}
		},
		StyleFunc: func() core.Style {
			// The avatar shrinks toward its bottom edge as the banner condenses;
			// past that the pinned bar covers it as it scrolls on.
			t := profileCollapse(offset(), bannerH())
			p := a.roles()
			st := core.Style{
				Width:           core.Pt(avatarBox),
				Height:          core.Pt(avatarBox),
				CornerRadius:    c.AvatarRadius + uiPt(profileAvatarRing),
				Padding:         core.All(uiPt(profileAvatarRing)),
				Background:      p.Sidebar,
				FlexShrink:      core.NoShrink,
				TransformOrigin: core.ObjectPosition{X: core.PositionAxis{Offset: core.Pct(0)}, Y: core.PositionAxis{Offset: core.Pct(100)}},
				Transform:       core.Transform{Scale: 1 - 0.45*t},
			}
			if c.OnAvatar != nil {
				st.Cursor = core.CursorPointer
				st.Hover = &core.Style{Opacity: core.Alpha(0.85)}
			}
			return st
		},
		Children: []core.Node{c.Avatar},
	}
	avatarRow := core.View{
		Style: core.Style{
			Direction:  core.Row,
			AlignItems: core.AlignEnd,
			Gap:        uiPt(8),
			Margin:     core.Edges{Top: uiPt(-profileAvatarAbove - profileAvatarRing)},
			Padding:    core.Edges{Left: c.Inset - uiPt(profileAvatarRing), Right: c.Inset},
			MinHeight:  core.Pt(avatarBox),
		},
		Children: append([]core.Node{
			avatar,
			core.View{Style: core.Style{FlexGrow: 1}},
		}, c.Trailing...),
	}
	// The name block scrolls as content; the bar takes over the name once
	// it has passed under.
	meta := core.View{
		Style:    core.Style{Gap: uiPt(4), MinWidth: core.Pt(0), Padding: core.Edges{Left: c.Inset, Right: c.Inset, Top: uiPt(8)}},
		Children: c.Meta,
	}

	return core.View{
		OnLayout: func(b core.Bounds) {
			if c.OnWidth != nil {
				c.OnWidth(b.Size.Width)
			}
		},
		Style:    core.Style{MinWidth: core.Pt(0)},
		Children: []core.Node{banner, avatarRow, meta},
	}
}

// profileCardTooltip shows tip over a profile card part while it says something.
func (a *App) profileCardTooltip(tip func() string) core.Node {
	if tip == nil {
		return nil
	}
	return core.Show{When: func() bool { return tip() != "" }, Then: func(*core.Scope) core.Node { return a.tooltipFunc(tip) }}
}

// profileBannerImage draws a banner picture, or the monochrome logo wall
// seeded by seed when there is none.
func (a *App) profileBannerImage(cx *core.Scope, banner func() id.ContentURIString, seed string, bottom bool) core.Node {
	fill := core.Style{Position: core.Absolute, Top: core.Pt(0), Left: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0)}
	wall := func(*core.Scope) core.Node { return a.profileLogoWall(seed) }
	if banner == nil {
		return core.View{Style: fill, Children: []core.Node{a.profileLogoWall(seed)}}
	}
	// Kept in memory like avatars, so a rebuilt card shows it at once.
	pos := core.Style{Position: core.Absolute, Top: core.Pt(0), Left: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0)}
	if bottom {
		pos.ObjectPosition = core.ObjectPosition{Y: core.PositionAxis{Offset: core.Pct(100)}}
	}
	img := a.trackMediaFor(cx, nil, func() media.Ref {
		return media.Ref{MXC: banner(), Use: media.Inline, Size: 1024}
	}, nil)
	// Keep the logo wall mounted underneath while an async banner fades in so
	// switching from placeholder to photo never flashes the bare Card fill.
	wallMounted := newRetainedMount(cx, func() bool { return !img.Shown() }, pictureFadeDuration)
	return core.View{
		Style: fill,
		Children: []core.Node{
			core.Show{When: wallMounted.Get, Then: wall},
			img.View(mediaViewSpec{
				Fit:   core.Cover,
				Style: pos,
			}),
		},
	}
}

// profileLogoWall is the login backdrop's icons in neutral tones, scattered
// by seed so each profile has its own stable pattern.
func (a *App) profileLogoWall(seed string) core.Node {
	h := fnv32(seed)
	next := func() uint32 {
		h ^= h << 13
		h ^= h >> 17
		h ^= h << 5
		return h
	}
	const cols, rows = 9, 4
	icons := make([]core.Node, 0, cols*rows)
	for r := 0; r < rows; r++ {
		for c := 0; c < cols; c++ {
			icon := int(next() % uint32(len(commBackdropTemplates)))
			jx := float32(next()%100)/100 - 0.5
			jy := float32(next()%100)/100 - 0.5
			size := uiPt(core.Points(18 + next()%10))
			rot := float32(int(next()%40) - 20)
			left := (float32(c) + 0.5 + jx*0.6) / cols * 100
			top := (float32(r) + 0.5 + jy*0.6) / rows * 100
			// Stagger odd rows like brickwork so the wall never reads as a grid.
			if r%2 == 1 {
				left += 50.0 / cols
			}
			idx := icon
			icons = append(icons, core.View{
				Style: core.Style{
					Position:      core.Absolute,
					Left:          core.Pct(left - 3),
					Top:           core.Pct(top - 8),
					Transform:     core.Transform{Rotate: rot},
					PointerEvents: core.PointerEventsNone,
				},
				Children: []core.Node{
					core.Icon{
						SVGFunc: func() *core.SVG { return profileWallSVGs(a.roles())[idx] },
						Style:   core.Style{Width: core.Pt(size), Height: core.Pt(size)},
					},
				},
			})
		}
	}
	return core.View{
		StyleFunc: func() core.Style {
			return core.Style{
				Position: core.Absolute, Top: core.Pt(0), Left: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0),
				Overflow: core.Hidden, Background: a.roles().Card, PointerEvents: core.PointerEventsNone,
			}
		},
		Children: icons,
	}
}

func fnv32(s string) uint32 {
	h := uint32(2166136261)
	for i := 0; i < len(s); i++ {
		h ^= uint32(s[i])
		h *= 16777619
	}
	if h == 0 {
		h = 1
	}
	return h
}

type profileWallKey struct {
	stroke core.Color
	light  bool
}

var (
	profileWallMu    sync.Mutex
	profileWallCache = map[profileWallKey][]*core.SVG{}
)

// profileWallSVGs are the backdrop templates with both tones neutral.
func profileWallSVGs(p theme.Roles) []*core.SVG {
	key := profileWallKey{stroke: p.TextSubtle, light: !p.View.Dark()}
	profileWallMu.Lock()
	defer profileWallMu.Unlock()
	if cached := profileWallCache[key]; cached != nil {
		return cached
	}
	fillOp, strokeOp := "0.10", "0.32"
	if key.light {
		fillOp, strokeOp = "0.10", "0.38"
	}
	hex := hexRGB(key.stroke)
	rep := strings.NewReplacer("{fill}", hex, "{fillOp}", fillOp, "{stroke}", hex, "{strokeOp}", strokeOp)
	out := make([]*core.SVG, len(commBackdropTemplates))
	for i, t := range commBackdropTemplates {
		out[i] = core.MustParseSVG([]byte(rep.Replace(t)))
	}
	profileWallCache[key] = out
	return out
}

// adwProfileBar is the 48pt bar a profile card collapses into: the banner's
// bottom strip behind a small name, pinned over the dialog's top. It stays
// out of the way (transparent, no pointer events) while the card is open.
func (a *App) adwProfileBar(cx *core.Scope, c profileCard, avatar core.Node, name func() string, onPress func()) core.Node {
	offset := func() core.Points {
		if c.Offset == nil {
			return 0
		}
		return max(0, c.Offset())
	}
	bannerH := func() core.Points {
		w := uiPt(core.Points(420))
		if c.Width != nil && c.Width() > 0 {
			w = c.Width()
		}
		return profileBannerHeight(w)
	}
	shown := func() bool { return profileCollapse(offset(), bannerH()) >= 1 }
	// past is how far (0..1) the card's avatar and name have gone under the
	// bar: the large avatar's bottom passes it about 8pt before the banner's
	// own height has scrolled, the name about 20pt after. The bar's scrim,
	// small avatar, name and hairline fade in over that stretch.
	past := func() float32 { return clamp01(float32(offset()-(bannerH()-uiPt(16))) / 36) }
	return core.View{
		OnPress: func(core.PressEvent) {
			if shown() && onPress != nil {
				onPress()
			}
		},
		StyleFunc: func() core.Style {
			pe := core.PointerEventsNone
			if shown() {
				pe = core.PointerEventsAuto
			}
			op := float32(0)
			if shown() {
				op = 1
			}
			return core.Style{
				Position:      core.Absolute,
				Top:           core.Pt(0),
				Left:          core.Pt(0),
				Right:         core.Pt(0),
				Height:        core.Pt(uiPt(profileBarHeight)),
				Overflow:      core.Hidden,
				Opacity:       core.Alpha(op),
				PointerEvents: pe,
				Borders:       core.Edges{Bottom: 1},
				BorderColor:   a.roles().Hairline.Faded(past()),
			}
		},
		Children: []core.Node{
			// The banner, aligned so its bottom strip shows: the same pixels
			// the card's banner shows at the moment it reaches the bar.
			core.View{
				StyleFunc: func() core.Style {
					h := bannerH()
					return core.Style{
						Position: core.Absolute, Left: core.Pt(0), Right: core.Pt(0),
						Top:    core.Pt(uiPt(profileBarHeight) - h),
						Height: core.Pt(h),
					}
				},
				Children: []core.Node{a.profileBannerImage(cx, c.Banner, c.Seed, c.Room)},
			},
			// A scrim keeps the name readable on any banner.
			core.View{
				StyleFunc: func() core.Style {
					return core.Style{
						Position: core.Absolute, Top: core.Pt(0), Left: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0),
						Background: a.roles().Sidebar.Faded(0.78 * past()),
					}
				},
			},
			core.View{
				StyleFunc: func() core.Style {
					t := past()
					left, right := uiPt(core.Points(16)), uiPt(core.Points(52))
					if a.isMobileLayout() {
						right = uiPt(16)
						if !a.verticalBar.holdsBack() {
							left = uiPt(48)
						}
					}
					return core.Style{
						Position:   core.Absolute,
						Top:        core.Pt(0),
						Bottom:     core.Pt(0),
						Left:       core.Pt(left),
						Right:      core.Pt(right),
						Direction:  core.Row,
						Gap:        uiPt(10),
						AlignItems: core.AlignCenter,
						Opacity:    core.Alpha(t),
						Transform:  core.Transform{TranslateY: uiPt(core.Points((1 - t) * 8))},
					}
				},
				Children: []core.Node{
					core.View{Style: core.Style{FlexShrink: core.NoShrink}, Children: []core.Node{avatar}},
					core.Text{
						ContentFunc: name,
						MaxLines:    1,
						StyleFunc: func() core.Style {
							return core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), FontSize: uiPt(14), FontWeight: core.FontWeightBold, Color: a.roles().Text}
						},
					},
				},
			},
		},
	}
}

// getUserBanner returns userID's MSC4427 profile banner, or "".
func getUserBanner(ctx context.Context, svc *matrix.Service, userID id.UserID) (id.ContentURIString, error) {
	if svc == nil {
		return "", mxerr.ErrClientUnavailable
	}
	return svc.GetUserBanner(ctx, userID)
}

// openBannerViewer shows a banner full size in the image viewer.
func (a *App) openBannerViewer(mxc id.ContentURIString, caption string) {
	if mxc == "" || a.lightbox == nil {
		return
	}
	a.lightbox.Set(&lightboxTarget{MXC: mxc, Caption: caption, ReadOnly: true})
}

// openAvatarViewer shows an avatar full size in the image viewer, growing
// it out of the avatar ref frames, where it sits inset with radius corners.
func (a *App) openAvatarViewer(cx *core.Scope, mxc id.ContentURIString, caption string, ref *core.Ref, inset, radius core.Points) {
	if mxc == "" || a.lightbox == nil {
		return
	}
	a.openLightboxFrom(cx, &lightboxTarget{MXC: mxc, Caption: caption, ReadOnly: true, Thumb: avatarMediaRef(mxc)}, ref, inset, radius)
}

// profileScroll is the scroll state a profile card follows.
type profileScroll struct {
	offset *core.Signal[core.Points]
	width  *core.Signal[core.Points]
}

func newProfileScroll(cx *core.Scope) profileScroll {
	return profileScroll{offset: core.NewSignal[core.Points](cx, 0), width: core.NewSignal[core.Points](cx, 0)}
}

// onScroll records a scroll offset. Past the collapse point only whole
// points matter, so the card stops restyling once it is a bar.
func (ps profileScroll) onScroll(ev core.ScrollEvent) {
	next := max(0, core.Points(math.Round(float64(ev.Offset.Y)*2)/2))
	if lim := uiPt(core.Points(400)); next > lim {
		next = lim
	}
	if next != ps.offset.GetUntracked() {
		ps.offset.Set(next)
	}
}

func (ps profileScroll) reset() { ps.offset.Set(0) }

// card fills in c's scroll fields.
func (ps profileScroll) card(c profileCard) profileCard {
	c.Offset = ps.offset.Get
	c.Width = ps.width.Get
	c.OnWidth = func(w core.Points) {
		if w > 0 && w != ps.width.GetUntracked() {
			ps.width.Set(w)
		}
	}
	return c
}

// detailsUsesUserBanner reports whether d, a one-to-one DM, stands for the
// other person and so shows their profile banner.
func detailsUsesUserBanner(d *matrix.RoomDetails) bool {
	return d != nil && d.DMUserID != "" && !d.IsSpace && (d.JoinedMembers <= 2)
}

// detailsBannerCard is the banner part of a room or space's profile card.
func detailsBannerCard(d *matrix.RoomDetails, dmBanner func() id.ContentURIString) profileCard {
	if detailsUsesUserBanner(d) {
		return profileCard{Banner: dmBanner, Seed: string(d.DMUserID)}
	}
	banner := d.BannerMXC
	seed := string(d.ID)
	if seed == "" {
		seed = d.JoinTarget
	}
	return profileCard{Banner: func() id.ContentURIString { return banner }, Seed: seed, Room: true}
}

// profileEditButton renders the edit icon button in a profile card's action
// row with a neutral Fill background matching sibling action buttons.
func (a *App) profileEditButton(cx *core.Scope, tip func() string, onPress func()) core.Node {
	return core.View{
		TestID:    "profile-edit-button",
		Role:      core.RoleButton,
		LabelFunc: tip,
		Tooltip:   a.tooltipFunc(tip),
		OnPress:   func(core.PressEvent) { onPress() },
		StyleFunc: func() core.Style {
			p := a.roles()
			return core.Style{
				Width:          core.Pt(uiPt(34)),
				Height:         core.Pt(uiPt(34)),
				CornerRadius:   uiPt(8),
				Background:     p.Fill,
				FlexShrink:     core.NoShrink,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				Cursor:         core.CursorPointer,
				Hover:          &core.Style{Background: p.Hover.Over(p.Fill)},
				Active:         &core.Style{Background: p.Active.Over(p.Fill)},
			}
		},
		Children: []core.Node{
			core.Icon{
				SVG: lucide.Pencil(),
				StyleFunc: func() core.Style {
					return core.Style{FontSize: uiPt(15), Color: a.roles().Text}
				},
			},
		},
	}
}

// bannerRowControls are the trailing remove and change buttons of a Banner
// row, with a spinner in place of change while uploading.
func (a *App) bannerRowControls(cx *core.Scope, has, busy func() bool, pick, clear func()) core.Node {
	return core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(4), FlexShrink: core.NoShrink},
		Children: []core.Node{
			core.Show{
				When: func() bool { return has() && !busy() },
				Then: func(cx *core.Scope) core.Node {
					return a.adwIconButtonFunc(cx, lucide.Trash, func() string { return locales.SettingsRemoveBanner(cx) }, nil, clear)
				},
			},
			core.Show{
				When: busy,
				Then: func(cx *core.Scope) core.Node {
					return adwRowTrailingIcon(nsui.Spinner{Size: uiPt(15), LineWidth: uiPt(2), Tint: func() core.Color { return a.roles().Accent }})
				},
				Else: func(cx *core.Scope) core.Node {
					return a.adwIconButtonFunc(cx, lucide.Upload, func() string { return locales.SettingsChangeBanner(cx) }, nil, pick)
				},
			},
		},
	}
}

// barAvatarRadius is the corner radius of d's 28pt avatar in the bar.
func barAvatarRadius(d *matrix.RoomDetails) core.Points {
	if d != nil && d.IsSpace {
		return uiPt(7)
	}
	return uiPt(999)
}

// knownUserBanner returns userID's last known banner, "" when unknown.
func (a *App) knownUserBanner(userID id.UserID) id.ContentURIString {
	if a.matrix == nil {
		return ""
	}
	b, _ := a.matrix.KnownUserBanner(userID)
	return b
}

// adwProfilePresence is "● label" for a profile's presence, or nothing while
// it is unknown.
func (a *App) adwProfilePresence(label func() string, dot func(theme.Roles) core.Color) core.Node {
	return core.Show{
		When: func() bool { return label() != "" },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(6), FlexShrink: core.NoShrink},
				Children: []core.Node{
					core.View{
						StyleFunc: func() core.Style {
							return core.Style{Width: core.Pt(uiPt(7)), Height: core.Pt(uiPt(7)), CornerRadius: uiPt(4), Background: dot(a.roles()), FlexShrink: core.NoShrink}
						},
					},
					core.Text{
						ContentFunc: label,
						MaxLines:    1,
						StyleFunc: func() core.Style {
							return core.Style{FontSize: uiPt(12), Color: a.roles().TextMuted, FlexShrink: core.NoShrink}
						},
					},
				},
			}
		},
	}
}

// adwProfileAddressLine puts presence after a profile's address, wrapping it
// onto the next line when both do not fit. The dot separates them.
func (a *App) adwProfileAddressLine(address, presence core.Node) core.Node {
	return core.View{
		Style: core.Style{
			Direction:  core.Row,
			Wrap:       core.Wrap,
			AlignItems: core.AlignCenter,
			ColumnGap:  uiPt(10),
			RowGap:     uiPt(2),
			MinWidth:   core.Pt(0),
		},
		Children: []core.Node{
			core.View{Style: core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, Children: []core.Node{address}},
			presence,
		},
	}
}

// noScrollbarMaker hides both platform-native and custom scrollbars on mobile
// platforms by returning a non-nil empty Group (which sets HideIndicator=true
// without mounting any scrollbar views).
type noScrollbarMaker struct{}

func (noScrollbarMaker) Scrollbar(*core.Scope, *core.Ref, bool) core.Node {
	return core.Group{}
}

// appScrollbarMaker returns the app's scrollbar maker: disabled on Android and
// iOS, and styled with appScrollbarTheme on desktop platforms.
func appScrollbarMaker(cx *core.Scope, top core.Points) core.ScrollbarMaker {
	if isMobilePlatform(cx) {
		return noScrollbarMaker{}
	}
	return appScrollbarTheme(cx, top)
}

// appScrollbarTheme is the app's scroll bar look, its vertical track
// starting top points down: a profile dialog's bar stays clear of the
// title bar and close button the card collapses under.
func appScrollbarTheme(cx *core.Scope, top core.Points) *base.ScrollbarTheme {
	t := nsui.ScrollbarTheme(cx)
	t.Mode = base.ScrollbarHover
	if t.Vertical != nil {
		v := *t.Vertical
		v.Style.Width = core.Pt(uiPt(12))
		v.Style.Padding.Top = top
		t.Vertical = &v
	}
	if t.Horizontal != nil {
		h := *t.Horizontal
		h.Style.Height = core.Pt(uiPt(12))
		t.Horizontal = &h
	}
	return t
}
