// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/state"
)

func (a *App) messageTranslationAction(msgAt func() *state.Message) messageMenuAction {
	isVisible := func(menuCx *core.Scope) bool {
		if !a.translationPrefs.Get().Enabled {
			return false
		}
		message := msgAt()
		current := a.translationFor(message).Get()
		return !current.Hidden && translationMatches(current, message, a.translationLanguages(menuCx, message))
	}
	return messageMenuAction{
		ID: "translate", Icon: lucide.Languages,
		When: func() bool { return translatableMessage(msgAt()) },
		Label: func(menuCx *core.Scope) string {
			if isVisible(menuCx) {
				if a.translationDisplayMode() == config.TranslationDisplayReplace && showMessageBodyText(msgAt()) {
					return locales.TranslationShowOriginal(menuCx)
				}
				return locales.TranslationHide(menuCx)
			}
			return locales.TranslationTranslate(menuCx)
		},
		OnSelect: func(menuCx *core.Scope) {
			if !a.translationPrefs.Get().Enabled {
				a.openSettingsTab("translation")
				return
			}
			message := msgAt()
			if isVisible(menuCx) {
				a.hideMessageTranslation(message)
				return
			}
			signal := a.translationFor(message)
			current := signal.GetUntracked()
			if current.Hidden && current.Text != "" && translationMatches(current, message, a.translationLanguages(menuCx, message)) {
				current.Hidden = false
				signal.Set(current)
				return
			}
			a.translateMessage(menuCx, message, false)
		},
	}
}

func (a *App) messageTranslationMenu(cx *core.Scope, msgAt func() *state.Message) core.Node {
	action := a.messageTranslationAction(msgAt)
	return core.Show{When: action.When, Then: func(menuCx *core.Scope) core.Node {
		return a.adwContextMenuItemFunc(action.Icon, func() string { return action.Label(menuCx) }, func() { action.OnSelect(menuCx) })
	}}
}
