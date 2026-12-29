// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"

	"github.com/nsgo-dev/nsgo/core"
)

type backPriority uint8

const (
	backPriorityModal backPriority = iota
	backPriorityPendingLoad
	backPriorityDrawer
	backPrioritySelection
	backPriorityCallStage
	backPriorityInvite
	backPriorityThread
	backPriorityJumpBack
	backPriorityRoom
)

type backHandler struct {
	higherPriority bool
	canHandle      func() bool
	handle         func() bool
}

type backStack struct {
	entries [backPriorityRoom + 1][]*backHandler
}

func (s *backStack) Register(cx *core.Scope, priority backPriority, higherPriority bool, canHandle, handle func() bool) {
	entry := &backHandler{higherPriority, canHandle, handle}
	level := &s.entries[priority]
	*level = append(*level, entry)
	cx.Cleanup(func() {
		if index := slices.Index(*level, entry); index >= 0 {
			*level = slices.Delete(*level, index, index+1)
		}
	})
}

type backRequest uint8

const (
	backCheckHigher backRequest = iota
	backCheckAny
	backPress
)

func (request backRequest) takes(handler backHandler) bool {
	if request == backCheckHigher && !handler.higherPriority {
		return false
	}
	return handler.canHandle() && (request != backPress || handler.handle())
}

func (s *backStack) dispatch(request backRequest, fallback [backPriorityRoom + 1]backHandler) bool {
	for priority, entries := range &s.entries {
		if len(entries) == 0 && request.takes(fallback[priority]) {
			return true
		}
		for _, entry := range slices.Backward(entries) {
			if request.takes(*entry) {
				return true
			}
		}
	}
	return false
}

func (a *App) ensureBackStack() *backStack {
	if a.backStack == nil {
		a.backStack = &backStack{}
	}
	return a.backStack
}

func (a *App) registerBackHandler(cx *core.Scope, priority backPriority, handler backHandler) {
	a.ensureBackStack().Register(cx, priority, handler.higherPriority, handler.canHandle, handler.handle)
}

func (a *App) dispatchBack(cx *core.Scope, request backRequest) bool {
	if cx != nil && cx.Env().KeyboardHeight() > 0 {
		if request == backPress {
			cx.DismissKeyboard()
		}
		return true
	}
	// State can change before a view mounts. Reuse its handler only while
	// that priority has no owner, so a declined press is never retried.
	return a.ensureBackStack().dispatch(request, [backPriorityRoom + 1]backHandler{
		backPriorityModal:       {true, a.hasActiveModalUntracked, a.handleActiveModalBack},
		backPriorityPendingLoad: {true, a.hasPendingLoadCancel, a.cancelTopPendingLoad},
		backPriorityDrawer: {
			higherPriority: true,
			canHandle:      func() bool { return a.hasOpenEmojiPanel() || a.isUserDeckOpen() },
			handle:         func() bool { return a.closeEmojiPanels(cx) || a.closeUserDeck() },
		},
		backPrioritySelection: {
			higherPriority: true,
			canHandle:      a.hasSelectedMessagesUntracked,
			handle: func() bool {
				a.clearMessageSelection()
				return true
			},
		},
		backPriorityCallStage: a.callStageBackHandler(),
		backPriorityInvite:    a.inviteBackHandler(),
		backPriorityThread:    a.threadBackHandler(),
		backPriorityJumpBack:  a.jumpBackHandler(),
		backPriorityRoom:      a.roomBackHandler(),
	})
}

// A transient action blocks the predictive pane pop even if an invite
// would take this press before a covered thread or jump history.
func (a *App) hasHigherPriorityBack(cx *core.Scope) bool {
	return a.dispatchBack(cx, backCheckHigher)
}

// At the room list, leave the native back-to-home preview to Android.
func (a *App) canHandleBack(cx *core.Scope) bool {
	return a.dispatchBack(cx, backCheckAny)
}

func (a *App) handleBack(cx *core.Scope) bool {
	return a.dispatchBack(cx, backPress)
}
