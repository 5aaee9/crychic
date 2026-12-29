// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"net/url"
	"reflect"
	"runtime/debug"
	"slices"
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
	chatHidesJoinLeaves() bool
	chatHidesDeletedMessages() bool
	chatStore() *state.Store
	// chatMatrix returns the bound Matrix service for homeserver-backed
	// operations, or nil in local-only mode.
	chatMatrix() *matrix.Service
	// chatLocalMatrix returns a service for local store writes even when no
	// service is bound; it is never nil when chatStore is non-nil.
	chatLocalMatrix() *matrix.Service
	chatRevSignal() *core.Signal[uint64]
	chatStateChanged()
	chatSelectedRoomSignal() *core.Signal[id.RoomID]
	chatInitialRoom() id.RoomID
	chatActivePaneSignal() *core.Signal[singlePane]
	chatInviteOpen() bool
	previewFor(id.RoomID) *roomPreview
	chatRootScope() *core.Scope
	isSinglePane() bool
	showToast(msg string)
	navigateRoom(roomID id.RoomID)
	highlightMessage(eventID id.EventID)
	clearMessageSelectionPress()
	noteInput()
	chatComposerTargetEvent() id.EventID
	chatSelectionActive() bool
}

func (a *App) chatIgnoredMessagesMode() config.IgnoredMessageMode {
	if a.ignoredMessagesMode == nil {
		return config.IgnoredMessagesHide
	}
	return a.ignoredMessagesMode.Get()
}
func (a *App) chatHidesJoinLeaves() bool {
	return a.showJoinLeaves != nil && !a.showJoinLeaves.Get()
}
func (a *App) chatHidesDeletedMessages() bool {
	return a.showDeletedMessages != nil && !a.showDeletedMessages.Get()
}
func (a *App) chatStore() *state.Store     { return a.store }
func (a *App) chatMatrix() *matrix.Service { return a.matrix }

func (a *App) chatRevSignal() *core.Signal[uint64] {
	if a.activeRoomTimelineRev == nil {
		return a.rev
	}
	return a.activeRoomTimelineRev
}

func (a *App) chatStateChanged() {
	a.notifyStoreChange()
}

func (a *App) notifyStoreChange() {
	if a.rev != nil {
		a.rev.Update(func(n uint64) uint64 { return n + 1 })
	}
}

func (a *App) notifyServiceChanged() {
	if a.serviceRev != nil {
		a.serviceRev.Update(func(n uint64) uint64 { return n + 1 })
		return
	}
	a.notifyStoreChange()
}

func (a *App) chatLocalMatrix() *matrix.Service                { return a.localMatrix() }
func (a *App) chatSelectedRoomSignal() *core.Signal[id.RoomID] { return a.selectedRoom }
func (a *App) chatInitialRoom() id.RoomID                      { return a.initialRoom }
func (a *App) chatActivePaneSignal() *core.Signal[singlePane]  { return a.activePane }
func (a *App) chatInviteOpen() bool {
	return a.selectedInvite != nil && a.selectedInvite.Get() != ""
}

func (a *App) hasComposerTarget() bool {
	if a.composer == nil {
		return false
	}
	if r := a.composer.replyTo.Get(); r != nil && r.EventID != "" {
		return true
	}
	if e := a.composer.editing.Get(); e != nil && e.EventID != "" {
		return true
	}
	return false
}

func (a *App) chatComposerTargetEvent() id.EventID {
	if a.composer == nil {
		return ""
	}
	if r := a.composer.replyTo.GetUntracked(); r != nil && r.EventID != "" {
		return r.EventID
	}
	if e := a.composer.editing.GetUntracked(); e != nil && e.EventID != "" {
		return e.EventID
	}
	return ""
}

func (a *App) chatSelectionActive() bool {
	return a.hasSelectedMessagesUntracked()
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

func (a *App) bindTypingService(svc *matrix.Service) {
	if a.typingService == svc {
		return
	}
	if a.typingService != nil {
		a.typingService.SetTypingHandler(nil)
	}
	a.typingService = svc
	if svc != nil {
		svc.SetTypingHandler(a.notifyTyping)
	}
}

func (a *App) notifyTyping(rid id.RoomID) {
	a.postToRoot(func(*core.Scope) {
		if rid == a.selectedRoom.GetUntracked() {
			a.refreshTyping(rid)
		}
	})
}

// Only the visible room needs a signal. Switching rooms reads the latest store
// snapshot, including changes received while the room was off screen.
func (a *App) refreshTyping(rid id.RoomID) {
	var names []string
	if rid != "" && a.store != nil {
		a.store.WithRLock(func(st *state.Store) {
			names = slices.Clone(st.Typing[rid])
		})
	}
	a.typingNames.Set(names)
}

// serviceRevision holds the service state that is cheap to compare, for
// changes that share a batch with a store change.
type serviceRevision struct {
	service                              *matrix.Service
	caps                                 matrix.ServerCapabilities
	mediaRetry, previewRetry, imagePacks uint64
}

func (r serviceRevision) same(o serviceRevision) bool {
	return r.service == o.service && r.mediaRetry == o.mediaRetry && r.previewRetry == o.previewRetry &&
		r.imagePacks == o.imagePacks && reflect.DeepEqual(r.caps, o.caps)
}

func (a *App) currentService() serviceRevision {
	rev := serviceRevision{
		service:    a.matrix,
		caps:       a.serverCapabilities(),
		mediaRetry: a.mediaManager().RetryGeneration(),
		imagePacks: a.matrix.ImagePackDiscoveryRevision(),
	}
	if p := a.urlPreviewService(); p != nil {
		rev.previewRetry = p.URLPreviewRetryGeneration()
	}
	return rev
}

// AccountManager, local edits and NotifyStateChanged all publish through rev.
// Compare once per reactive batch, including callers that update rev directly.
func (a *App) followRoomRevisions(cx *core.Scope) {
	var previous, previousAuth state.RoomRevisions
	var account string
	var trust accountTrustLevel
	var authStore *state.Store
	var service serviceRevision
	var published uint64
	cx.Effect(func() {
		rev := a.rev.Get()
		nextAccount, rid := a.activeAccountID.Get(), a.selectedRoom.Get()
		switched := nextAccount != account
		if switched {
			account = nextAccount
			previous = state.RoomRevisions{}
		}
		var changes state.RoomChanges
		if a.store != nil {
			a.store.WithRLock(func(st *state.Store) {
				changes = previous.AdvanceLocked(st, rid)
				if next := accountEncryptionTrust(st.Account); next != trust {
					trust = next
					changes.ActiveTimeline = true
				}
			})
		}
		// Sign-in reads the pending account, whose store is not a.store while
		// an account is being added.
		if next := a.authStore(); next != authStore {
			authStore = next
			changes.Account = true
		}
		if authStore != nil && authStore != a.store {
			authStore.WithRLock(func(st *state.Store) {
				if previousAuth.AdvanceLocked(st, "").Account {
					changes.Account = true
				}
			})
		}

		notices := rev - published
		published = rev
		explicit := a.explicitStateChange
		a.explicitStateChange = false
		unchanged := changes == (state.RoomChanges{})
		nextService := core.Untracked(cx, a.currentService)
		// Service state has no revision of its own. A notice the store does not
		// explain is about the service, and so may be one of several in a batch.
		serviceChanged := switched || explicit || changes.Unattributed || !nextService.same(service) ||
			notices > 1 || (notices == 1 && unchanged)
		service = nextService
		// Explicit refreshes can also invalidate inputs outside the store.
		if explicit && unchanged {
			changes = state.AllRoomChanges()
		}

		for _, domain := range []struct {
			changed bool
			rev     *core.Signal[uint64]
		}{
			{changes.RoomList, a.roomListRev},
			{changes.ActiveTimeline, a.activeRoomTimelineRev},
			{changes.Account, a.accountStateRev},
			{changes.Members, a.membersRev},
			{changes.Presence, a.presenceRev},
			{changes.Calls, a.callsRev},
			{changes.Threads, a.threadsRev},
			{changes.Invites, a.invitesRev},
			{changes.Scheduled, a.scheduledRev},
			{serviceChanged, a.serviceRev},
		} {
			// Root observers survive account switches. Reset their counters in
			// this same batch before publishing the new store's first snapshot.
			if switched {
				domain.rev.Set(0)
			}
			if domain.changed {
				domain.rev.Update(func(n uint64) uint64 { return n + 1 })
			}
		}
	})
}

// observeDomain subscribes to domain, or to every change before Root has
// created the domain signals.
func (a *App) observeDomain(domain *core.Signal[uint64]) {
	if domain == nil {
		domain = a.rev
	}
	if domain != nil {
		_ = domain.Get()
	}
}

func (a *App) observeRoomList()       { a.observeDomain(a.roomListRev) }
func (a *App) observeActiveTimeline() { a.observeDomain(a.activeRoomTimelineRev) }

// observeAccountState also follows the account being signed in to.
func (a *App) observeAccountState() { a.observeDomain(a.accountStateRev) }
func (a *App) observeMembers()      { a.observeDomain(a.membersRev) }
func (a *App) observePresence()     { a.observeDomain(a.presenceRev) }
func (a *App) observeCalls()        { a.observeDomain(a.callsRev) }
func (a *App) observeThreads()      { a.observeDomain(a.threadsRev) }
func (a *App) observeInvites()      { a.observeDomain(a.invitesRev) }
func (a *App) observeScheduled()    { a.observeDomain(a.scheduledRev) }

// observeService follows state read from the Matrix service, such as server
// capabilities, push and devices, and refreshes requested without a store change.
func (a *App) observeService() { a.observeDomain(a.serviceRev) }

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
		if mgr := a.mediaManager(); a.mediaRetryGen != nil && mgr != nil {
			if gen := mgr.RetryGeneration(); gen != a.mediaRetryGen.GetUntracked() {
				a.mediaRetryGen.Set(gen)
			}
		}
		if p := a.urlPreviewService(); a.linkPreviewRetryGen != nil && p != nil {
			if gen := p.URLPreviewRetryGeneration(); gen != a.linkPreviewRetryGen.GetUntracked() {
				a.linkPreviewRetryGen.Set(gen)
			}
		}
		a.syncUIOnStateChange()
		a.explicitStateChange = true
		a.notifyStoreChange()
	})
}

// setMediaMemory bounds the media cache in memory to mb megabytes and
// items items, at once and for later launches.
func (a *App) setMediaMemory(mb, items int) {
	a.savePrefs(func(p *config.Preferences) {
		p.MemoryCacheMB = min(max(mb, config.MinMemoryCacheMB), config.MaxMemoryCacheMB)
		p.MemoryCacheItems = min(max(items, config.MinMemoryCacheItems), config.MaxMemoryCacheItems)
	})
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

// fitMediaCache pins p's in-memory media cache to a quarter of a low memory
// limit, and returns it to a selectable option once the limit is raised or
// disabled.
func fitMediaCache(p *config.Preferences) {
	if memoryLimitForcesMediaCache(p.MemoryLimitEnabled, p.MemoryLimitMB) {
		p.MemoryCacheMB = p.EffectiveMemoryCacheMB()
	} else {
		p.MemoryCacheMB = mediaCacheSizeOption(p.MemoryCacheMB)
	}
}

// setMemoryLimitEnabled turns the Go runtime soft memory limit on or off.
func (a *App) setMemoryLimitEnabled(on bool) {
	if a.memoryLimitEnabled.GetUntracked() == on {
		return
	}
	a.savePrefs(func(p *config.Preferences) {
		p.MemoryLimitEnabled = on
		fitMediaCache(p)
	})
}

// setIdleReclaim turns giving memory back while the app is idle on or off.
func (a *App) setIdleReclaim(on bool) {
	a.savePrefs(func(p *config.Preferences) { p.NoIdleReclaim = !on })
}

// setMemoryLimitMB sets the Go runtime soft memory limit in megabytes.
func (a *App) setMemoryLimitMB(mb int) {
	mb = min(max(mb, config.MinMemoryLimitMB), config.MaxMemoryLimitMB)
	if a.memoryLimitMB.GetUntracked() == mb {
		return
	}
	a.savePrefs(func(p *config.Preferences) {
		p.MemoryLimitMB = mb
		fitMediaCache(p)
	})
}

func (a *App) setMediaCacheMB(next int) {
	a.savePrefs(func(p *config.Preferences) { p.MediaCacheMB = next })
}

func (a *App) setMediaCacheMaxAgeDays(next int) {
	a.savePrefs(func(p *config.Preferences) { p.MediaCacheMaxAgeDays = next })
}

func (a *App) setHistoryMaxAgeDays(next int) {
	a.savePrefs(func(p *config.Preferences) { p.HistoryMaxAgeDays = next })
}

func (a *App) setKeepSentMedia(keep bool) {
	a.savePrefs(func(p *config.Preferences) { p.KeepSentMedia = keep })
}

func (a *App) setAppearance(mode config.AppearanceMode) {
	a.savePrefs(func(p *config.Preferences) {
		p.Theme = ""
		p.Appearance = mode
	})
}

// setScheme chooses the color scheme variant shown in one appearance.
func (a *App) setScheme(dark bool, id string) {
	a.savePrefs(func(p *config.Preferences) {
		p.Theme = ""
		if dark {
			p.DarkScheme = id
		} else {
			p.LightScheme = id
		}
	})
}

func (a *App) setContrast(c config.Contrast) {
	a.savePrefs(func(p *config.Preferences) { p.Contrast = c })
}

// previewAccentColor shows accent without saving it, as while a color is dragged.
func (a *App) previewAccentColor(accent config.AccentChoice) { a.accentPreview.Set(&accent) }

func (a *App) setAccentColor(accent config.AccentChoice) {
	a.savePrefs(func(p *config.Preferences) {
		p.Theme = ""
		p.Accent = accent
	})
	a.accentPreview.Set(nil)
}

func (a *App) toggleTheme(cx *core.Scope) {
	next := config.AppearanceDark
	if a.isDark() {
		next = config.AppearanceLight
	}
	a.setAppearance(next)
	if next == config.AppearanceLight {
		a.showToast(locales.AppearanceToastLight(cx))
	} else {
		a.showToast(locales.AppearanceToastDark(cx))
	}
}

func (a *App) setLanguage(lang string) {
	a.savePrefs(func(p *config.Preferences) { p.Language = lang })
}

func (a *App) sendKeyMode() config.SendKeyMode {
	if a.sendKey == nil {
		return config.SendKeyEnter
	}
	return a.sendKey.Get()
}

func (a *App) setSendKey(mode config.SendKeyMode) {
	if mode != config.SendKeyShiftEnter && mode != config.SendKeyCtrlEnter {
		mode = config.SendKeyEnter
	}
	a.savePrefs(func(p *config.Preferences) { p.SendKey = mode })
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
	a.savePrefs(func(p *config.Preferences) { p.PublicRoomSearch = mode })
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
	a.savePrefs(func(p *config.Preferences) { p.NoNameDisambiguation = !on })
}

func (a *App) setAutoSpacing(on bool) {
	a.savePrefs(func(p *config.Preferences) { p.AutoSpacing = on })
}

func (a *App) setShowJoinLeaves(show bool) {
	a.savePrefs(func(p *config.Preferences) { p.HideJoinLeaves = !show })
}

func (a *App) setShowDeletedMessages(show bool) {
	a.savePrefs(func(p *config.Preferences) { p.HideDeletedMessages = !show })
}

func (a *App) toggleRightPane(pane string) {
	if pane != "thread" {
		a.closeThread()
	}
	if a.allowsRightPane() {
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
	if a.allowsRightPane() {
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
	if a.allowsRightPane() {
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
	duration := 2600 * time.Millisecond
	if limit.InfoURI != "" {
		duration = 10 * time.Second
	}
	cx.Post(func() {
		if a.toastTimer != nil {
			a.toastTimer.Cancel()
		}
		if a.toastTimer == nil || a.toastTimer.cx != cx {
			a.toastTimer = newScopeTimer(cx)
		}
		a.toastLimit.Set(limit)
		a.toastText.Set(msg)
		a.toastTimer.After(duration, func() {
			a.toastText.Set("")
			a.toastLimit.Set(matrix.UserLimit{})
		})
	})
}

func (a *App) highlightMessage(eventID id.EventID) {
	if eventID == "" || a.highlightedEvent == nil {
		return
	}
	a.scopeMu.RLock()
	cx := a.rootCx
	a.scopeMu.RUnlock()

	a.highlightedEvent.Set(eventID)
	if a.highlightTimer != nil {
		a.highlightTimer.Cancel()
	}
	if cx == nil {
		return
	}
	if a.highlightTimer == nil || a.highlightTimer.cx != cx {
		a.highlightTimer = newScopeTimer(cx)
	}
	a.highlightTimer.After(1800*time.Millisecond, func() { a.highlightedEvent.Set("") })
}

// feedbackState holds the transient toast and message highlight.
type feedbackState struct {
	toastText        *core.Signal[string]
	toastLimit       *core.Signal[matrix.UserLimit]
	toastTimer       *scopeTimer
	highlightedEvent *core.Signal[id.EventID]
	highlightTimer   *scopeTimer
}

func (a *App) interfaceScalePct() int {
	if a.interfaceScale == nil {
		return config.DefaultInterfaceScale
	}
	return a.interfaceScale.Get()
}

// setInterfaceScale saves pct and builds the interface again at that scale.
func (a *App) setInterfaceScale(pct int) {
	a.savePrefs(func(p *config.Preferences) { p.InterfaceScale = config.NormalizeInterfaceScale(pct) })
}

func (a *App) applyInterfaceScale(pct, groupGap int) {
	if a.effectiveUIScale != nil {
		setEffectiveUIScale(a.effectiveUIScale.GetUntracked())
	} else {
		setUIScale(pct)
	}
	_ = groupGap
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
	a.savePrefs(func(p *config.Preferences) { p.ChatTextScale = config.NormalizeChatTextScale(pct) })
}

func (a *App) chatImageScalePct() int {
	if a.chatImageScale == nil {
		return config.DefaultChatImageScale
	}
	return a.chatImageScale.Get()
}

func (a *App) chatImageScaleFactor() float32 { return float32(a.chatImageScalePct()) / 100 }

func (a *App) setChatImageScale(pct int) {
	a.savePrefs(func(p *config.Preferences) { p.ChatImageScale = config.NormalizeChatImageScale(pct) })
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
	a.savePrefs(func(p *config.Preferences) { p.ChatMessageGroupGap = config.NormalizeChatMessageGroupGap(pt) })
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
	a.savePrefs(func(p *config.Preferences) { p.FontFamily = config.NormalizeFontFamily(name) })
}

func (a *App) setChatFontFamily(name string) {
	a.savePrefs(func(p *config.Preferences) { p.ChatFontFamily = config.NormalizeFontFamily(name) })
}

func (a *App) setMonoFontFamily(name string) {
	a.savePrefs(func(p *config.Preferences) { p.MonoFontFamily = config.NormalizeFontFamily(name) })
}

func (a *App) loadSystemFonts() []core.SystemFontFamily {
	if a.systemFontsLoader != nil {
		return a.systemFontsLoader()
	}
	return core.SystemFonts()
}
