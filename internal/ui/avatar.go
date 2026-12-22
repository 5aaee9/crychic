// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/id"

	"crychic/internal/matrix/media"

	"crychic/internal/matrix"
	"crychic/internal/state"
)

// avatarMediaRef names mxc at one size for every avatar, so each is fetched,
// decoded and kept once however many places show it.
func avatarMediaRef(mxc id.ContentURIString) media.Ref {
	return media.Ref{MXC: mxc, Use: media.Avatar, Size: 96}
}

// adwAvatar renders a circular or squircle avatar. A cached avatar renders
// on the first frame; colored initials show while it loads.
func (a *App) adwAvatar(
	cx *core.Scope,
	mxc func() id.ContentURIString,
	abbr func() string,
	colorIdx func() int,
	size core.Points,
	radius core.Points,
	fontSize core.Points,
) core.Node {
	return a.adwAvatarForService(cx, nil, mxc, abbr, colorIdx, size, radius, fontSize)
}

func (a *App) adwAvatarForService(
	cx *core.Scope,
	svc func() *matrix.Service,
	mxc func() id.ContentURIString,
	abbr func() string,
	colorIdx func() int,
	size core.Points,
	radius core.Points,
	fontSize core.Points,
) core.Node {
	avatar := a.trackMediaFor(cx, svc, func() media.Ref {
		return avatarMediaRef(mxc())
	}, nil)

	return core.View{
		Style: core.Style{
			Width:          core.Pt(size),
			Height:         core.Pt(size),
			CornerRadius:   radius,
			Overflow:       core.Hidden,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
		},
		Children: []core.Node{
			avatar.View(mediaViewSpec{
				Fit:   core.Cover,
				Style: core.Style{Width: core.Pt(size), Height: core.Pt(size)},
				Placeholder: func(*core.Scope) core.Node {
					return core.View{
						StyleFunc: func() core.Style {
							return core.Style{
								Width:          core.Pt(size),
								Height:         core.Pt(size),
								Background:     a.roles().IdentityColor(colorIdx()),
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
							}
						},
						Children: []core.Node{
							core.Text{
								ContentFunc: abbr,
								StyleFunc: func() core.Style {
									return core.Style{
										Color:      a.roles().OnIdentity,
										FontSize:   fontSize,
										FontWeight: core.FontWeightBold,
									}
								},
							},
						},
					}
				},
			}),
		},
	}
}

// userPresence returns the latest Matrix presence reported for uid.
func (a *App) userPresence(uid id.UserID) state.PresenceState {
	if uid == "" {
		return state.PresenceUnknown
	}
	if a.rev != nil {
		_ = a.rev.Get()
	}
	var st state.PresenceState
	a.store.WithRLock(func(s *state.Store) {
		st = s.Presence[uid]
	})
	return st
}

// userStatusMessage returns the presence status message uid has set, if any.
func (a *App) userStatusMessage(uid id.UserID) string {
	if a.rev != nil {
		_ = a.rev.Get()
	}
	var msg string
	a.store.WithRLock(func(s *state.Store) {
		msg = s.StatusMessages[uid]
	})
	return msg
}

// adwAvatarBadge renders a small circular avatar overlapping the bottom-right
// corner of a parent avatar, matching the bridge indicator on room avatars.
func (a *App) adwAvatarBadge(
	cx *core.Scope,
	mxc func() id.ContentURIString,
	abbr func() string,
	colorIdx func() int,
	size core.Points,
	ringColor func() core.Color,
	tooltip func() string,
) core.Node {
	return core.View{
		Tooltip: a.tooltipFunc(tooltip),
		StyleFunc: func() core.Style {
			return core.Style{
				Position:     core.Absolute,
				Right:        core.Pt(uiPt(-2)),
				Bottom:       core.Pt(uiPt(-2)),
				CornerRadius: uiPt(999),
				BorderWidth:  uiPt(2),
				BorderColor:  ringColor(),
			}
		},
		Children: []core.Node{
			a.adwAvatar(cx, mxc, abbr, colorIdx, size, uiPt(999), size/2),
		},
	}
}

// adwAvatarWithPresence renders a large circular user avatar with a Matrix
// presence dot at the bottom-right edge when the user's homeserver reports
// them as online (green), unavailable/idle (yellow), or offline (grey).
// Users with unknown/unsupported presence render with no dot.
func (a *App) adwAvatarWithPresence(
	cx *core.Scope,
	userID func() id.UserID,
	mxc func() id.ContentURIString,
	abbr func() string,
	colorIdx func() int,
	size core.Points,
	fontSize core.Points,
	ringColor func() core.Color,
) core.Node {
	dotSize := uiPt(core.Points(10))
	if size >= uiPt(34) {
		dotSize = uiPt(11)
	}
	presence := func() state.PresenceState {
		if userID == nil {
			return state.PresenceUnknown
		}
		return a.userPresence(userID())
	}

	statusMsg := func() string {
		if userID == nil {
			return ""
		}
		return a.userStatusMessage(userID())
	}

	return core.View{
		Tooltip: core.Show{
			When: func() bool { return statusMsg() != "" },
			Then: func(cx *core.Scope) core.Node { return a.tooltipFunc(statusMsg) },
		},
		Style: core.Style{
			Width:      core.Pt(size),
			Height:     core.Pt(size),
			FlexShrink: core.NoShrink,
			Position:   core.Relative,
		},
		Children: []core.Node{
			a.adwAvatar(cx, mxc, abbr, colorIdx, size, uiPt(999), fontSize),
			core.Show{
				When: func() bool {
					return presence() != state.PresenceUnknown
				},
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						StyleFunc: func() core.Style {
							p := a.roles()
							bg := p.TextMuted
							switch presence() {
							case state.PresenceOnline:
								bg = p.Success
							case state.PresenceUnavailable:
								bg = p.Warning
							}
							return core.Style{
								Position:     core.Absolute,
								Right:        core.Pt(-1),
								Bottom:       core.Pt(-1),
								Width:        core.Pt(dotSize),
								Height:       core.Pt(dotSize),
								CornerRadius: uiPt(999),
								Background:   bg,
								BorderWidth:  uiPt(2),
								BorderColor:  ringColor(),
							}
						},
					}
				},
			},
		},
	}
}
