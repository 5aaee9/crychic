// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/theme"
)

// appPrefs lets views track individual device settings instead of the full snapshot.
type appPrefs struct {
	prefs         *core.Signal[config.Preferences]
	accentPreview *core.Signal[*config.AccentChoice] // nil outside an accent preview

	appearance                       *core.Memo[config.AppearanceMode]
	lightScheme                      *core.Memo[string]
	darkScheme                       *core.Memo[string]
	contrast                         *core.Memo[config.Contrast]
	accentColor                      *core.Memo[config.AccentChoice]
	language                         *core.Memo[string]
	sendKey                          *core.Memo[config.SendKeyMode]
	publicRoomSearch                 *core.Memo[config.PublicRoomSearchMode]
	nameDisambiguation               *core.Memo[bool]
	autoSpacing                      *core.Memo[bool]
	showJoinLeaves                   *core.Memo[bool]
	showDeletedMessages              *core.Memo[bool]
	interfaceScale                   *core.Memo[int]
	chatTextScale                    *core.Memo[int]
	chatImageScale                   *core.Memo[int]
	chatMessageGroupGap              *core.Memo[int]
	uiFontFamily                     *core.Memo[string]
	chatFontFamily                   *core.Memo[string]
	monoFontFamily                   *core.Memo[string]
	proxyPrefs                       *core.Memo[config.ProxyPrefs]
	mediaCacheMB                     *core.Memo[int]
	mediaCacheMaxAgeDays             *core.Memo[int]
	historyMaxAgeDays                *core.Memo[int]
	keepSentMedia                    *core.Memo[bool]
	memoryCacheMB                    *core.Memo[int]
	memoryCacheItems                 *core.Memo[int]
	memoryLimitEnabled               *core.Memo[bool]
	memoryLimitMB                    *core.Memo[int]
	idleReclaimEnabled               *core.Memo[bool]
	developerMode                    *core.Memo[bool]
	showProperties                   *core.Memo[bool]
	keepIdentifiersInReports         *core.Memo[bool]
	hideBackgroundAccountUnreadBadge *core.Memo[bool]

	// The theme and window also affect these values.
	shownRoles       *core.Memo[theme.Roles]
	effectiveUIScale *core.Memo[float32]
}

// SetOverrides gives the App the settings.json reader whose settings it
// shows as set elsewhere.
func (a *App) SetOverrides(w *config.OverridesWatcher) {
	a.overrides = w
}

// trackWindowFrame keeps the window's last normal frame and maximized state
// in PrefsStore for exit flush. Full screen is not restored, so a full screen
// window keeps the state it had before.
func (a *App) trackWindowFrame(cx *core.Scope) {
	cx.Effect(func() {
		frame, maximized := desktop.Frame(cx), desktop.Maximized(cx)
		if desktop.FullScreen(cx) || desktop.Minimized(cx) {
			return
		}
		a.prefsStore.Update(func(p *config.Preferences) {
			p.WindowMaximized = maximized
			if maximized || frame.Width <= 0 || frame.Height <= 0 {
				return
			}
			p.WindowWidth = int(math.Round(float64(frame.Width)))
			p.WindowHeight = int(math.Round(float64(frame.Height)))
			p.WindowPlaced = frame.Move
			if frame.Move {
				p.WindowX = int(math.Round(float64(frame.X)))
				p.WindowY = int(math.Round(float64(frame.Y)))
			}
		})
	})
}

func (a *App) updateSelectedSpaceSection(fn func(*config.SpaceSectionPrefs)) {
	if a.selectedSpace == nil {
		return
	}
	sid := string(a.selectedSpace.GetUntracked())
	if sid == "" {
		return
	}
	if a.accountPrefs().UpdateSpaceSection(sid, fn) {
		a.publishAccountEntry(config.SettingSpaceSections)
	}
}

// setSubSpaceCollapsed collapses or expands a sub-space group in the active
// space's sidebar and remembers the choice across restarts.
func (a *App) setSubSpaceCollapsed(spaceID id.RoomID, collapsed bool) {
	a.updateSelectedSpaceSection(func(sec *config.SpaceSectionPrefs) {
		list := slices.DeleteFunc(slices.Clone(sec.CollapsedSubSpaces), func(s string) bool { return s == string(spaceID) })
		if collapsed {
			list = append(list, string(spaceID))
			slices.Sort(list)
		}
		sec.CollapsedSubSpaces = list
	})
}

// setTagCollapsed collapses or expands a user tag section in the active space's
// sidebar and remembers the choice across restarts.
func (a *App) setTagCollapsed(tag event.RoomTag, collapsed bool) {
	a.updateSelectedSpaceSection(func(sec *config.SpaceSectionPrefs) {
		list := slices.DeleteFunc(slices.Clone(sec.CollapsedTags), func(s string) bool { return s == string(tag) })
		if collapsed {
			list = append(list, string(tag))
			slices.Sort(list)
		}
		sec.CollapsedTags = list
	})
}

func (a *App) setRoomsCollapsed(c bool) {
	a.updateSelectedSpaceSection(func(sec *config.SpaceSectionPrefs) { sec.RoomsCollapsed = c })
}

func (a *App) setLowPriorityCollapsed(c bool) {
	a.updateSelectedSpaceSection(func(sec *config.SpaceSectionPrefs) { sec.LowPriorityCollapsed = c })
}

func (a *App) setNotJoinedCollapsed(c bool) {
	a.updateSelectedSpaceSection(func(sec *config.SpaceSectionPrefs) { sec.NotJoinedExpanded = !c })
}

func (a *App) setLeftRoomsCollapsed(c bool) {
	a.updateSelectedSpaceSection(func(sec *config.SpaceSectionPrefs) { sec.LeftRoomsExpanded = !c })
}

func (a *App) isSpaceRailCollapsed() bool {
	return a.spaceRailCollapsed != nil && a.spaceRailCollapsed.Get()
}

func (a *App) toggleSpaceRailCollapsed() {
	if a.spaceRailCollapsed == nil {
		return
	}
	next := !a.spaceRailCollapsed.GetUntracked()
	a.spaceRailCollapsed.Set(next)
	if a.prefsStore != nil {
		a.prefsStore.Save(func(p *config.Preferences) {
			p.SpaceRailCollapsed = next
		})
	}
}

func (a *App) isComposerMarkdownMode() bool {
	return a.composerMarkdownMode != nil && a.composerMarkdownMode.Get()
}

func (a *App) setComposerMarkdownMode(markdown bool) {
	if a.composerMarkdownMode == nil || a.composerMarkdownMode.GetUntracked() == markdown {
		return
	}
	a.composerMarkdownMode.Set(markdown)
	if a.prefsStore != nil {
		a.prefsStore.Save(func(p *config.Preferences) {
			p.ComposerMarkdownMode = markdown
		})
	}
}
