// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"net/url"
	"runtime/debug"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

// chatHost is the narrow UI contract chatView needs from the hosting shell.
type chatHost interface {
	chatIgnoredMessagesMode() config.IgnoredMessageMode
	chatStore() *state.Store
	// chatMatrix returns the bound Matrix service for homeserver-backed
	// operations, or nil in local-only mode.
	chatMatrix() *matrix.Service
	// chatLocalMatrix returns a service for local store writes even when no
	// service is bound; it is never nil when chatStore is non-nil.
	chatLocalMatrix() *matrix.Service
	chatRevSignal() *core.Signal[uint64]
	chatSelectedRoomSignal() *core.Signal[id.RoomID]
	chatInitialRoom() id.RoomID
	chatMobilePaneSignal() *core.Signal[string]
	chatInviteOpen() bool
	previewFor(id.RoomID) *roomPreview
	chatRootScope() *core.Scope
	isCompact() bool
	showToast(msg string)
	navigateRoom(roomID id.RoomID)
	highlightMessage(eventID id.EventID)
	clearMessageSelectionPress()
	noteInput()
}

func (a *App) chatIgnoredMessagesMode() config.IgnoredMessageMode {
	if a.ignoredMessagesMode == nil {
		return config.IgnoredMessagesHide
	}
	return a.ignoredMessagesMode.Get()
}
func (a *App) chatStore() *state.Store     { return a.store }
func (a *App) chatMatrix() *matrix.Service { return a.matrix }

func (a *App) chatLocalMatrix() *matrix.Service                { return a.localMatrix() }
func (a *App) chatRevSignal() *core.Signal[uint64]             { return a.rev }
func (a *App) chatSelectedRoomSignal() *core.Signal[id.RoomID] { return a.selectedRoom }
func (a *App) chatInitialRoom() id.RoomID                      { return a.initialRoom }
func (a *App) chatMobilePaneSignal() *core.Signal[string]      { return a.mobilePane }
func (a *App) chatInviteOpen() bool {
	return a.selectedInvite != nil && a.selectedInvite.Get() != ""
}

func (a *App) chatRootScope() *core.Scope {
	a.scopeMu.RLock()
	cx := a.rootCx
	a.scopeMu.RUnlock()
	return cx
}

func (a *App) postToRoot(fn func(cx *core.Scope)) {
	a.scopeMu.RLock()
	cx := a.rootCx
	a.scopeMu.RUnlock()
	if cx != nil {
		cx.Post(func() { fn(cx) })
	}
}

func (a *App) navigateSpace(spaceID id.RoomID) {
	if a.onSelectSpace != nil {
		a.onSelectSpace(spaceID)
	}
}

func (a *App) navigateRoom(roomID id.RoomID) {
	if a.onSelectRoom != nil {
		a.onSelectRoom(roomID)
	}
}

func (a *App) navigateInvite(roomID id.RoomID) {
	if a.onSelectInvite != nil {
		a.onSelectInvite(roomID)
	}
}

// NotifyStateChanged schedules a coalesced UI update on the main thread.
func (a *App) NotifyStateChanged() {
	a.scopeMu.RLock()
	cx := a.rootCx
	a.scopeMu.RUnlock()
	if cx == nil || a.rev == nil {
		return
	}
	cx.Post(func() {
		if a.previewURLEnabled != nil {
			a.previewURLEnabled.Set(a.serverCapabilities().PreviewURLEnabled)
		}
		a.syncUIOnStateChange()
		a.rev.Update(func(n uint64) uint64 { return n + 1 })
	})
}

func (a *App) logicalWidth() float32 {
	if a.rawWidth == nil {
		return 0
	}
	w := a.rawWidth.Get()
	if w <= 0 {
		return 0
	}
	return w
}

func (a *App) isCompact() bool {
	w := a.logicalWidth()
	return w > 0 && core.Points(w) < uiPt(720)
}

func (a *App) isWide() bool {
	w := a.logicalWidth()
	return w == 0 || core.Points(w) >= uiPt(1080)
}

// setMediaMemory bounds the media cache in memory to mb megabytes and
// items items, at once and for later launches.
func (a *App) setMediaMemory(mb, items int) {
	mb = min(max(mb, config.MinMemoryCacheMB), config.MaxMemoryCacheMB)
	items = min(max(items, config.MinMemoryCacheItems), config.MaxMemoryCacheItems)
	a.prefsStore.Save(func(p *config.Preferences) {
		p.MemoryCacheMB, p.MemoryCacheItems = mb, items
	})
	a.applyMediaMemory(mb, items)
}

func (a *App) applyMediaMemory(mb, items int) {
	if a.memoryCacheMB.GetUntracked() == mb && a.memoryCacheItems.GetUntracked() == items {
		return
	}
	a.memoryCacheMB.Set(mb)
	a.memoryCacheItems.Set(items)
	if a.accounts == nil && a.matrix != nil {
		a.matrix.SetMediaMemoryLimits(items, int64(mb)<<20)
	}
}

// defaultGoMemoryLimit is the runtime limit before the developer option is
// applied, preserving any GOMEMLIMIT set in the environment.
var defaultGoMemoryLimit = debug.SetMemoryLimit(-1)

func applyGoMemoryLimit(enabled bool, mb int) {
	limit := defaultGoMemoryLimit
	if enabled {
		limit = int64(mb) << 20
	}
	debug.SetMemoryLimit(limit)
}

// mediaCacheSizeOptions are the selectable in-memory media cache sizes.
var mediaCacheSizeOptions = []int{64, 128, 256, 512}

// memoryLimitForcesMediaCache reports whether the Go memory limit is low
// enough that the in-memory media cache is pinned to a quarter of it.
func memoryLimitForcesMediaCache(enabled bool, mb int) bool {
	return enabled && mb < config.MemoryLimitForcesMediaCacheBelowMB
}

func mediaCacheSizeOption(mb int) int {
	for _, option := range mediaCacheSizeOptions {
		if option >= mb {
			return option
		}
	}
	return mediaCacheSizeOptions[len(mediaCacheSizeOptions)-1]
}

// syncMediaCacheSizeForMemoryLimit pins the in-memory media cache to a
// quarter of a low memory limit, and returns it to a selectable option once
// the limit is raised or disabled.
func (a *App) syncMediaCacheSizeForMemoryLimit() {
	if a.memoryLimitEnabled == nil || a.memoryLimitMB == nil || a.memoryCacheMB == nil {
		return
	}
	enabled, limit := a.memoryLimitEnabled.GetUntracked(), a.memoryLimitMB.GetUntracked()
	mb := a.memoryCacheMB.GetUntracked()
	if memoryLimitForcesMediaCache(enabled, limit) {
		p := config.Preferences{MemoryLimitEnabled: enabled, MemoryLimitMB: limit}
		mb = p.EffectiveMemoryCacheMB()
	} else {
		mb = mediaCacheSizeOption(mb)
	}
	if mb != a.memoryCacheMB.GetUntracked() {
		a.setMediaMemory(mb, a.memoryCacheItems.GetUntracked())
	}
}

// setMemoryLimitEnabled turns the Go runtime soft memory limit on or off.
func (a *App) setMemoryLimitEnabled(on bool) {
	if a.memoryLimitEnabled.GetUntracked() == on {
		return
	}
	a.memoryLimitEnabled.Set(on)
	applyGoMemoryLimit(on, a.memoryLimitMB.GetUntracked())
	a.syncMediaCacheSizeForMemoryLimit()
	a.prefsStore.Save(func(p *config.Preferences) { p.MemoryLimitEnabled = on })
}

// setIdleReclaim turns giving memory back while the app is idle on or off.
func (a *App) setIdleReclaim(on bool) {
	if a.idleReclaimEnabled.GetUntracked() == on {
		return
	}
	a.idleReclaimEnabled.Set(on)
	a.prefsStore.Save(func(p *config.Preferences) { p.NoIdleReclaim = !on })
}

// setMemoryLimitMB sets the Go runtime soft memory limit in megabytes.
func (a *App) setMemoryLimitMB(mb int) {
	mb = min(max(mb, config.MinMemoryLimitMB), config.MaxMemoryLimitMB)
	if a.memoryLimitMB.GetUntracked() == mb {
		return
	}
	a.memoryLimitMB.Set(mb)
	applyGoMemoryLimit(a.memoryLimitEnabled.GetUntracked(), mb)
	a.syncMediaCacheSizeForMemoryLimit()
	a.prefsStore.Save(func(p *config.Preferences) { p.MemoryLimitMB = mb })
}

func (a *App) setMediaCacheMB(next int) {
	if a.mediaCacheMB.Get() == next {
		return
	}
	a.mediaCacheMB.Set(next)
	if a.accounts == nil && a.matrix != nil {
		a.matrix.SetMediaCacheMaxBytes(config.MediaCacheBytes(next))
	}
	a.prefsStore.Save(func(p *config.Preferences) {
		p.MediaCacheMB = next
	})
}

func (a *App) setMediaCacheMaxAgeDays(next int) {
	if a.mediaCacheMaxAgeDays.Get() == next {
		return
	}
	a.mediaCacheMaxAgeDays.Set(next)
	if a.accounts == nil && a.matrix != nil {
		a.matrix.SetMediaCacheMaxAge(config.MediaCacheMaxAge(next))
	}
	a.prefsStore.Save(func(p *config.Preferences) {
		p.MediaCacheMaxAgeDays = next
	})
}

func (a *App) setHistoryMaxAgeDays(next int) {
	if a.historyMaxAgeDays.Get() == next {
		return
	}
	a.historyMaxAgeDays.Set(next)
	if a.accounts == nil && a.matrix != nil {
		a.matrix.SetHistoryMaxAge(config.HistoryMaxAge(next))
	}
	a.prefsStore.Save(func(p *config.Preferences) {
		p.HistoryMaxAgeDays = next
	})
}

func (a *App) setKeepSentMedia(keep bool) {
	a.keepSentMedia.Set(keep)
	if a.accounts == nil && a.matrix != nil {
		a.matrix.SetKeepSentMedia(keep)
	}
	a.prefsStore.Save(func(p *config.Preferences) { p.KeepSentMedia = keep })
}

func (a *App) setAppearance(cx *core.Scope, mode config.AppearanceMode) {
	if a.appearance != nil {
		a.appearance.Set(mode)
	}
	cx.SetAppearance(coreAppearance(mode))
	a.prefsStore.Save(func(p *config.Preferences) {
		p.Theme = ""
		p.Appearance = mode
	})
}

// setScheme chooses the color scheme variant shown in one appearance.
func (a *App) setScheme(dark bool, id string) {
	if a.darkScheme != nil {
		if dark {
			a.darkScheme.Set(id)
		} else {
			a.lightScheme.Set(id)
		}
	}
	a.prefsStore.Save(func(p *config.Preferences) {
		p.Theme = ""
		if dark {
			p.DarkScheme = id
		} else {
			p.LightScheme = id
		}
	})
}

func (a *App) setContrast(c config.Contrast) {
	if a.contrast != nil {
		a.contrast.Set(c)
	}
	a.prefsStore.Save(func(p *config.Preferences) { p.Contrast = c })
}

// previewAccentColor shows accent without saving it, as while a color is dragged.
func (a *App) previewAccentColor(accent config.AccentChoice) {
	if a.accentColor != nil {
		a.accentColor.Set(accent)
	}
}

func (a *App) setAccentColor(accent config.AccentChoice) {
	a.previewAccentColor(accent)
	a.prefsStore.Save(func(p *config.Preferences) {
		p.Theme = ""
		p.Accent = accent
	})
}

func (a *App) toggleTheme(cx *core.Scope) {
	next := config.AppearanceDark
	if a.isDark() {
		next = config.AppearanceLight
	}
	a.setAppearance(cx, next)
	if next == config.AppearanceLight {
		a.showToast(locales.AppearanceToastLight(cx))
	} else {
		a.showToast(locales.AppearanceToastDark(cx))
	}
}

func (a *App) setLanguage(cx *core.Scope, lang string) {
	if a.language != nil {
		a.language.Set(lang)
	}
	cx.SetLocale(lang)
	a.prefsStore.Save(func(p *config.Preferences) {
		p.Language = lang
	})
}

func (a *App) sendKeyMode() config.SendKeyMode {
	if a.sendKey == nil {
		return config.SendKeyEnter
	}
	return a.sendKey.Get()
}

func (a *App) setSendKey(mode config.SendKeyMode) {
	if mode != config.SendKeyShiftEnter {
		mode = config.SendKeyEnter
	}
	if a.sendKey != nil {
		a.sendKey.Set(mode)
	}
	if a.prefsStore != nil {
		a.prefsStore.Save(func(p *config.Preferences) {
			p.SendKey = mode
		})
	}
}

func (a *App) publicRoomSearchMode() config.PublicRoomSearchMode {
	if a.publicRoomSearch == nil {
		return config.PublicRoomSearchServer
	}
	return a.publicRoomSearch.Get()
}

func (a *App) setPublicRoomSearch(mode config.PublicRoomSearchMode) {
	if mode != config.PublicRoomSearchLocal {
		mode = config.PublicRoomSearchServer
	}
	if a.publicRoomSearch != nil {
		a.publicRoomSearch.Set(mode)
	}
	if a.prefsStore != nil {
		a.prefsStore.Save(func(p *config.Preferences) {
			p.PublicRoomSearch = mode
		})
	}
}

// publicRoomSearchOnServer reports whether message search in a public room
// should query the homeserver (true) or the local index (false), applying any
// per-room override over the General default.
func (a *App) publicRoomSearchOnServer(roomID id.RoomID) bool {
	if a.publicRoomSearchRev != nil {
		_ = a.publicRoomSearchRev.Get()
	}
	defaultMode := a.publicRoomSearchMode()
	if roomID != "" {
		switch a.accountPrefs().PublicRoomSearchOverride(string(roomID)) {
		case config.RoomSearchServer:
			return true
		case config.RoomSearchLocal:
			return false
		}
	}
	return defaultMode != config.PublicRoomSearchLocal
}

// setPublicRoomSearchOverride memorizes a per-room search source override for
// roomID; choosing the current default clears the override so the room follows
// future default changes.
func (a *App) setPublicRoomSearchOverride(roomID id.RoomID, onServer bool) {
	if roomID == "" {
		return
	}
	defaultOnServer := a.publicRoomSearchMode() != config.PublicRoomSearchLocal
	override := config.RoomSearchDefault
	if onServer != defaultOnServer {
		if onServer {
			override = config.RoomSearchServer
		} else {
			override = config.RoomSearchLocal
		}
	}
	if a.accountPrefs().SetPublicRoomSearchOverride(string(roomID), override) {
		a.publishAccountEntry(config.SettingPublicRoomSearchRooms)
	}
}

func (a *App) setNameDisambiguation(on bool) {
	if a.nameDisambiguation.GetUntracked() == on {
		return
	}
	a.nameDisambiguation.Set(on)
	if a.accounts == nil && a.matrix != nil {
		go a.matrix.SetNameDisambiguation(on)
	}
	a.prefsStore.Save(func(p *config.Preferences) { p.NoNameDisambiguation = !on })
}

func (a *App) toggleRightPane(pane string) {
	if pane != "thread" {
		a.closeThread()
	}
	if a.isWide() {
		if a.rightPane == nil {
			return
		}
		next := pane
		if a.rightPane.Get() == pane {
			next = ""
		}
		a.rightPane.Set(next)
		a.prefsStore.Save(func(p *config.Preferences) {
			p.ShowMembers = next == "members"
		})
		return
	}
	if a.rightPopup == nil {
		return
	}
	next := pane
	if a.rightPopup.Get() == pane {
		next = ""
	}
	a.rightPopup.Set(next)
}

func (a *App) openRightPane(pane string) {
	if pane != "thread" {
		a.closeThread()
	}
	if a.isWide() {
		if a.rightPane != nil {
			a.rightPane.Set(pane)
		}
		return
	}
	if a.rightPopup != nil {
		a.rightPopup.Set(pane)
	}
}

func (a *App) isRightPaneActive(pane string) bool {
	if a.isWide() {
		return a.rightPane != nil && a.rightPane.Get() == pane
	}
	return a.rightPopup != nil && a.rightPopup.Get() == pane
}

func limitAction(err error) matrix.UserLimit {
	limit := matrix.UserLimitDetails(err)
	u, e := url.Parse(limit.InfoURI)
	if e != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
		return matrix.UserLimit{}
	}
	return limit
}

func (a *App) inlineMatrixError(msgs locales.Messages, err error) string {
	msg := formatMatrixError(msgs, err)
	if limit := limitAction(err); limit.InfoURI != "" {
		a.toastWithLimit(msg, limit)
	}
	return msg
}

func (a *App) showErrorToast(err error, msg string) { a.toastWithLimit(msg, limitAction(err)) }
func (a *App) showToast(msg string)                 { a.toastWithLimit(msg, matrix.UserLimit{}) }
func (a *App) toastWithLimit(msg string, limit matrix.UserLimit) {
	a.scopeMu.RLock()
	cx := a.rootCx
	a.scopeMu.RUnlock()
	if cx == nil || a.toastText == nil {
		return
	}
	cx.Post(func() {
		a.toastLimit.Set(limit)
		a.toastText.Set(msg)
	})
	a.toastMu.Lock()
	if a.toastTimer != nil {
		a.toastTimer.Stop()
	}
	duration := 2600 * time.Millisecond
	if limit.InfoURI != "" {
		duration = 10 * time.Second
	}
	a.toastTimer = time.AfterFunc(duration, func() {
		cx.Post(func() {
			if a.toastText.Get() == msg && a.toastLimit.Get() == limit {
				a.toastLimit.Set(matrix.UserLimit{})
				a.toastText.Set("")
			}
		})
	})
	a.toastMu.Unlock()
}

func (a *App) highlightMessage(eventID id.EventID) {
	if eventID == "" || a.highlightedEvent == nil {
		return
	}
	a.scopeMu.RLock()
	cx := a.rootCx
	a.scopeMu.RUnlock()

	a.highlightedEvent.Set(eventID)
	a.highlightMu.Lock()
	if a.highlightTimer != nil {
		a.highlightTimer.Stop()
	}
	a.highlightTimer = time.AfterFunc(1800*time.Millisecond, func() {
		if cx != nil {
			cx.Post(func() {
				if a.highlightedEvent != nil && a.highlightedEvent.Get() == eventID {
					a.highlightedEvent.Set("")
				}
			})
		}
	})
	a.highlightMu.Unlock()
}

// feedbackState holds the transient toast and message highlight.
type feedbackState struct {
	toastText        *core.Signal[string]
	toastLimit       *core.Signal[matrix.UserLimit]
	toastMu          sync.Mutex
	toastTimer       *time.Timer
	highlightedEvent *core.Signal[id.EventID]
	highlightMu      sync.Mutex
	highlightTimer   *time.Timer
}

func (a *App) interfaceScalePct() int {
	if a.interfaceScale == nil {
		return config.DefaultInterfaceScale
	}
	return a.interfaceScale.Get()
}

// setInterfaceScale saves pct and builds the interface again at that scale.
func (a *App) setInterfaceScale(pct int) {
	pct = config.NormalizeInterfaceScale(pct)
	if a.interfaceScale.GetUntracked() == pct {
		return
	}
	setUIScale(pct)
	gap := uiPt(core.Points(config.NormalizeChatMessageGroupGap(a.chatMessageGroupGap.GetUntracked())))
	a.chatView.reflow(func(l *chatLayout) bool {
		if !l.SetMessageGroupGap(gap) {
			l.InvalidateUnmountedHeights()
		}
		return true
	})
	a.interfaceScale.Set(pct)
	a.prefsStore.Save(func(p *config.Preferences) { p.InterfaceScale = pct })
}

func (a *App) chatTextPt(base core.Points) core.Points { return scalePt(base, a.chatTextScaleFactor()) }

func (a *App) chatTextScalePct() int {
	if a.chatTextScale == nil {
		return config.DefaultChatTextScale
	}
	return a.chatTextScale.Get()
}

func (a *App) chatTextScaleFactor() float32 { return float32(a.chatTextScalePct()) / 100 }

func (a *App) setChatTextScale(pct int) {
	pct = config.NormalizeChatTextScale(pct)
	if a.chatTextScale.GetUntracked() == pct {
		return
	}
	a.chatTextScale.Set(pct)
	a.prefsStore.Save(func(p *config.Preferences) { p.ChatTextScale = pct })
}

func (a *App) chatImageScalePct() int {
	if a.chatImageScale == nil {
		return config.DefaultChatImageScale
	}
	return a.chatImageScale.Get()
}

func (a *App) chatImageScaleFactor() float32 { return float32(a.chatImageScalePct()) / 100 }

func (a *App) setChatImageScale(pct int) {
	pct = config.NormalizeChatImageScale(pct)
	if a.chatImageScale.GetUntracked() == pct {
		return
	}
	a.chatImageScale.Set(pct)
	a.prefsStore.Save(func(p *config.Preferences) { p.ChatImageScale = pct })
}

func (a *App) chatMessageGroupGapVal() int {
	if a.chatMessageGroupGap == nil {
		return config.DefaultChatMessageGroupGap
	}
	return a.chatMessageGroupGap.Get()
}

func (a *App) chatMessageGroupGapPt() core.Points {
	return uiPt(core.Points(a.chatMessageGroupGapVal()))
}

func (a *App) setChatMessageGroupGap(pt int) {
	pt = config.NormalizeChatMessageGroupGap(pt)
	if a.chatMessageGroupGap.GetUntracked() == pt {
		return
	}
	a.chatMessageGroupGap.Set(pt)
	a.prefsStore.Save(func(p *config.Preferences) { p.ChatMessageGroupGap = pt })
}

func (a *App) messageRowHeadSpacing() (marginTop, padTop core.Points) {
	return messageRowHeadSpacing(a.chatMessageGroupGapPt())
}

func (a *App) uiFontFamilyName() string {
	if a.uiFontFamily == nil {
		return ""
	}
	return a.uiFontFamily.Get()
}

func (a *App) chatFontFamilyName() string {
	if a.chatFontFamily == nil {
		return ""
	}
	return a.chatFontFamily.Get()
}

func (a *App) monoFontFamilyName() string {
	if a.monoFontFamily == nil {
		return ""
	}
	return a.monoFontFamily.Get()
}

func (a *App) effectiveUIFontFamily() string {
	return config.FormatUIFontStack(a.uiFontFamilyName())
}

// effectiveUIFontFamilyOverride resets inherited chat typography back to the UI
// font inside overlays (menus, popovers, tooltips) mounted under chat timelines.
func (a *App) effectiveUIFontFamilyOverride() string {
	if f := a.effectiveUIFontFamily(); f != "" {
		return f
	}
	if a.chatFontFamilyName() != "" {
		return "system-ui"
	}
	return ""
}

func (a *App) effectiveChatFontFamily() string {
	return config.FormatChatFontStack(a.chatFontFamilyName(), a.uiFontFamilyName())
}

func (a *App) effectiveMonoFontFamily() string {
	return config.FormatMonoFontStack(a.monoFontFamilyName())
}

func (a *App) setUIFontFamily(name string) {
	name = config.NormalizeFontFamily(name)
	if a.uiFontFamily.GetUntracked() == name {
		return
	}
	a.uiFontFamily.Set(name)
	a.prefsStore.Save(func(p *config.Preferences) { p.FontFamily = name })
}

func (a *App) setChatFontFamily(name string) {
	name = config.NormalizeFontFamily(name)
	if a.chatFontFamily.GetUntracked() == name {
		return
	}
	a.chatFontFamily.Set(name)
	a.prefsStore.Save(func(p *config.Preferences) { p.ChatFontFamily = name })
}

func (a *App) setMonoFontFamily(name string) {
	name = config.NormalizeFontFamily(name)
	if a.monoFontFamily.GetUntracked() == name {
		return
	}
	a.monoFontFamily.Set(name)
	a.prefsStore.Save(func(p *config.Preferences) { p.MonoFontFamily = name })
}

func (a *App) loadSystemFonts() []core.SystemFontFamily {
	if a.systemFontsLoader != nil {
		return a.systemFontsLoader()
	}
	return core.SystemFonts()
}
