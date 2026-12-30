// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"

	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/rs/zerolog"
	"maunium.net/go/mautrix/id"

	"crychic/internal/custody"
	"crychic/internal/matrix"
	"crychic/internal/netfault"
	"crychic/internal/state"
	"crychic/internal/theme"
	"crychic/internal/uiprof"
)

// SetInitialRoom sets the room shown when Root mounts.
func (a *App) SetInitialRoom(roomID id.RoomID) {
	a.initialRoom = roomID
}

// SetProfiler attaches an optional UI flight recorder (nil disables tracing).
func (a *App) SetProfiler(p *uiprof.Recorder) {
	a.prof = p
	if a.chatView != nil {
		if a.chatView.prof != nil {
			a.chatView.prof.Close()
		}
		if p != nil {
			mon := newChatTraceMonitor(p)
			p.OnClose(mon.Close)
			a.chatView.prof = mon
		} else {
			a.chatView.prof = nil
		}
	}
}

// SetStartupRetry sets the action used by the startup error page.
func (a *App) SetStartupRetry(fn func()) {
	if a.startupMode == startupDowngrade {
		return
	}
	a.startupRetry = fn
}

func (a *App) SetStartupMigration(mode custody.DatabaseMode) {
	a.startupMigration = mode
	if a.startupMigrationSig != nil {
		a.startupMigrationSig.Set(mode)
	}
}

// SetStartupLoading shows the startup loading page. It may run before Root.
func (a *App) SetStartupLoading() {
	if a.startupMode == startupDowngrade {
		return
	}
	a.startupMode = "loading"
	if a.startupState != nil {
		a.startupState.Set("loading")
	}
}

// SetStartupError shows the startup error page. It may run before Root.
func (a *App) SetStartupError() {
	if a.startupMode == startupDowngrade {
		return
	}
	a.startupMode = "error"
	if a.startupState != nil {
		a.startupState.Set("error")
	}
}

// SetStartupReady hands the UI to the normal login or workspace view.
func (a *App) SetStartupReady() {
	if a.startupMode == startupDowngrade {
		return
	}
	a.startupMode = "ready"
	if a.startupState != nil {
		a.startupState.Set("ready")
	}
}

// syncUIOnStateChange reconciles open room/dialogs after store updates,
// handling rooms that were forgotten on another device or became read-only.
func (a *App) syncUIOnStateChange() {
	if a.store == nil {
		return
	}
	if a.selectedSpace != nil {
		if sid := a.selectedSpace.GetUntracked(); a.isLeftRoom(sid) {
			a.selectSpace(state.SpaceIDHome)
		}
	}
	if a.selectedRoom != nil {
		if rid := a.selectedRoom.GetUntracked(); rid != "" {
			preview := a.previewFor(rid)
			if preview != nil && preview.details.GetUntracked().ID != "" {
				rid = preview.details.GetUntracked().ID
			}
			var joined, left bool
			a.store.WithRLock(func(st *state.Store) {
				joined = st.Rooms[rid] != nil
				left = st.LeftRooms[rid] != nil
			})
			switch {
			case preview != nil:
				if (joined || left) && a.selectedInvite.GetUntracked() == "" && a.roomOpen.targetUntracked() == "" {
					a.selectRoom(rid)
				}
			case !joined && !left:
				a.cleanupForgottenRoomUI(rid)
			case left:
				if a.threadRoot != nil && a.threadRoot.GetUntracked() != "" {
					a.closeThread()
				}
				if a.composer != nil {
					if a.composer.text.GetUntracked() != "" {
						a.composer.clearDraftTranslation()
						a.composer.text.Set("")
					}
					if a.composer.replyTo.GetUntracked() != nil {
						a.composer.replyTo.Set(nil)
					}
					if a.composer.editing.GetUntracked() != nil {
						a.composer.editing.Set(nil)
					}
				}
				a.saveComposerDraft(composerTarget{Room: rid}, "")
				if a.rightPane != nil {
					if p := a.rightPane.GetUntracked(); p == emojiRightPane || p == "thread" || p == "threads" {
						a.rightPane.Set("")
					}
				}
			}
		}
	}
	if a.detailsRoom != nil {
		if rid := a.detailsRoom.GetUntracked(); rid != "" {
			d := a.detailsData.GetUntracked()
			if d != nil && !d.Unjoined {
				var exists bool
				a.store.WithRLock(func(st *state.Store) {
					exists = st.Rooms[rid] != nil || st.LeftRooms[rid] != nil
				})
				if !exists {
					a.detailsRoom.Set("")
				}
			}
		}
	}
}

// Root builds the root component tree once; signals drive all updates.
func (a *App) Root(cx *core.Scope) core.Node {
	prefs := a.prefsStore.Get()
	a.scopeMu.Lock()
	a.rootCx = cx
	a.scopeMu.Unlock()
	cx.OnMemoryPressure(a.handleMemoryPressure)
	a.startupState = core.NewSignal(cx, a.startupMode)
	a.startupMigrationSig = core.NewSignal(cx, a.startupMigration)
	if a.startupMode == startupPending {
		newScopeTimer(cx).After(startupProgressDelay, func() {
			if a.startupState.Get() == startupPending {
				a.SetStartupLoading()
			}
		})
	}
	a.initPrefs(cx)
	a.initThemeSignals(cx)
	textview.Provide(cx, a.richTextPlugins()...)
	cx.SetAppearance(coreAppearance(prefs.Appearance))
	if prefs.Language != "" {
		cx.SetLocale(prefs.Language)
	}
	cx.SetScrollbars(appScrollbarMaker(cx, 0))

	initialSpace, initialRoom := id.RoomID(state.SpaceIDHome), a.initialRoom
	if a.matrix != nil {
		initialSpace = a.matrix.ActiveSpace()
	}

	a.proxyRouteRev = core.NewSignal(cx, uint64(0))
	a.proxySaving = core.NewSignal(cx, false)
	a.initAccountPrefs(cx)
	a.initTranslation(cx, a.effectiveTranslationPrefs())
	a.initTranscription(cx, prefs.Transcription)
	a.historyStatsRev = core.NewSignal(cx, uint64(0))
	applyGoMemoryLimit(prefs.MemoryLimitEnabled, prefs.MemoryLimitMB)
	a.watchIdleReclaim(cx)
	a.watchBackgroundFlush(cx)
	a.notifyPermission = core.NewSignal(cx, core.NotificationsNotAsked)
	a.roomNotifyPending = newKeyedValues[accountRoomKey, pendingRoomNotify](cx)
	a.pendingOps = newKeyedValues[accountRoomKey, int](cx)
	a.messageOps = newKeyedValues[messageOp, int](cx)
	a.dismissedPins = newKeyedValues[accountRoomKey, id.EventID](cx)
	a.dismissedTimelineOrder = newKeyedValues[accountRoomKey, bool](cx)
	a.galleryModes = newKeyedValues[accountTarget, galleryMode](cx)
	a.composerDrafts = newKeyedValues[accountTarget, string](cx)
	a.netFault = core.NewSignal(cx, netfault.Get())
	a.logLevel = core.NewSignal(cx, zerolog.GlobalLevel())
	a.previewURLEnabled = core.NewSignal(cx, a.serverCapabilities().PreviewURLEnabled)
	a.mediaRetryGen = core.NewSignal(cx, uint64(0))
	a.linkPreviewRetryGen = core.NewSignal(cx, uint64(0))
	a.rev = core.NewSignal(cx, uint64(1))
	a.roomListRev = core.NewSignal(cx, uint64(0))
	a.activeRoomTimelineRev = core.NewSignal(cx, uint64(0))
	a.accountStateRev = core.NewSignal(cx, uint64(0))
	a.membersRev = core.NewSignal(cx, uint64(0))
	a.presenceRev = core.NewSignal(cx, uint64(0))
	a.callsRev = core.NewSignal(cx, uint64(0))
	a.threadsRev = core.NewSignal(cx, uint64(0))
	a.invitesRev = core.NewSignal(cx, uint64(0))
	a.scheduledRev = core.NewSignal(cx, uint64(0))
	a.serviceRev = core.NewSignal(cx, uint64(0))
	a.activeAccountID = core.NewSignal(cx, a.activeAccountKey())
	a.addingAccount = core.NewSignal(cx, false)
	a.loginSessionErr = core.NewSignalFunc(cx, error(nil), nil)
	a.accountRev = core.NewSignal(cx, uint64(1))
	lastWidth := float32(prefs.WindowWidth)
	a.rawWidth = core.NewMemo(cx, func() float32 {
		if width := cx.Env().Window().Width; width > 0 {
			return float32(width)
		}
		return lastWidth
	})
	a.verticalBar.init(cx)
	a.effectiveUIScale = core.NewMemo(cx, func() float32 {
		env := cx.Env()
		scale := uiScaleForEnv(env.OS(), env.Idiom(), env.Window(), a.verticalBar.taken(), a.interfaceScalePct())
		setEffectiveUIScale(scale)
		return scale
	})
	setEffectiveUIScale(a.effectiveUIScale.GetUntracked())
	cx.Cleanup(func() { setEffectiveUIScale(0) })
	a.activePane = core.NewSignal(cx, paneRooms)
	initialRightPane := ""
	if prefs.ShowMembers {
		initialRightPane = "members"
	}
	a.selectedSpace = core.NewSignal(cx, initialSpace)
	a.selectedRoom = core.NewSignal(cx, initialRoom)
	a.followRoomRevisions(cx)
	a.typingNames = core.NewSignalFunc(cx, []string(nil), slices.Equal)
	cx.Effect(func() {
		// Account reloads can replace the service without changing the room ID.
		_ = a.activeAccountID.Get()
		a.observeService()
		a.bindTypingService(a.matrix)
		a.refreshTyping(a.selectedRoom.Get())
	})
	cx.Cleanup(func() { a.bindTypingService(nil) })
	a.previewRoom = core.NewSignal[*roomPreview](cx, nil)
	a.roomOpen.init(cx)
	a.selectedInvite = core.NewSignal[id.RoomID](cx, "")
	a.rightPane = core.NewSignal(cx, initialRightPane)
	a.rightPopup = core.NewSignal(cx, "")
	a.leftRoomWidth = core.NewSignal(cx, core.Points(prefs.LeftSidebarWidth))
	a.spaceRailCollapsed = core.NewSignal(cx, prefs.SpaceRailCollapsed)
	a.composerMarkdownMode = core.NewSignal(cx, prefs.ComposerMarkdownMode)
	a.rightSidebarWidth = core.NewSignal(cx, core.Points(prefs.RightSidebarWidth))
	a.inviteCollapsed = core.NewSignal(cx, false)
	a.headerActions = core.NewSignalFunc(cx, normalizeHeaderActions(prefs.RoomHeaderActions), slices.Equal[[]headerAction])
	a.memberQuery = core.NewSignal(cx, "")
	a.composer = newComposerState(cx)
	a.composerFocus = core.NewSignal(cx, uint64(0))
	a.threadRoot = core.NewSignal[id.EventID](cx, "")
	a.threadComposer = newComposerState(cx)
	a.threadComposer.thread = a.threadRoot.Get
	a.notifications = newNotificationTracker()
	a.highlightedEvent = core.NewSignal[id.EventID](cx, "")
	a.selection = newMessageSelection(cx)
	a.batchDelete = core.NewSignal(cx, batchDeleteProgress{})
	cx.Effect(func() {
		_ = a.selectedRoom.Get()
		_ = a.previewRoom.Get()
		cx.Untrack(a.clearMessageSelection)
	})
	a.toastLimit = core.NewSignal(cx, matrix.UserLimit{})
	a.toastText = core.NewSignal(cx, "")
	provideUIEnv(cx, uiEnv{
		Roles:             a.roles,
		OverlayFontFamily: a.effectiveUIFontFamilyOverride,
	})
	a.initCalls(cx)
	a.initUpdates(cx)
	a.followPrefs(cx)
	a.exitReport = core.NewSignal(cx, a.exitReportAtStart)
	a.diagnosticsExporting = core.NewSignal(cx, false)
	a.loggingOut = core.NewSignal(cx, false)
	initialDiagnostic := diagnosticOff
	if !a.diagnosticSince.IsZero() {
		initialDiagnostic = diagnosticOn
	}
	a.diagnosticState = core.NewSignal(cx, initialDiagnostic)
	// Diagnostic mode is a developer tool; its banner leads to the Development tab.
	if initialDiagnostic == diagnosticOn && !a.developerMode.GetUntracked() {
		a.setDeveloperMode(true)
	}
	a.transferState = newTransferState(cx)

	a.loginProxyOpen = core.NewSignal(cx, false)
	a.loginProxyTarget = core.NewSignal(cx, "")
	a.downloadsOpen = core.NewSignal(cx, false)
	a.schemeImports = core.NewSignalFunc[map[id.ContentURIString]bool](cx, nil, nil)
	a.exportJob = core.NewSignal[*messageExportJob](cx, nil)
	a.fileDragOver = core.NewSignal(cx, false)
	a.modalRev = core.NewSignal[uint64](cx, 0)
	a.imagePackUploads = core.NewSignalFunc[map[imagePackUploadKey]*imagePackUpload](cx, nil, nil)
	a.imagePackSubscriptionsPending = newKeyedValues[imagePackPendingKey, bool](cx)
	a.rootModalHost = newModalHost(cx)
	modalHostKey.Provide(cx, a.rootModalHost)
	a.modalState = newModalState(cx)
	a.initIncomingShare(cx)
	a.initUserDeck(cx)
	a.installApplicationMenu(cx)

	windowTitle := core.NewMemo(cx, a.windowTitle)
	cx.Effect(func() {
		desktop.SetTitle(cx, windowTitle.Get())
	})
	// Decoded pictures share the media memory budget, so a pane of
	// animated stickers keeps the ones scrolled past.
	cx.Effect(func() {
		cx.SetImageCacheLimit(imageCacheBytes(a.memoryCacheMB.Get()))
	})
	a.trackWindowFrame(cx)
	core.Watch(cx, a.rawWidth.Get, func(width float32) {
		if width == lastWidth {
			return
		}
		lastWidth = width
		a.prof.Record(uiprof.ActorUser, "user.window_resize", string(a.selectedRoom.Get()), map[string]any{
			"w": width,
			"h": float32(cx.Env().Window().Height),
		})
		if a.allowsRightPane() && a.rightPopup.Get() != "" {
			a.rightPopup.Set("")
		}
	})
	cx.OnBackPressWith(func() bool { return a.handleBack(cx) }, core.BackOptions{
		Takes: func() bool { return a.canHandleBack(cx) },
	})
	a.trackKeyboardHeight(cx)
	a.dismissKeyboardOnNav(cx)
	a.bindTranslationAccount(cx)
	a.bindTranscriptionAccount(cx)
	a.handleNotificationPresses(cx)
	a.trackNotificationPermission(cx)
	a.askNotificationPermission(cx)
	a.syncDeviceNotifications(cx)
	a.keepNotifyingInBackground(cx)
	a.keepPushRegistered(cx)
	a.showBadge(cx)
	a.trackIdle(cx)
	a.bindRoomOpen(cx)

	a.prof.Record(uiprof.ActorUI, "startup.root_mounted", string(initialRoom), map[string]any{
		"initial_space": string(initialSpace),
		"initial_room":  string(initialRoom),
	})

	return core.View{
		Ref: &a.rootViewRef,
		// Passive observers for the auto-away fallback; they consume nothing
		// but the mouse's back button, which goes back.
		OnMouseMove: func(core.MouseEvent) { a.noteInput() },
		OnMouseDown: func(e core.MouseButtonEvent) {
			if !a.backMouseButton(cx, e) {
				a.noteInput()
			}
		},
		Style: core.Style{
			FlexGrow:   1,
			Width:      core.Pct(100),
			Height:     core.Pct(100),
			Overflow:   core.Hidden,
			Background: theme.ColorView,
		},
		Children: []core.Node{
			// Root application surface (1:1 pixel coordinates for crisp Pango
			// rendering and exact text-selection / context-menu hit testing).
			core.View{
				OnFileDragEnter: func() {
					if a.selectedRoom.GetUntracked() != "" && !a.selectedRoomComposerHidden() {
						a.fileDragOver.Set(true)
					}
				},
				OnFileDragLeave: func() {
					a.fileDragOver.Set(false)
				},
				OnFileDrop: func(uris []string) {
					a.fileDragOver.Set(false)
					if rid := a.selectedRoom.GetUntracked(); rid != "" && a.canComposeIn(rid) {
						a.enqueueDroppedURIs(cx, composerTarget{Room: rid}, uris)
					}
				},
				StyleFunc: func() core.Style {
					p := a.roles()
					return core.Style{
						Width:      core.Pct(100),
						Height:     core.Pct(100),
						Background: p.View,
						Color:      p.Text,
						FontFamily: a.effectiveUIFontFamily(),
						FontSize:   core.Points(a.effectiveUIScale.Get()) * 14,
					}
				},
				Children: []core.Node{
					// A new interface scale builds everything again, since
					// sizes are read once where the interface writes them.
					core.Dynamic(func(cx *core.Scope) core.Node {
						setEffectiveUIScale(a.effectiveUIScale.Get())
						return core.Untracked(cx, func() core.Node { return a.rootContent(cx) })
					}),
				},
			},
		},
	}
}
