// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"slices"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/state"

	"crychic/internal/theme"
)

func (a *App) isUserIgnored(uid id.UserID) bool {
	return readAccount(a, func(st *state.Store) bool {
		return slices.Contains(st.Account.IgnoredUsers, uid)
	})
}

// userDisplayName returns the best locally known name for uid, or uid itself.
func (a *App) userDisplayName(uid id.UserID) string {
	if a.matrix != nil {
		if d := a.matrix.GetUserDetails(context.Background(), uid, ""); d != nil && d.DisplayName != "" {
			return d.DisplayName
		}
	}
	return string(uid)
}

func (a *App) ignoreUserFunc() func(context.Context, id.UserID) error {
	if a.ignoreUserFn != nil {
		return a.ignoreUserFn
	}
	if a.matrix == nil {
		return nil
	}
	return a.matrix.IgnoreUser
}

func (a *App) openIgnoreUserConfirm(uid id.UserID) {
	if uid == "" || a.isSelfUser(uid) {
		return
	}
	presentActionPopup(a, "ignore-user", uid, func(ctl *actionPopupCtl[id.UserID]) actionPopupSpec {
		cx := ctl.Cx
		targetPill := a.adwUserPill(cx, adwUserPillOptions{
			UserID:       ctl.Target,
			FallbackName: func() string { return a.userDisplayName(ctl.Target()) },
			TestID:       "ignore-user-pill",
		})
		return actionPopupSpec{
			Title: func() string { return locales.UserIgnoreTitle(cx) },
			Width: uiPt(380),
			Body: []core.Node{
				core.Text{
					SpansFunc: func() []core.Span {
						u := ctl.Target()
						msgs := locales.For(cx)
						return userWithIDSpans(msgs, msgs.UserIgnoreBody, u, a.userDisplayName(u), targetPill)
					},
					Style: core.Style{FontSize: uiPt(13.5), LineHeight: uiPt(20), Color: theme.ColorText},
				},
			},
			ConfirmLabel: func() string { return locales.UserIgnore(cx) },
			ConfirmStyle: adwButtonDestructive,
			Prepare: func() (func(context.Context) error, func()) {
				u, do := ctl.Target(), a.ignoreUserFunc()
				if u == "" || do == nil {
					return nil, nil
				}
				name := a.userDisplayName(u)
				return func(ctx context.Context) error { return do(ctx, u) }, func() {
					a.showToast(locales.UserIgnoredToast(cx, name))
				}
			},
		}
	})
}

// unignoreUser runs one unignore at a time; a.unignoringUser marks the user
// in flight so every entry point shows the same loading state.
func (a *App) unignoreUser(cx *core.Scope, uid id.UserID) {
	do := a.unignoreUserFn
	if do == nil && a.matrix != nil {
		do = a.matrix.UnignoreUser
	}
	if uid == "" || do == nil || a.unignoringUser.Get() != "" {
		return
	}
	name := a.userDisplayName(uid)
	a.unignoringUser.Set(uid)
	go func() {
		err := do(context.Background(), uid)
		cx.Post(func() {
			a.unignoringUser.Set("")
			if err != nil {
				a.showErrorToast(err, locales.UserUnignoreFailed(cx, name, formatMatrixError(locales.For(cx), err)))
				return
			}
			a.showToast(locales.UserUnignoredToast(cx, name))
		})
	}()
}

// ignoreActionRow is the Ignore / Unignore row in user details.
func (a *App) ignoreActionRow(cx *core.Scope, uid id.UserID) core.Node {
	ignored := func() bool { return a.isUserIgnored(uid) }
	return a.adwActionRowFunc(
		cx,
		func() string {
			if ignored() {
				return locales.UserUnignore(cx)
			}
			return locales.UserIgnore(cx)
		},
		nil,
		adwRowTrailingIcon(core.Show{
			When: func() bool { return a.unignoringUser.Get() == uid },
			Then: func(cx *core.Scope) core.Node {
				return nsui.Spinner{Size: uiPt(14), LineWidth: uiPt(2), Tint: func() core.Color { return a.roles().Accent }}
			},
			Else: func(cx *core.Scope) core.Node {
				return core.Icon{
					SVGFunc: func() *core.SVG {
						if ignored() {
							return lucide.Eye()
						}
						return lucide.EyeOff()
					},
					Style: core.Style{FontSize: uiPt(16), Color: theme.ColorTextMuted},
				}
			},
		}),
		func() {
			if ignored() {
				a.unignoreUser(cx, uid)
				return
			}
			a.openIgnoreUserConfirm(uid)
		},
	)
}

// ignoredUsersGroup lists ignored users on the Privacy settings page.
func (a *App) ignoredUsersGroup(cx *core.Scope) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		// Row construction can read the store again through GetUserDetails.
		users := readAccount(a, func(st *state.Store) []id.UserID {
			return slices.Clone(st.Account.IgnoredUsers)
		})
		title := func() string { return locales.SettingsPrivacyGroupIgnored(cx) }
		ignoredOptions := []adwToggleOption{
			{
				LabelFunc: func() string { return locales.SettingsPrivacyIgnoredMessagesHide(cx) },
				Active:    func() bool { return a.chatIgnoredMessagesMode() == config.IgnoredMessagesHide },
				OnPress: func() {
					a.saveAccountPrefs(func(p *config.AccountPreferences) { p.IgnoredMessages = config.IgnoredMessagesHide })
				},
			},
			{
				LabelFunc: func() string { return locales.SettingsPrivacyIgnoredMessagesPlaceholder(cx) },
				Active:    func() bool { return a.chatIgnoredMessagesMode() == config.IgnoredMessagesPlaceholder },
				OnPress: func() {
					a.saveAccountPrefs(func(p *config.AccountPreferences) { p.IgnoredMessages = config.IgnoredMessagesPlaceholder })
				},
			},
			{
				LabelFunc: func() string { return locales.SettingsPrivacyIgnoredMessagesSender(cx) },
				Active:    func() bool { return a.chatIgnoredMessagesMode() == config.IgnoredMessagesWithSender },
				OnPress: func() {
					a.saveAccountPrefs(func(p *config.AccountPreferences) { p.IgnoredMessages = config.IgnoredMessagesWithSender })
				},
			},
		}
		rows := []core.Node{a.lockable(cx, "privacy.ignored_messages", func() string { return locales.SettingsPrivacyIgnoredMessages(cx) }, activeToggleLabel(ignoredOptions), a.adwTitledToggleRow(cx, func() string { return locales.SettingsPrivacyIgnoredMessages(cx) }, ignoredOptions))}
		if len(users) == 0 {
			rows = append(rows, a.adwActionRowFunc(cx, func() string { return locales.SettingsPrivacyNoIgnored(cx) }, nil, nil, nil))
		}
		for _, uid := range users {
			rows = append(rows, a.ignoredUserRow(cx, uid))
		}
		return a.adwPreferencesGroupFunc(cx, title, nil, rows...)
	})
}

func (a *App) ignoredUserRow(cx *core.Scope, uid id.UserID) core.Node {
	var name, abbr string
	var mxc id.ContentURIString
	color := state.ColorIndexFor(string(uid))
	if a.matrix != nil {
		if d := a.matrix.GetUserDetails(context.Background(), uid, ""); d != nil {
			name, mxc, abbr, color = d.DisplayName, d.AvatarMXC, d.Abbr, d.ColorIndex
		}
	}
	if name == "" {
		name = string(uid)
	}
	if abbr == "" {
		abbr = state.AbbrFor(name)
	}
	var subtitle func() string
	if name != string(uid) {
		subtitle = func() string { return string(uid) }
	}
	return a.adwActionRowWithPrefixFunc(
		cx,
		a.adwAvatar(cx,
			func() id.ContentURIString { return mxc },
			func() string { return abbr },
			func() int { return color },
			uiPt(32), uiPt(999), uiPt(12),
		),
		func() string { return name },
		subtitle,
		core.View{
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(8), FlexShrink: core.NoShrink},
			Children: []core.Node{
				core.View{
					Style: core.Style{
						Width:          core.Pt(uiPt(16)),
						Height:         core.Pt(uiPt(16)),
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
					},
					Children: []core.Node{
						core.Show{
							When: func() bool { return a.unignoringUser.Get() == uid },
							Then: func(cx *core.Scope) core.Node {
								return nsui.Spinner{Size: uiPt(14), LineWidth: uiPt(2), Tint: func() core.Color { return a.roles().Accent }}
							},
						},
					},
				},
				a.adwCompactButton(cx, func() string { return locales.UserUnignore(cx) }, adwButtonRegular, func() {
					a.unignoreUser(cx, uid)
				}),
			},
		},
		nil,
	)
}
