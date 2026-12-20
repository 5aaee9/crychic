// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"net/url"
	"strings"
	"time"
	"unicode"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/id"

	"crychic"
	"crychic/assets"
	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

// devModeTaps is how many taps in a row on Version toggle developer mode.
const devModeTaps = 5

// devModeTapGap is the longest pause between taps that still continues a sequence.
const devModeTapGap = 2 * time.Second

// aboutLogoSize is the display size of the Crychic emblem at the top of About.
const aboutLogoSize = core.Points(96)

// aboutDiscussionsAlias is the community space linked from About.
const aboutDiscussionsAlias = "#the_band:qaq.li"

// aboutInternalTestersAliases are the rooms whose members are thanked in About.
var aboutInternalTestersAliases = []string{
	"#crychic_matrix_test:qaq.li",
	"#crychic_matrix_test_en:qaq.li",
}

// aboutMinRetryDelay bounds the UI retry timer when an external avatar fails
// to load.
const aboutMinRetryDelay = 15 * time.Second

// versionTapped counts taps on the Version row and toggles developer mode on
// every fifth tap in a row.
func (s *settingsState) versionTapped() {
	now := time.Now()
	if now.Sub(s.lastVersionTap) > devModeTapGap {
		s.versionTaps = 0
	}
	s.lastVersionTap = now
	s.versionTaps++
	if s.versionTaps < devModeTaps {
		return
	}
	s.versionTaps = 0
	on := !s.app.developerMode.GetUntracked()
	s.app.setDeveloperMode(on)
	if on {
		s.app.showToast(locales.SettingsDevModeOn(s.cx))
	} else {
		s.app.showToast(locales.SettingsDevModeOff(s.cx))
	}
}

type aboutEntity struct {
	id          string
	label       string
	targetURL   string
	avatarURL   string
	roundedRect bool
}

// parseAboutEntity derives a display label and avatar URL from a GitHub user/org
// URL or a matrix.org ecosystem client URL.
func parseAboutEntity(rawURL string, roundedRect bool) aboutEntity {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Host == "" {
		return aboutEntity{
			id:          rawURL,
			label:       rawURL,
			targetURL:   rawURL,
			roundedRect: roundedRect,
		}
	}
	host := strings.ToLower(u.Hostname())
	segs := strings.Split(strings.Trim(u.Path, "/"), "/")
	switch {
	case host == "github.com" && len(segs) >= 1 && segs[0] != "":
		handle := segs[0]
		return aboutEntity{
			id:          strings.ToLower(handle),
			label:       handle,
			targetURL:   rawURL,
			avatarURL:   "https://github.com/" + url.PathEscape(handle) + ".png?size=96",
			roundedRect: roundedRect,
		}
	case host == "matrix.org" && len(segs) >= 3 && segs[0] == "ecosystem" && segs[1] == "clients" && segs[2] != "":
		slug := strings.TrimSuffix(segs[2], ".svg")
		return aboutEntity{
			id:          strings.ToLower(slug),
			label:       capitalizeASCII(slug),
			targetURL:   rawURL,
			avatarURL:   "https://matrix.org/ecosystem/clients/" + url.PathEscape(slug) + ".svg",
			roundedRect: true,
		}
	default:
		label := u.Host
		if len(segs) > 0 && segs[len(segs)-1] != "" {
			label = segs[len(segs)-1]
		}
		return aboutEntity{
			id:          strings.ToLower(label),
			label:       label,
			targetURL:   rawURL,
			roundedRect: roundedRect,
		}
	}
}

func capitalizeASCII(s string) string {
	if s == "" {
		return ""
	}
	r := []rune(s)
	r[0] = unicode.ToUpper(r[0])
	return string(r)
}

type externalMediaKey struct {
	url  string
	tick int
}

// trackExternalMedia resolves a public avatar URL from L1 memory, L2 disk
// cache, or the network, retrying slowly on error until it succeeds.
func (a *App) trackExternalMedia(cx *core.Scope, rawURL string) func() *matrix.MediaImage {
	retryTick := core.NewSignal(cx, 0)
	res := core.NewResource(
		cx,
		func() (externalMediaKey, bool) {
			tick := retryTick.Get()
			if rawURL == "" || a.matrix == nil {
				return externalMediaKey{}, false
			}
			if mi := a.matrix.Media().PeekExternal(rawURL); a.vectors.ready(mi) {
				return externalMediaKey{}, false
			}
			return externalMediaKey{url: rawURL, tick: tick}, true
		},
		func(ctx context.Context, k externalMediaKey, _ core.ResourceInfo) (*matrix.MediaImage, error) {
			mi, err := a.matrix.Media().FetchExternal(ctx, k.url)
			if err == nil && mi != nil {
				if mi.SVG != nil {
					a.vectors.parse(mi)
				}
				return mi, nil
			}
			if ctx.Err() == nil {
				delay := a.matrix.Media().ExternalRetryAfter(k.url)
				if delay < aboutMinRetryDelay {
					delay = aboutMinRetryDelay
				}
				cx.Post(func() {
					cx.AfterFunc(delay, func() {
						retryTick.Set(retryTick.GetUntracked() + 1)
					})
				})
			}
			return nil, err
		},
	)

	return func() *matrix.MediaImage {
		if a.matrix != nil {
			if mi := a.matrix.Media().PeekExternal(rawURL); a.vectors.ready(mi) {
				return mi
			}
		}
		if mi, ok := res.Get(); ok && mi != nil && a.vectors.ready(mi) {
			return mi
		}
		return nil
	}
}

// aboutEntityPill renders a clickable entity pill matching adwUserPill (capsule
// for people, rounded rectangle for organizations and projects) with an
// asynchronously fetched and cached avatar.
func (a *App) aboutEntityPill(cx *core.Scope, ent aboutEntity) core.Node {
	avatarRadius := uiPt(entityPillCapsuleRadius)
	if ent.roundedRect {
		avatarRadius = uiPt(spacePillAvatarRadius)
	}
	abbr := state.AbbrFor(ent.label)
	colorIdx := state.ColorIndexFor(ent.label)
	current := a.trackExternalMedia(cx, ent.avatarURL)

	placeholder := func(*core.Scope) core.Node {
		return core.View{
			StyleFunc: func() core.Style {
				return core.Style{
					Width:          core.Pt(uiPt(entityPillAvatarSize)),
					Height:         core.Pt(uiPt(entityPillAvatarSize)),
					Background:     a.roles().IdentityColor(colorIdx),
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
				}
			},
			Children: []core.Node{
				core.Text{
					Content: abbr,
					StyleFunc: func() core.Style {
						return core.Style{
							Color:      a.roles().OnIdentity,
							FontSize:   uiPt(8),
							LineHeight: uiPt(10),
							FontWeight: core.FontWeightBold,
						}
					},
				},
			},
		}
	}

	leading := core.View{
		Style: core.Style{
			Width:          core.Pt(uiPt(entityPillAvatarSize)),
			Height:         core.Pt(uiPt(entityPillAvatarSize)),
			CornerRadius:   avatarRadius,
			Overflow:       core.Hidden,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
		},
		Children: []core.Node{
			a.pictureView(current, mediaViewSpec{
				Fit:   core.Contain,
				Style: core.Style{Width: core.Pt(uiPt(entityPillAvatarSize)), Height: core.Pt(uiPt(entityPillAvatarSize))},
			}, placeholder),
		},
	}

	return a.adwEntityPill(adwEntityPillOptions{
		TestID:      "about-pill-" + ent.id,
		LabelFunc:   func() string { return ent.label },
		Tooltip:     func() string { return ent.targetURL },
		OnPress:     func() { cx.OpenURL(ent.targetURL, nil) },
		TextFunc:    func() string { return ent.label },
		RoundedRect: func() bool { return ent.roundedRect },
		Leading:     leading,
	})
}

// internalTestersRoomID returns the joined internal test room, when the user is
// in it.
func (s *settingsState) internalTestersRoomID() (id.RoomID, bool) {
	if s.app.store == nil {
		return "", false
	}
	var rid id.RoomID
	s.app.store.WithRLock(func(st *state.Store) {
		for _, r := range st.Rooms {
			if r == nil {
				continue
			}
			for _, alias := range aboutInternalTestersAliases {
				if strings.EqualFold(string(r.CanonicalAlias), alias) {
					rid = r.ID
					return
				}
			}
		}
	})
	return rid, rid != ""
}

type aboutUser struct {
	userID    id.UserID
	name      string
	abbr      string
	avatarMXC id.ContentURIString
	colorIdx  int
}

func (s *settingsState) currentUser(roomID id.RoomID) aboutUser {
	var info aboutUser
	if s.app.store != nil {
		s.app.store.WithRLock(func(st *state.Store) {
			acc := st.Account
			info = aboutUser{
				userID:    acc.UserID,
				name:      acc.DisplayName,
				avatarMXC: acc.AvatarMXC,
				colorIdx:  state.ColorIndexFor(string(acc.UserID)),
			}
			if acc.UserID == "" {
				return
			}
			if roomID != "" {
				for _, m := range st.Members[roomID] {
					if m.UserID != acc.UserID {
						continue
					}
					if m.DisplayName != "" {
						info.name = m.DisplayName
					}
					if m.AvatarMXC != "" {
						info.avatarMXC = m.AvatarMXC
					}
					info.colorIdx = m.ColorIndex
					if m.Abbr != "" {
						info.abbr = m.Abbr
					}
					return
				}
			}
			if info.name == "" || info.name == string(acc.UserID) || info.avatarMXC == "" {
				for _, members := range st.Members {
					for _, m := range members {
						if m.UserID != acc.UserID {
							continue
						}
						if (info.name == "" || info.name == string(acc.UserID)) && m.DisplayName != "" {
							info.name = m.DisplayName
						}
						if info.avatarMXC == "" && m.AvatarMXC != "" {
							info.avatarMXC = m.AvatarMXC
						}
						if info.abbr == "" && m.Abbr != "" {
							info.abbr = m.Abbr
						}
						return
					}
				}
			}
		})
	}
	if info.name == "" {
		info.name = string(info.userID)
	}
	if info.abbr == "" {
		info.abbr = state.AbbrFor(info.name)
	}
	return info
}

// aboutUserPill renders a user pill with the same entity-pill chrome as the
// other About acknowledgments. It is created directly rather than through
// adwUserPill so the inline attachment keeps the plain View layout that the
// surrounding acknowledgment paragraphs use.
func (s *settingsState) aboutUserPill(cx *core.Scope, testID string, roomID func() id.RoomID) core.Node {
	resolve := func() aboutUser {
		var rid id.RoomID
		if roomID != nil {
			rid = roomID()
		}
		return s.currentUser(rid)
	}
	leading := s.app.adwAvatar(
		cx,
		func() id.ContentURIString { return resolve().avatarMXC },
		func() string { return resolve().abbr },
		func() int { return resolve().colorIdx },
		uiPt(entityPillAvatarSize),
		uiPt(entityPillCapsuleRadius),
		uiPt(8),
	)
	return s.app.adwEntityPill(adwEntityPillOptions{
		TestID:    testID,
		LabelFunc: func() string { return resolve().name },
		Tooltip: func() string {
			u := resolve()
			if u.name != "" && u.userID != "" && u.name != string(u.userID) {
				return u.name + "\n" + string(u.userID)
			}
			return string(u.userID)
		},
		OnPress: func() {
			u := resolve()
			if u.userID == "" {
				return
			}
			var rid id.RoomID
			if roomID != nil {
				rid = roomID()
			}
			s.app.openUserDetails(cx, u.userID, rid)
		},
		TextFunc: func() string { return resolve().name },
		Leading:  leading,
	})
}

func (s *settingsState) aboutPage(pageCx *core.Scope) core.Node {
	var commitRow core.Node
	if commit := crychic.Commit; commit != "" {
		var suffix core.Node
		var onPress func()
		if commitURL := crychic.CommitURL(commit); commitURL != "" {
			suffix = s.app.adwExternalLinkIcon()
			onPress = func() { pageCx.OpenURL(commitURL, nil) }
		}
		commitRow = s.app.adwMonoActionRowFunc(
			pageCx,
			func() string { return locales.SettingsAboutCommit(pageCx) },
			func() string { return commit },
			suffix,
			onPress,
		)
	}

	// People (capsule user pills).
	moraxyc := parseAboutEntity("https://github.com/Moraxyc", false)
	aleksanaa := parseAboutEntity("https://github.com/Aleksanaa", false)
	oneo := parseAboutEntity("https://github.com/oneo-me", false)
	houko := parseAboutEntity("https://github.com/houko", false)

	// Organizations and projects (less-rounded space-style pills).
	nsgoDev := parseAboutEntity("https://github.com/nsgo-dev/", true)
	gomuks := parseAboutEntity("https://github.com/gomuks", true)
	mautrix := parseAboutEntity("https://github.com/mautrix", true)
	telegram := parseAboutEntity("https://github.com/TelegramMessenger/", true)
	sable := parseAboutEntity("https://matrix.org/ecosystem/clients/sable/", true)
	fractal := parseAboutEntity("https://matrix.org/ecosystem/clients/fractal/", true)
	element := parseAboutEntity("https://matrix.org/ecosystem/clients/element/", true)

	slotFor := func(token string, ent aboutEntity) pillSlot {
		return pillSlot{
			Token: token,
			Text:  ent.label,
			Pill:  s.app.aboutEntityPill(pageCx, ent),
		}
	}

	const (
		tok1 = "\x00p1\x00"
		tok2 = "\x00p2\x00"
		tok3 = "\x00p3\x00"
		tok4 = "\x00p4\x00"
	)

	dev1Slot := slotFor(tok1, moraxyc)
	dev2Slot := slotFor(tok2, aleksanaa)

	nsgoSlot := slotFor(tok1, nsgoDev)
	oneoSlot := slotFor(tok2, oneo)
	houkoSlot := slotFor(tok3, houko)

	gomuksSlot := slotFor(tok1, gomuks)
	mautrixSlot := slotFor(tok2, mautrix)

	telegramSlot := slotFor(tok1, telegram)
	sableSlot := slotFor(tok2, sable)
	fractalSlot := slotFor(tok3, fractal)
	elementSlot := slotFor(tok4, element)

	ackTextStyle := func() core.Style {
		return core.Style{
			MaxWidth:   core.Pct(100),
			FontSize:   uiPt(13.5),
			LineHeight: uiPt(28),
			TextAlign:  core.TextAlignCenter,
			Color:      s.app.roles().TextSecondary,
		}
	}

	ackParagraph := func(testID string, spans func() []core.Span) core.Node {
		return core.Text{
			TestID:    testID,
			SpansFunc: spans,
			StyleFunc: ackTextStyle,
		}
	}

	header := core.View{
		Style: core.Style{
			AlignItems: core.AlignCenter,
			Gap:        uiPt(10),
			Padding:    core.Edges{Top: uiPt(8), Bottom: uiPt(4)},
		},
		Children: []core.Node{
			core.SVGView{
				TestID: "about-app-logo",
				SVG:    assets.AppLogo(),
				Style: core.Style{
					Width:  core.Pt(uiPt(aboutLogoSize)),
					Height: core.Pt(uiPt(aboutLogoSize)),
				},
			},
			core.Text{
				TestID:      "about-app-name",
				ContentFunc: func() string { return locales.AppName(pageCx) },
				StyleFunc: func() core.Style {
					return core.Style{
						FontSize:   uiPt(22),
						FontWeight: core.FontWeightBold,
						Color:      s.app.roles().Text,
					}
				},
			},
		},
	}

	acknowledgments := core.View{
		TestID: "about-acknowledgments",
		Style: core.Style{
			AlignItems: core.AlignCenter,
			Gap:        uiPt(14),
			Padding:    core.Edges{Left: uiPt(4), Right: uiPt(4)},
		},
		Children: []core.Node{
			ackParagraph("about-ack-devs", func() []core.Span {
				return spliceTemplateSpans(
					locales.SettingsAboutAckDevs(pageCx, tok1, tok2),
					dev1Slot, dev2Slot,
				)
			}),
			ackParagraph("about-ack-ui", func() []core.Span {
				return spliceTemplateSpans(
					locales.SettingsAboutAckUI(pageCx, tok1, tok2, tok3),
					nsgoSlot, oneoSlot, houkoSlot,
				)
			}),
			ackParagraph("about-ack-matrix", func() []core.Span {
				return spliceTemplateSpans(
					locales.SettingsAboutAckMatrix(pageCx, tok1, tok2),
					gomuksSlot, mautrixSlot,
				)
			}),
			ackParagraph("about-ack-inspiration", func() []core.Span {
				return spliceTemplateSpans(
					locales.SettingsAboutAckInspiration(pageCx, tok1, tok2, tok3, tok4),
					telegramSlot, sableSlot, fractalSlot, elementSlot,
				)
			}),
			func() core.Node {
				const tok = "\x00p1\x00"
				roomID, internalTester := s.internalTestersRoomID()
				pill := s.aboutUserPill(pageCx, "about-ack-user-pill", func() id.RoomID { return roomID })
				templated := locales.SettingsAboutAckUser(pageCx, tok)
				if internalTester {
					templated = locales.SettingsAboutAckInternalTester(pageCx, tok)
				}
				slot := pillSlot{Token: tok, Text: s.currentUser(roomID).name, Pill: pill}
				spans := spliceTemplateSpans(templated, slot)
				return ackParagraph("about-ack-user", func() []core.Span { return spans })
			}(),
			core.Text{
				TestID:      "about-ack-thanks",
				ContentFunc: func() string { return locales.SettingsAboutAckThanks(pageCx) },
				StyleFunc:   ackTextStyle,
			},
		},
	}

	licenseRow := s.app.adwActionRowFunc(
		pageCx,
		func() string { return locales.SettingsAboutLicense(pageCx) },
		func() string { return crychic.LicenseSPDX },
		adwRowTrailingIcon(core.Icon{
			SVG: lucide.ChevronRight(),
			StyleFunc: func() core.Style {
				return core.Style{FontSize: uiPt(15), Color: s.app.roles().TextSecondary}
			},
		}),
		func() { s.pushSubpage("licenses") },
	)

	discussionsRow := s.app.adwActionRowFunc(
		pageCx,
		func() string { return locales.SettingsAboutDiscussions(pageCx) },
		nil,
		s.app.adwRoomPill(pageCx, adwRoomPillOptions{
			Target: func() string { return aboutDiscussionsAlias },
			TestID: "about-discussions-pill",
		}),
		nil,
	)

	return core.View{
		TestID: "about-page",
		Style: core.Style{
			Padding:  core.Edges{Left: uiPt(20), Top: uiPt(4), Right: uiPt(20), Bottom: uiPt(20)},
			Gap:      uiPt(18),
			Overflow: core.Hidden,
		},
		Children: []core.Node{
			header,
			s.app.adwPreferencesGroupFunc(pageCx, nil, nil,
				s.app.adwMonoActionRowFunc(
					pageCx,
					func() string { return locales.SettingsAboutVersion(pageCx) },
					func() string { return crychic.Version },
					nil,
					s.versionTapped,
				),
				commitRow,
				licenseRow,
				discussionsRow,
			),
			s.updatesGroup(pageCx),
			acknowledgments,
		},
	}
}
