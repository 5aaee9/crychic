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

func (a *App) messageTranslationMenu(cx *core.Scope, msgAt func() *state.Message) core.Node {
	return core.Show{When: func() bool { return translatableMessage(msgAt()) }, Then: func(menuCx *core.Scope) core.Node {
		isVisible := func() bool {
			if !a.translationPrefs.Get().Enabled {
				return false
			}
			message := msgAt()
			current := a.translationFor(message).Get()
			return !current.Hidden && translationMatches(current, message, a.translationLanguages(menuCx, message), a.translationDisplayMode())
		}
		return a.adwContextMenuItemFunc(lucide.Languages, func() string {
			if isVisible() {
				if a.translationDisplayMode() == config.TranslationDisplayReplace && showMessageBodyText(msgAt()) {
					return locales.TranslationShowOriginal(menuCx)
				}
				return locales.TranslationHide(menuCx)
			}
			return locales.TranslationTranslate(menuCx)
		}, func() {
			if !a.translationPrefs.Get().Enabled {
				a.openSettingsTab("translation")
				return
			}
			message := msgAt()
			if isVisible() {
				a.hideMessageTranslation(message)
				return
			}
			signal := a.translationFor(message)
			current := signal.GetUntracked()
			if current.Hidden && current.Text != "" && translationMatches(current, message, a.translationLanguages(menuCx, message), a.translationDisplayMode()) {
				current.Hidden = false
				signal.Set(current)
				return
			}
			a.translateMessage(menuCx, message, false)
		})
	}}
}
