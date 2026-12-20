// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/state"
)

func (a *App) ignoredUsers() []id.UserID {
	_ = a.rev.Get()
	var users []id.UserID
	a.store.WithRLock(func(st *state.Store) { users = st.Account.IgnoredUsers })
	return users
}

func (a *App) isUserIgnored(uid id.UserID) bool {
	for _, u := range a.ignoredUsers() {
		if u == uid {
			return true
		}
	}
	return false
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
	a.ignoreTarget.Set(uid)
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
					StyleFunc: func() core.Style {
						return core.Style{FontSize: uiPt(16), Color: a.roles().TextMuted}
					},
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

func (a *App) ignoreUserConfirmDialog(cx *core.Scope) core.Node {
	busy := core.NewSignal(cx, false)
	errText := core.NewSignal(cx, "")

	targetPill := a.adwUserPill(cx, adwUserPillOptions{
		UserID:       a.ignoreTarget.Get,
		FallbackName: func() string { return a.userDisplayName(a.ignoreTarget.Get()) },
		TestID:       "ignore-user-pill",
	})

	closeDialog := func() {
		if busy.Get() {
			return
		}
		a.ignoreTarget.Set("")
		errText.Set("")
	}

	confirm := func() {
		uid := a.ignoreTarget.Get()
		do := a.ignoreUserFunc()
		if busy.Get() || uid == "" || do == nil {
			return
		}
		name := a.userDisplayName(uid)
		busy.Set(true)
		errText.Set("")
		go func() {
			err := do(context.Background(), uid)
			cx.Post(func() {
				busy.Set(false)
				if err != nil {
					errText.Set(a.inlineMatrixError(locales.For(cx), err))
					return
				}
				a.ignoreTarget.Set("")
				a.showToast(locales.UserIgnoredToast(cx, name))
			})
		}()
	}

	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return a.ignoreTarget.Get() != "" },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closeDialog()
			}
		},
		TitleFunc: func() string { return locales.UserIgnoreTitle(cx) },
		Width:     uiPt(380),
		Body: []core.Node{
			core.View{
				Style: core.Style{Padding: core.All(uiPt(16)), Gap: uiPt(10)},
				Children: []core.Node{
					core.Text{
						SpansFunc: func() []core.Span {
							uid := a.ignoreTarget.Get()
							if uid == "" {
								return nil
							}
							msgs := locales.For(cx)
							return userWithIDSpans(msgs, msgs.UserIgnoreBody, uid, a.userDisplayName(uid), targetPill)
						},
						StyleFunc: func() core.Style {
							return core.Style{FontSize: uiPt(13.5), LineHeight: uiPt(20), Color: a.roles().Text}
						},
					},
					core.View{
						Style: core.Style{MinHeight: core.Pt(uiPt(18))},
						Children: []core.Node{
							core.Text{
								ContentFunc: errText.Get,
								StyleFunc: func() core.Style {
									return core.Style{Color: a.roles().Danger, FontSize: uiPt(12.5)}
								},
							},
						},
					},
				},
			},
		},
		Footer: []core.Node{
			a.adwCompactButton(cx, func() string { return locales.CommonCancel(cx) }, adwButtonRegular, closeDialog),
			a.adwCompactButtonBusy(cx, func() string { return locales.UserIgnore(cx) }, adwButtonDestructive, nil, busy.Get, confirm),
		},
	})
}

// ignoredUsersGroup lists ignored users on the Privacy settings page.
func (a *App) ignoredUsersGroup(cx *core.Scope) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		users := a.ignoredUsers()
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
