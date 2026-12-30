// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
	"crychic/internal/uiprof"
)

// last is a raw live-timeline index, never a display row or a focused index.
type chatReadState struct {
	pos          state.ReadPosition
	hasPos       bool
	unread       int
	last         int
	effective    *state.Message
	latest       *state.Message
	self         id.UserID
	reachedStart bool
}

func chatReadStateLocked(st *state.Store, rid id.RoomID) chatReadState {
	var read chatReadState
	read.pos, read.hasPos = st.ReadPositions[rid]
	read.unread, read.last = st.UnreadCountAfterReadLocked(rid)
	read.self = st.Account.UserID
	if ft := st.FocusedTimelines[rid]; ft != nil {
		read.reachedStart = ft.HistoryStart == state.HistoryReached
	}
	if live := st.Timelines[rid]; len(live) > 0 {
		read.latest = cloneMessageSnapshot(live[len(live)-1])
		if read.last >= 0 && read.last < len(live) {
			read.effective = cloneMessageSnapshot(live[read.last])
		}
	}
	return read
}

func unreadDividerLocked(st *state.Store, rid id.RoomID) chatUnreadDivider {
	read := chatReadStateLocked(st, rid)
	if read.unread == 0 {
		return chatUnreadDivider{}
	}
	if msg := read.effective; msg != nil {
		return chatUnreadDivider{AfterID: msg.EventID, AfterTS: msg.Timestamp}
	}
	return chatUnreadDivider{AfterID: read.pos.EventID, AfterTS: read.pos.Timestamp}
}

// The pill follows the current watermark, even after reading past the frozen
// divider. Restore pins the divider or last read row at the bottom instead.
func (read chatReadState) resolveUnread(model *chatTimelineModel, explicit bool) (row int, marker id.EventID) {
	marker = read.pos.EventID
	if frozen := model.Source.UnreadDivider.AfterID; marker == "" || (!explicit && frozen != "") {
		marker = frozen
	}
	if !explicit {
		if read.unread >= chatAutoFollowMaxUnread && model.UnreadDividerRow >= 0 {
			return model.UnreadDividerRow, ""
		}
		if read.effective != nil {
			if idx := model.IndexByEventID(read.effective.EventID); idx >= 0 {
				return idx, ""
			}
		}
		return model.IndexByEventID(read.pos.EventID), marker
	}
	if read.last >= 0 {
		if model.Source.FocusedSession != 0 {
			return -1, "" // The unread boundary is in the live window.
		}
		return firstUnreadRow(model, read.last+1), ""
	}
	if model.Source.FocusedSession != 0 {
		raw, pos := model.Source.Raw, read.pos
		idx := state.MessageIndexInSlice(raw, pos.EventID)
		if idx < 0 && !pos.Timestamp.IsZero() {
			for i, msg := range raw {
				if msg != nil && !msg.IsPending && !msg.Timestamp.After(pos.Timestamp) {
					idx = i
				}
			}
		}
		if idx >= 0 || (read.reachedStart && !pos.Timestamp.IsZero()) {
			for i := idx + 1; i < len(raw); i++ {
				if read.self != "" && raw[i] != nil && raw[i].Sender == read.self {
					idx = i
				}
			}
			return firstUnreadRow(model, idx+1), ""
		}
	}
	return -1, marker
}

type chatRestorePlan struct {
	branch       string
	extra        map[string]any
	focus        chatFocusTarget
	pin          *chatPinTarget
	markRead     *state.Message
	clearFocused bool
}

func planChatRestore(model *chatTimelineModel, read chatReadState, focused, canLoad, afterAnchor bool) chatRestorePlan {
	pos := read.pos
	anchor := model.IndexByEventID(pos.ScrollAnchorID)
	missingAnchor := pos.ScrollAnchorID != "" && anchor < 0
	if !afterAnchor {
		if missingAnchor && canLoad {
			return chatRestorePlan{focus: chatFocusTarget{
				kind: focusSavedAnchor, target: normalizeAnchorEventID(pos.ScrollAnchorID), offset: core.Points(pos.ScrollAnchorOffset),
			}}
		}
		if read.hasPos && model.Len() < chatMinHydrationMsgCount &&
			(missingAnchor || (pos.EventID != "" && model.IndexByEventID(pos.EventID) < 0)) {
			return chatRestorePlan{extra: map[string]any{
				"reason": "hydration_stub", "msg_count": model.Len(),
				"anchor_id": string(pos.ScrollAnchorID), "read_id": string(pos.EventID),
			}}
		}
	}
	if anchor >= 0 {
		return chatRestorePlan{
			branch: "saved_anchor",
			pin:    &chatPinTarget{rowIndex: anchor, viewOffset: -core.Points(pos.ScrollAnchorOffset)},
			extra:  map[string]any{"anchor_idx": anchor, "anchor_id": string(pos.ScrollAnchorID), "anchor_offset": pos.ScrollAnchorOffset},
		}
	}
	plan := chatRestorePlan{branch: "bottom", pin: bottomPin(), extra: map[string]any{"has_pos": read.hasPos}}
	if read.unread > 0 && read.unread < chatAutoFollowMaxUnread && focused {
		plan.branch, plan.extra = "unread_auto_follow", nil
		plan.markRead, plan.clearFocused = read.latest, true
		if plan.markRead == nil {
			plan.markRead = model.LatestReal
		}
		return plan
	}
	if read.unread > 0 {
		row, marker := read.resolveUnread(model, false)
		if row >= 0 {
			plan.pin = &chatPinTarget{rowIndex: row, viewPos: 1}
			plan.branch, plan.extra = "unread_marker", map[string]any{"last_read_idx": row}
			if read.unread < chatAutoFollowMaxUnread {
				plan.branch = "unread_unfocused"
			} else if row == model.UnreadDividerRow {
				plan.branch, plan.extra = "unread_divider", map[string]any{"divider_idx": row}
			}
			return plan
		}
		if canLoad && marker != "" && read.unread >= chatAutoFollowMaxUnread {
			return chatRestorePlan{focus: chatFocusTarget{kind: focusReadMarker, target: marker}}
		}
	}
	if !read.hasPos && focused {
		plan.markRead = model.LatestReal
	}
	return plan
}

func (v *chatView) installAndRestore(cx *core.Scope, gen uint64, rid id.RoomID, model *chatTimelineModel) {
	if v.host == nil || v.host.chatStore() == nil || model.Len() == 0 {
		v.installModel(model, false)
		return
	}
	if v.host.previewFor(rid) != nil {
		v.commitRestore(gen, rid, model, chatRestorePlan{branch: "preview", pin: bottomPin()}, 0)
		return
	}
	var read chatReadState
	v.host.chatStore().WithRLock(func(st *state.Store) { read = chatReadStateLocked(st, rid) })
	v.restoreTimeline(cx, gen, rid, model, read, false)
}

func (v *chatView) restoreTimeline(cx *core.Scope, gen uint64, rid id.RoomID, model *chatTimelineModel, read chatReadState, afterAnchor bool) {
	canLoad := v.rootScope(cx) != nil && v.readMarkerLoader() != nil
	plan := planChatRestore(model, read, v.isChatFocused(cx, rid), canLoad, afterAnchor)
	if plan.pin != nil {
		v.commitRestore(gen, rid, model, plan, read.unread)
		return
	}
	if model.Len() > 0 {
		v.installModel(model, false)
	}
	if plan.focus.kind != focusNone {
		v.focusAsync(cx, gen, rid, plan.focus)
	} else {
		v.prof.Record(uiprof.ActorUI, "scroll.restore_deferred", string(rid), plan.extra)
	}
}

func (v *chatView) commitRestore(gen uint64, rid id.RoomID, model *chatTimelineModel, plan chatRestorePlan, unread int) {
	v.mu.Lock()
	if v.roomGen != gen || v.restored || v.motion != 0 || v.pendingFocus.kind == focusReadMarker {
		v.mu.Unlock()
		return
	}
	v.restored, v.pendingRestore = true, false
	latest := model.LatestReal
	if plan.clearFocused {
		v.focusedSession = 0
		v.cancelJumpLocked()
		v.clearJumpBackLocked()
		latest = plan.markRead
	}
	if latest != nil {
		v.lastSeenTailID = latest.EventID
	}
	v.mu.Unlock()
	if plan.clearFocused {
		v.clearFocusedTimeline(rid)
		v.syncJumpBackTop()
	}
	if plan.extra == nil {
		plan.extra = make(map[string]any)
	}
	plan.extra["branch"], plan.extra["unread"] = plan.branch, unread
	v.prof.Record(uiprof.ActorUI, "scroll.restore", string(rid), plan.extra)
	if model.Len() > 0 {
		v.installModelWith(model, chatInstallOpts{initialPin: plan.pin})
	} else {
		v.scrollPin(*plan.pin, false)
	}
	if plan.markRead != nil {
		v.markRoomReadUpTo(rid, plan.markRead, true)
	}
}

type chatInstallOpts struct {
	keepBottom   bool
	initialPin   *chatPinTarget
	animated     bool
	deferPublish bool
}

func (v *chatView) installModel(model *chatTimelineModel, keepBottom bool) {
	v.installModelWith(model, chatInstallOpts{keepBottom: keepBottom})
}

func (v *chatView) installModelWith(model *chatTimelineModel, opts chatInstallOpts) {
	v.mu.Lock()
	v.model = model
	v.lastReadRow, v.lastLiveCheck = "", ""
	if model != nil {
		v.lastStamp = stampFromSource(model.Source)
	}
	pin := opts.initialPin
	if pin != nil && model.Len() > 0 && (pin.end || (pin.rowIndex >= 0 && pin.rowIndex < model.Len())) {
		v.setPinLocked(pin)
	} else {
		pin = nil
		if opts.keepBottom && v.focusedSession == 0 {
			v.mode = chatModeFollowBottom
		}
	}
	load := v.topLoadLocked(true)
	v.mu.Unlock()
	if opts.deferPublish {
		if v.restoredSig != nil {
			v.restoredSig.Set(false)
		}
	} else {
		v.publishSignals()
	}
	if pin != nil {
		v.scrollList(*pin, opts.animated)
	}
	if load != nil {
		load()
	}
}

func (v *chatView) withMarkerDivider(model *chatTimelineModel, resolved id.EventID) *chatTimelineModel {
	if model == nil || model.UnreadDividerRow >= 0 {
		return model
	}
	raw := model.Source.Raw
	idx := state.MessageIndexInSlice(raw, resolved)
	prev := -1
	for k := idx - 1; k >= 0; k-- {
		if raw[k] != nil {
			prev = k
			break
		}
	}
	if prev < 0 {
		return model
	}
	v.mu.Lock()
	ok := v.dividerRoom == model.Source.RoomID
	if ok {
		v.divider = chatUnreadDivider{AfterID: raw[prev].EventID, AfterTS: raw[prev].Timestamp}
	}
	v.mu.Unlock()
	if !ok {
		return model
	}
	return v.buildModel(model.Source)
}

func dividerPinTarget(model *chatTimelineModel, resolved id.EventID) *chatPinTarget {
	idx := model.UnreadDividerRow
	if idx < 0 {
		idx = model.IndexByEventID(resolved)
	}
	if idx < 0 {
		return nil
	}
	return &chatPinTarget{rowIndex: idx, viewPos: 1.0}
}

func (v *chatView) applyUnreadAutoFollow(cx *core.Scope, gen uint64, rid id.RoomID) {
	if v.host == nil || v.host.chatStore() == nil {
		return
	}
	var unread int
	var lastReadEvID id.EventID
	v.host.chatStore().WithRLock(func(st *state.Store) {
		unread, lastReadEvID = st.UnreadSummaryLocked(rid)
	})
	if unread == 0 {
		return
	}
	if unread < chatAutoFollowMaxUnread {
		v.ScrollToBottomAndMarkRead(cx, rid, true)
		return
	}
	v.mu.Lock()
	if v.roomGen != gen || v.model == nil {
		v.mu.Unlock()
		return
	}
	lastReadIdx := v.model.IndexByEventID(lastReadEvID)
	v.mu.Unlock()
	if lastReadIdx >= 0 {
		v.ScrollToIndexAt(lastReadIdx, 1.0, 0, false, false)
	}
}

// OnFocusRegained applies the < 8 auto-follow vs >= 8 boundary rule when
// Crychic regains window focus while resting at the bottom.
func (v *chatView) OnFocusRegained(cx *core.Scope, rid id.RoomID) {
	if rid == "" {
		return
	}
	v.mu.Lock()
	if v.roomID == rid {
		v.lastReadRow = ""
	}
	if v.roomID != rid || !v.restored || !v.isFollowBottomLocked() || v.motion != 0 {
		v.mu.Unlock()
		return
	}
	gen := v.roomGen
	v.mu.Unlock()
	v.applyUnreadAutoFollow(cx, gen, rid)
}

func (v *chatView) HasJumpedToUnread() bool {
	return v.unreadJumpedSig != nil && v.unreadJumpedSig.Get()
}

func (v *chatView) JumpToFirstUnread(cx *core.Scope, rid id.RoomID, animated bool) {
	v.mu.Lock()
	model, gen := v.model, v.roomGen
	v.mu.Unlock()
	if model.Len() == 0 || model.Source.RoomID != rid || v.host == nil || v.host.chatStore() == nil {
		return
	}
	var read chatReadState
	v.host.chatStore().WithRLock(func(st *state.Store) { read = chatReadStateLocked(st, rid) })
	if read.unread == 0 {
		v.ScrollToBottomAndMarkRead(cx, rid, animated)
		return
	}
	row, marker := read.resolveUnread(model, true)
	if row >= 0 {
		v.landAtUnread(model, row, animated)
		return
	}
	if marker != "" && v.focusAsync(cx, gen, rid, chatFocusTarget{kind: focusFirstUnread, target: marker}) {
		return
	}
	focused := model.Source.FocusedSession != 0
	if focused {
		v.clearFocusedTimeline(rid)
		model = v.buildModel(v.liveSource(rid))
	}
	v.landAtUnread(model, firstUnreadRow(model, read.last+1), animated && !focused)
	if focused {
		v.host.chatStateChanged()
	}
}

func unreadRowAfter(model *chatTimelineModel, marker, resolved id.EventID) int {
	if idx := state.MessageIndexInSlice(model.Source.Raw, marker); idx >= 0 {
		return firstUnreadRow(model, idx+1)
	}
	if model.UnreadDividerRow >= 0 {
		return model.UnreadDividerRow
	}
	return max(0, model.IndexByEventID(resolved))
}

func firstUnreadRow(model *chatTimelineModel, start int) int {
	for i := start; i < len(model.Source.Raw); i++ {
		m := model.Source.Raw[i]
		if m == nil || m.IsPending {
			continue
		}
		if row := model.IndexByEventID(m.EventID); row >= 0 {
			if row > 0 && row-1 == model.UnreadDividerRow {
				return row - 1
			}
			return row
		}
	}
	return model.Len() - 1
}

func (v *chatView) landAtUnread(model *chatTimelineModel, row int, animated bool) {
	if row < 0 {
		return
	}
	v.mu.Lock()
	v.cancelJumpLocked()
	v.restored = true
	v.pendingRestore = false
	v.focusedSession = model.Source.FocusedSession
	pin := &chatPinTarget{rowIndex: row}
	v.unreadLanding = pin
	same := model == v.model
	v.mu.Unlock()
	if same {
		v.ScrollToIndexAt(row, 0, 0, animated && (v.bindCx == nil || !v.bindCx.Env().ReduceMotion()), false)
		v.finishUnreadLanding()
	} else {
		v.installModelWith(model, chatInstallOpts{initialPin: pin})
	}
}

// Only the rows visible at the destination count, never intermediate frames
// of an animated jump or an estimated range of unmeasured rows.
func (v *chatView) finishUnreadLanding() {
	v.mu.Lock()
	first, last, ok := v.reportedRowRangeLocked()
	atEnd := last == v.model.Len()-1
	if v.unreadLanding == nil || !ok ||
		first > v.unreadLanding.rowIndex || (first < v.unreadLanding.rowIndex && !atEnd) {
		v.mu.Unlock()
		return
	}
	v.unreadLanding = nil
	rid := v.roomID
	bottom := v.focusedSession == 0 && atEnd
	msg := v.model.lastReadMessage(first, last)
	if bottom {
		v.mode = chatModeFollowBottom
		v.clearJumpBackLocked()
	}
	v.mu.Unlock()
	if v.unreadJumpedSig != nil {
		v.unreadJumpedSig.Set(!bottom)
	}
	v.syncAwayFromBottom()
	v.syncJumpBackTop()
	v.markRoomReadUpTo(rid, msg, bottom)
}

func (v *chatView) focusedContinuesReading(roomID id.RoomID, model *chatTimelineModel) bool {
	if model.UnreadDividerRow >= 0 {
		return true
	}
	if v.host == nil || v.host.chatStore() == nil {
		return false
	}
	var readID id.EventID
	v.host.chatStore().WithRLock(func(st *state.Store) { readID = st.ReadPositions[roomID].EventID })
	return model.IndexByEventID(readID) >= 0
}
