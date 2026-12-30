// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/matrix/mxerr"
	"crychic/internal/state"
	"crychic/internal/uiprof"
)

const (
	maxJumpBackStack        = 16
	maxJumpBackPreviewRunes = 60
)

// chatJumpBackKind distinguishes returning to a specific origin message (such
// as clicking a reply quote or same-room forward link) from returning to a
// captured viewport position (such as jumping via pinned bar, date, or search).
type chatJumpBackKind uint8

const (
	chatJumpBackMessage chatJumpBackKind = iota
	chatJumpBackViewport
	chatJumpBackBottom
)

type chatJumpBackEntry struct {
	Kind      chatJumpBackKind
	EventID   id.EventID
	TopOffset core.Points
	Preview   state.MessagePreview
}

// chatJumpBackTop is the reactive snapshot of the top jump-back entry shown by
// the chat timeline's floating Back pill.
type chatJumpBackTop struct {
	Active  bool
	Kind    chatJumpBackKind
	EventID id.EventID
	Preview state.MessagePreview
}

// chatJumpSource identifies what initiated a timeline jump so the floating
// loading card can display a context-specific label while fetching /context.
type chatJumpSource uint8

const (
	jumpSourceNone chatJumpSource = iota
	jumpSourceMessage
	jumpSourcePinned
	jumpSourceReply
	jumpSourceMention
	jumpSourceDate
	jumpSourceBack
)

func jumpLoadingLabel(cx *core.Scope, src chatJumpSource) string {
	switch src {
	case jumpSourcePinned:
		return locales.ChatLoadingPinned(cx)
	case jumpSourceReply:
		return locales.ChatLoadingReply(cx)
	case jumpSourceMention:
		return locales.ChatLoadingMention(cx)
	case jumpSourceDate:
		return locales.ChatJumpingToDate(cx)
	default:
		return locales.ChatLoadingMessage(cx)
	}
}

type chatJumpRequest struct {
	targetID       id.EventID
	source         chatJumpSource
	viewPos        float32
	viewOffset     core.Points
	highlight      bool
	followIfLatest bool
	hasOrigin      bool
	origin         chatJumpBackEntry
}

func (v *chatView) IsJumpLoading() bool {
	return v.JumpLoadingSource() != jumpSourceNone
}

func (v *chatView) JumpLoadingSource() chatJumpSource {
	if v == nil || v.jumpLoadingSig == nil {
		return jumpSourceNone
	}
	return v.jumpLoadingSig.Get()
}

// CancelJump cancels any in-flight async jump fetch (e.g. /context or
// ThreadRootOf). It reports whether an active jump fetch was cancelled.
func (v *chatView) CancelJump() bool {
	if v == nil {
		return false
	}
	v.mu.Lock()
	active := v.jumpLoading != jumpSourceNone || v.jumpCancel != nil
	if active {
		v.cancelJumpLocked()
	}
	v.mu.Unlock()
	if active {
		v.syncJumpLoading()
	}
	return active
}

func (v *chatView) syncJumpLoading() {
	if v == nil {
		return
	}
	v.mu.Lock()
	src := v.jumpLoading
	sig := v.jumpLoadingSig
	v.mu.Unlock()
	if sig != nil && sig.GetUntracked() != src {
		sig.Set(src)
	}
}

func (v *chatView) CanJumpBack() bool {
	return v.JumpBackTop().Active
}

func (v *chatView) JumpBackTop() chatJumpBackTop {
	if v.jumpBackTopSig == nil {
		return chatJumpBackTop{}
	}
	return v.jumpBackTopSig.Get()
}

func (v *chatView) jumpBackTopLocked() chatJumpBackTop {
	if len(v.jumpBack) == 0 {
		return chatJumpBackTop{}
	}
	top := v.jumpBack[len(v.jumpBack)-1]
	return chatJumpBackTop{
		Active:  true,
		Kind:    top.Kind,
		EventID: top.EventID,
		Preview: top.Preview,
	}
}

func (v *chatView) clearJumpBackLocked() {
	if len(v.jumpBack) > 0 {
		v.jumpBack = v.jumpBack[:0]
	}
}

func (v *chatView) syncJumpBackTop() {
	v.mu.Lock()
	cx := v.bindCx
	sig := v.jumpBackTopSig
	top := v.jumpBackTopLocked()
	v.mu.Unlock()
	if cx == nil || sig == nil {
		return
	}
	cx.Untrack(func() {
		if sig.GetUntracked() != top {
			sig.Set(top)
		}
	})
}

func (v *chatView) captureJumpOrigin(roomID id.RoomID, targetEventID, fromEventID id.EventID) (chatJumpBackEntry, bool) {
	if roomID == "" || targetEventID == "" {
		return chatJumpBackEntry{}, false
	}
	var selfUser id.UserID
	var fallbackMsg *state.Message
	if v.host != nil && v.host.chatStore() != nil {
		v.host.chatStore().WithRLock(func(st *state.Store) {
			selfUser = st.Account.UserID
			if fromEventID != "" {
				if ft := st.FocusedTimelines[roomID]; ft != nil {
					if idx := state.MessageIndexInSlice(ft.Messages, fromEventID); idx >= 0 {
						fallbackMsg = cloneMessageSnapshot(ft.Messages[idx])
					}
				}
				if fallbackMsg == nil {
					if idx := state.MessageIndexInSlice(st.Timelines[roomID], fromEventID); idx >= 0 {
						fallbackMsg = cloneMessageSnapshot(st.Timelines[roomID][idx])
					}
				}
			}
		})
	}

	v.mu.Lock()
	defer v.mu.Unlock()
	if v.roomID != roomID || !v.restored || v.model.Len() == 0 {
		return chatJumpBackEntry{}, false
	}

	if fromEventID != "" {
		if fromEventID == targetEventID {
			return chatJumpBackEntry{}, false
		}
		msg := fallbackMsg
		if idx := v.model.IndexByEventID(fromEventID); idx >= 0 && v.model.Rows[idx].Msg != nil {
			msg = v.model.Rows[idx].Msg
		}
		var preview state.MessagePreview
		if msg != nil {
			preview = matrix.BuildMessagePreview(msg, selfUser, false)
		}
		return chatJumpBackEntry{
			Kind:    chatJumpBackMessage,
			EventID: fromEventID,
			Preview: preview,
		}, true
	}

	if v.isFollowBottomLocked() {
		if v.model.LatestReal == nil || v.model.LatestReal.EventID == "" || v.model.LatestReal.EventID == targetEventID {
			return chatJumpBackEntry{}, false
		}
		return chatJumpBackEntry{
			Kind:    chatJumpBackBottom,
			EventID: v.model.LatestReal.EventID,
		}, true
	}

	idx, evID, off, ok := v.topPositionLocked()
	if !ok {
		return chatJumpBackEntry{}, false
	}
	if evID == "" {
		for i := idx + 1; i < v.model.Len() && i < idx+8; i++ {
			if anchorID := v.model.Rows[i].AnchorEventID; anchorID != "" {
				evID = anchorID
				off = 0
				break
			}
		}
	}
	if evID == "" || evID == targetEventID {
		return chatJumpBackEntry{}, false
	}
	return chatJumpBackEntry{
		Kind:      chatJumpBackViewport,
		EventID:   evID,
		TopOffset: off,
	}, true
}

func (v *chatView) commitJumpOriginLocked(origin chatJumpBackEntry, resolvedTarget id.EventID, sameContext bool) {
	if origin.EventID == "" || origin.EventID == resolvedTarget {
		return
	}
	for i := len(v.jumpBack) - 1; i >= 0; i-- {
		if v.jumpBack[i].EventID == resolvedTarget {
			v.jumpBack = v.jumpBack[:i]
			return
		}
	}
	if sameContext && v.model != nil {
		if originIdx := v.model.IndexByEventID(origin.EventID); originIdx >= 0 {
			if targetIdx := v.model.IndexByEventID(resolvedTarget); targetIdx >= 0 {
				if first, last, ok := v.viewableRowRangeLocked(); ok && originIdx >= first && originIdx <= last && targetIdx >= first && targetIdx <= last {
					return
				}
			}
		}
	}
	if n := len(v.jumpBack); n > 0 && v.jumpBack[n-1].EventID == origin.EventID {
		v.jumpBack[n-1] = origin
		return
	}
	if len(v.jumpBack) >= maxJumpBackStack {
		copy(v.jumpBack, v.jumpBack[1:])
		v.jumpBack[len(v.jumpBack)-1] = origin
		return
	}
	v.jumpBack = append(v.jumpBack, origin)
}

func (v *chatView) pruneJumpBackForViewportLocked(first, last int) {
	for len(v.jumpBack) > 0 {
		top := v.jumpBack[len(v.jumpBack)-1]
		idx := v.model.IndexByEventID(top.EventID)
		if idx >= first && idx <= last {
			v.jumpBack = v.jumpBack[:len(v.jumpBack)-1]
		} else {
			break
		}
	}
}

// JumpToMessage scrolls to eventID in roomID (loading a detached /context
// timeline when outside the loaded window) and highlights it briefly, saving
// the current viewport position on the jump-back stack for same-room jumps.
func (v *chatView) JumpToMessage(roomID id.RoomID, eventID id.EventID) {
	v.JumpToMessageWithSource(roomID, eventID, "", jumpSourceMessage)
}

// JumpToMessageFrom scrolls to eventID in roomID and records fromEventID (or
// the current viewport anchor when empty) on the same-room jump-back stack.
func (v *chatView) JumpToMessageFrom(roomID id.RoomID, eventID, fromEventID id.EventID) {
	v.JumpToMessageWithSource(roomID, eventID, fromEventID, jumpSourceMessage)
}

// JumpToMessageWithSource scrolls to eventID in roomID, recording fromEventID
// on the jump-back stack and tagging any async /context fetch with source.
func (v *chatView) JumpToMessageWithSource(roomID id.RoomID, eventID, fromEventID id.EventID, source chatJumpSource) {
	if eventID == "" || v.host == nil {
		return
	}
	if roomID == "" && v.host.chatSelectedRoomSignal() != nil {
		roomID = v.host.chatSelectedRoomSignal().Get()
	}
	if roomID == "" {
		return
	}
	if source == jumpSourceNone {
		source = jumpSourceMessage
	}
	origin, hasOrigin := v.captureJumpOrigin(roomID, eventID, fromEventID)
	v.executeJump(roomID, chatJumpRequest{
		targetID:       eventID,
		source:         source,
		viewPos:        0.4,
		highlight:      true,
		followIfLatest: true,
		hasOrigin:      hasOrigin,
		origin:         origin,
	})
}

// JumpBack pops the most recent jump origin in the active room and navigates
// back to it. It reports whether there was an origin to return to.
func (v *chatView) JumpBack() bool {
	v.mu.Lock()
	if len(v.jumpBack) == 0 || v.roomID == "" {
		v.mu.Unlock()
		return false
	}
	entry := v.jumpBack[len(v.jumpBack)-1]
	v.jumpBack = v.jumpBack[:len(v.jumpBack)-1]
	rid := v.roomID
	prof := v.prof
	v.mu.Unlock()

	v.syncJumpBackTop()
	prof.Record(uiprof.ActorUser, "user.jump_back", string(rid), map[string]any{
		"event_id": string(entry.EventID),
	})

	req := chatJumpRequest{
		targetID: entry.EventID,
		source:   jumpSourceBack,
	}
	switch entry.Kind {
	case chatJumpBackMessage:
		req.viewPos = 0.4
		req.highlight = true
		req.followIfLatest = true
	case chatJumpBackViewport:
		req.viewPos = 0
		req.viewOffset = -entry.TopOffset
	case chatJumpBackBottom:
		req.viewPos = 1.0
		req.followIfLatest = true
	}
	v.executeJump(rid, req)
	return true
}

func (v *chatView) executeJump(roomID id.RoomID, req chatJumpRequest) {
	if req.targetID == "" || v.host == nil || roomID == "" {
		return
	}
	preview := v.host.previewFor(roomID)
	if preview != nil {
		roomID = preview.key
	}
	if v.host.chatSelectedRoomSignal() != nil && v.host.chatSelectedRoomSignal().Get() != roomID {
		v.host.navigateRoom(roomID)
	}
	if v.host.isSinglePane() && v.host.chatActivePaneSignal() != nil {
		v.host.chatActivePaneSignal().Set(paneChat)
	}

	v.mu.Lock()
	v.restored = true
	v.cancelJumpLocked()
	seq, prev := v.jumpSeq, v.model
	v.mu.Unlock()
	v.syncJumpLoading()

	postCx := v.rootScope(nil)
	scrollIfPresent := func(target id.EventID, animateSameContext bool) bool {
		var src chatTimelineSource
		var needClearFocused, ignored, redacted bool
		if preview != nil {
			h := preview.history.GetUntracked()
			idx := state.MessageIndexInSlice(h.messages, target)
			if idx < 0 {
				return false
			}
			ignored = h.messages[idx].IsIgnored
			redacted = h.messages[idx].IsRedacted
			src = chatTimelineSource{
				RoomID:       roomID,
				Rev:          h.rev,
				Raw:          h.messages,
				HasMoreOlder: h.older != "" && h.err == nil,
			}
		} else {
			var found bool
			v.host.chatStore().WithRLock(func(st *state.Store) {
				ft := st.FocusedTimelines[roomID]
				var messages []*state.Message
				if ft != nil {
					messages = ft.Messages
				}
				idx := state.MessageIndexInSlice(messages, target)
				if idx < 0 {
					needClearFocused = ft != nil
					messages = st.Timelines[roomID]
					idx = state.MessageIndexInSlice(messages, target)
				}
				if idx < 0 {
					return
				}
				found = true
				ignored = messages[idx].IsIgnored
				redacted = messages[idx].IsRedacted && st.Threads[roomID][target].Count == 0
				if !needClearFocused {
					src, _ = readRoomSourceLocked(st, roomID)
					src.snapshotLocked(st, messages, prev)
				}
			})
			if !found {
				return false
			}
		}
		if ignored && !v.host.chatIgnoredMessagesMode().ShowsPlaceholder() {
			v.host.showToast(locales.MsgIgnored(postCx))
			return true
		}
		if redacted && v.host.chatHidesDeletedMessages() {
			v.host.showToast(locales.MsgDeletedGeneric(postCx))
			return true
		}
		var switchedFromFocused bool
		if needClearFocused {
			switchedFromFocused = v.clearFocusedTimeline(roomID)
			src = v.liveSource(roomID)
		}
		session := src.FocusedSession
		v.mu.Lock()
		sameRoom := v.roomID == roomID
		sameContext := sameRoom && v.focusedSession == session
		currentModel := v.model
		v.mu.Unlock()

		var model *chatTimelineModel
		if sameContext && currentModel != nil && currentModel.IndexByEventID(target) >= 0 {
			model = currentModel
		} else {
			model = v.buildModel(src)
		}
		idx := model.IndexByEventID(target)
		if idx < 0 {
			return false
		}
		followOnSettle := req.followIfLatest && session == 0 && idx >= model.Len()-1

		reduceMotion := postCx != nil && postCx.Env().ReduceMotion()
		var ghostSnap chatGhostSnapshot

		v.mu.Lock()
		if model != currentModel && sameRoom && !reduceMotion && model.Len() > 0 {
			dir := v.jumpDirectionToRowLocked(model.Rows[idx])
			ghostSnap = v.captureJumpGhostLocked(dir)
		}
		v.roomID = roomID
		v.focusedSession = session
		v.restored = true
		if session == 0 && model.LatestReal != nil {
			v.lastSeenTailID = model.LatestReal.EventID
		}
		v.mu.Unlock()

		pin := chatPinTarget{rowIndex: idx, viewPos: req.viewPos, viewOffset: req.viewOffset, followOnSettle: followOnSettle}
		animated := animateSameContext && sameContext && !reduceMotion
		if model != currentModel {
			v.installJump(model, &pin, ghostSnap, animated)
		} else {
			v.scrollPin(pin, animated)
		}

		if req.hasOrigin {
			v.mu.Lock()
			v.commitJumpOriginLocked(req.origin, target, sameContext)
			v.mu.Unlock()
			v.syncJumpBackTop()
		}

		if req.highlight {
			v.host.highlightMessage(target)
		}
		if switchedFromFocused {
			v.host.chatStateChanged()
		}
		return true
	}

	if scrollIfPresent(req.targetID, true) {
		return
	}
	if preview != nil {
		v.host.showToast(locales.ChatOrigMsgNotLoaded(postCx))
		return
	}
	focusFn := v.focusMessageFn
	if focusFn == nil {
		if svc := v.host.chatMatrix(); svc != nil {
			focusFn = svc.FocusMessage
		}
	}
	if focusFn == nil {
		msgs := locales.In("")
		if postCx != nil {
			msgs = locales.For(postCx)
		}
		v.host.showToast(msgs.ChatOrigMsgNotLoaded())
		return
	}

	src := req.source
	if src == jumpSourceNone {
		src = jumpSourceMessage
	}
	v.loadJump(postCx, seq, src, func(ctx context.Context) func() {
		resolvedID, err := focusFn(ctx, roomID, req.targetID)
		if postCx == nil {
			return nil
		}
		return func() {
			if v.host.chatSelectedRoomSignal() == nil || v.host.chatSelectedRoomSignal().Get() != roomID {
				return
			}
			if _, ignored := mxerr.IgnoredSender(err); ignored {
				v.host.showToast(locales.MsgIgnored(postCx))
				return
			}
			if errors.Is(err, mxerr.ErrHiddenDeletedMessage) {
				v.host.showToast(locales.MsgDeletedGeneric(postCx))
				return
			}
			if err == nil {
				v.mu.Lock()
				alreadyFocused := v.focusedSession != 0 && v.model != nil && v.model.Source.FocusTargetID == resolvedID
				v.mu.Unlock()
				if alreadyFocused {
					v.host.highlightMessage(resolvedID)
					return
				}
				if scrollIfPresent(resolvedID, false) {
					return
				}
			}
			v.host.showToast(locales.ChatOrigMsgNotFound(postCx))
		}
	})
}

func formatJumpBackTooltip(msgs locales.Messages, top chatJumpBackTop) string {
	if !top.Active || top.Kind != chatJumpBackMessage || !top.Preview.HasContent() {
		return msgs.ChatJumpBackTooltip()
	}
	sender, text := formatMessagePreview(msgs, top.Preview)
	var summary string
	switch {
	case sender != "" && text != "":
		summary = msgs.PreviewSenderColon(sender) + text
	case text != "":
		summary = text
	case sender != "":
		summary = sender
	}
	summary = strings.Join(strings.Fields(summary), " ")
	if summary == "" {
		return msgs.ChatJumpBackTooltip()
	}
	if utf8.RuneCountInString(summary) > maxJumpBackPreviewRunes {
		runes := []rune(summary)
		summary = string(runes[:maxJumpBackPreviewRunes-1]) + "…"
	}
	return msgs.ChatJumpBackToMessage(summary)
}

// jumpToMessage shows eventID: in its thread when it is a thread event, else
// in the main timeline.
func (a *App) jumpToMessage(roomID id.RoomID, eventID id.EventID) {
	a.jumpToMessageFromWithSource(roomID, eventID, "", jumpSourceMessage)
}

func (a *App) jumpToMessageWithSource(roomID id.RoomID, eventID id.EventID, source chatJumpSource) {
	a.jumpToMessageFromWithSource(roomID, eventID, "", source)
}

// jumpToMessageFrom shows eventID and records fromEventID as the jump-back
// origin when navigating within the main timeline.
func (a *App) jumpToMessageFrom(roomID id.RoomID, eventID, fromEventID id.EventID) {
	a.jumpToMessageFromWithSource(roomID, eventID, fromEventID, jumpSourceMessage)
}

func (a *App) jumpToMessageFromWithSource(roomID id.RoomID, eventID, fromEventID id.EventID, source chatJumpSource) {
	if roomID == "" || eventID == "" {
		return
	}
	if source == jumpSourceNone {
		source = jumpSourceMessage
	}
	if !a.isKnownRoom(roomID) && a.previewFor(roomID) == nil {
		a.scopeMu.RLock()
		cx := a.rootCx
		a.scopeMu.RUnlock()
		a.showToast(locales.ChatOrigMsgCannotView(cx))
		return
	}
	if a.matrix == nil || a.previewFor(roomID) != nil {
		a.chatView.JumpToMessageWithSource(roomID, eventID, fromEventID, source)
		return
	}
	var inOpenThread bool
	a.store.WithRLock(func(st *state.Store) {
		if tt := st.ThreadTimelines[roomID]; tt != nil {
			idx := state.MessageIndexInSlice(tt.Messages, eventID)
			inOpenThread = idx >= 0 && tt.Messages[idx].ThreadRoot != ""
		}
	})
	if inOpenThread && a.threadRoot.GetUntracked() != "" {
		a.highlightMessage(eventID)
		return
	}
	a.scopeMu.RLock()
	cx := a.rootCx
	a.scopeMu.RUnlock()
	svc := a.matrix
	a.chatView.mu.Lock()
	a.chatView.cancelJumpLocked()
	seq := a.chatView.jumpSeq
	a.chatView.mu.Unlock()
	a.chatView.loadJump(cx, seq, source, func(ctx context.Context) func() {
		root, err := svc.ThreadRootOf(ctx, roomID, eventID)
		return func() {
			if a.matrix != svc {
				return
			}
			if _, ignored := mxerr.IgnoredSender(err); ignored {
				a.showToast(locales.MsgIgnored(cx))
				return
			}
			if root == "" {
				a.chatView.JumpToMessageWithSource(roomID, eventID, fromEventID, source)
				return
			}
			a.openThread(roomID, root)
			a.highlightMessage(eventID)
		}
	})
}
