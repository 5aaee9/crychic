// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

// Scroll stability invariants for chatView (backed by nsgo core.List):
//
//  1. Bottom-follow ("managed"): Alignment: core.ListAlignEnd +
//     MaintainVisibleContentPosition + AnimateFollowEnd keep the live bottom
//     pinned across incoming messages, resizes, and row measurements.
//  2. Anchored reading ("free"): everywhere else, core.List's ItemScrollBy
//     anchoring keeps the visible rows fixed across prepends, edits, and
//     measurements. When views stacked under the timeline (composer, banners)
//     grow or shrink while scrolled up, OnLayout applies ScrollBy so what sat
//     above the composer stays in view.
//  3. User motion wins: while dragging or coasting in momentum (motion != 0),
//     defer store splices until motion settles, then flush in one batch.
//  4. Persistence across room switches, focus changes, and restarts: anchored
//     rooms restore their exact saved (ScrollAnchorID, ScrollAnchorOffset) via
//     Ref.ScrollToIndexAt; managed rooms advance to the bottom when
//     < chatAutoFollowMaxUnread new messages arrived, and otherwise hold at
//     the unread divider / last-read message (viewPos 1.0).

import (
	"context"
	"maps"
	"math"
	"slices"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/state"
	"crychic/internal/uiprof"
)

const (
	chatAutoFollowMaxUnread     = 8
	chatAtBottomThreshold       = core.Points(8)
	chatAwayFromBottomThreshold = core.Points(24)
	chatMinHydrationMsgCount    = 5
	chatEmptyTopLoadKey         = "empty-top-load"
	chatFarJumpGroupThreshold   = 12
)

// chatScrollMode tracks whether the chat timeline is following the live bottom
// or reading freely.
type chatScrollMode uint8

const (
	chatModeFreeScroll chatScrollMode = iota
	chatModeFollowBottom
)

// chatMotionMask tracks active user scroll motion (drag and/or momentum).
type chatMotionMask uint8

const (
	motionDragging chatMotionMask = 1 << iota
	motionMomentum
)

// chatSourceStamp identifies the store state last compiled into chatView.model
// so unchanged timeline inputs skip model reconstruction in O(1).
type chatSourceStamp struct {
	ignoredMode         config.IgnoredMessageMode
	hideJoinLeaves      bool
	hideDeletedMessages bool
	valid               bool
	roomID              id.RoomID
	focusedSession      uint64
	rev                 uint64
	rawLen              int
	hasMoreOlder        bool
	hasEndFooter        bool
	threadsRev          uint64
	receiptsRev         uint64
}

func stampFromSource(src chatTimelineSource) chatSourceStamp {
	return chatSourceStamp{
		valid:               true,
		ignoredMode:         src.IgnoredMode,
		hideJoinLeaves:      src.HideJoinLeaves,
		hideDeletedMessages: src.HideDeletedMessages,
		roomID:              src.RoomID,
		focusedSession:      src.FocusedSession,
		rev:                 src.Rev,
		rawLen:              len(src.Raw),
		hasMoreOlder:        src.HasMoreOlder,
		hasEndFooter:        src.HasEndFooter,
		threadsRev:          src.ThreadsRev,
		receiptsRev:         src.ReceiptsRev,
	}
}

// chatRowSlot provides the reactive row snapshot for one rendered messageRow.
// Recycled core.List cells populate memo; standalone callers (threads, ghost
// overlay, message export) populate sig.
type chatRowSlot struct {
	viewportW *core.Signal[core.Points]
	sig       *core.Signal[chatRowSnapshot]
	memo      *core.Memo[chatRowSnapshot]
	// inThread marks rows of the thread view, whose actions use its composer.
	inThread bool
}

func (s *chatRowSlot) get() chatRowSnapshot {
	if s.memo != nil {
		return s.memo.Get()
	}
	return s.sig.Get()
}

func (s *chatRowSlot) getUntracked() chatRowSnapshot {
	if s.memo != nil {
		return s.memo.GetUntracked()
	}
	return s.sig.GetUntracked()
}

// chatView is the controller for the core.List-backed chat timeline: it owns
// the compiled display projection, room restore/pagination coordination,
// jump-back navigation, far-jump cross-slide, and read-position saving.
type chatView struct {
	host      chatHost
	ref       core.Ref
	boxRef    core.Ref
	columnRef core.Ref
	prof      *chatTraceMonitor

	mu sync.Mutex

	chatRoomSession
	chatBindings

	motionSeq uint64
	jumpSeq   uint64

	// Layout survives a room switch. Only the pending composer push is room-local.
	viewportReady bool
	viewportH     core.Points
	viewportW     core.Points
	belowH        core.Points
	hasBelowH     bool

	onLoadMoreAtStart func(id.RoomID)
	onLoadMoreAtEnd   func(id.RoomID)

	// Test hooks for focused timeline / anchor context loading.
	focusMessageFn    func(ctx context.Context, roomID id.RoomID, target id.EventID) (id.EventID, error)
	focusReadMarkerFn func(ctx context.Context, roomID id.RoomID, target id.EventID) (id.EventID, bool)
}

type chatRoomSession struct {
	roomID         id.RoomID
	roomGen        uint64
	model          *chatTimelineModel
	lastStamp      chatSourceStamp
	focusedSession uint64
	lastSeenTailID id.EventID
	restored       bool
	pendingRestore bool
	lastLoadTopKey string
	lastLoadEndKey string
	dividerRoom    id.RoomID
	divider        chatUnreadDivider
	headBodyYMap   map[string]core.Points
	headSignals    map[string]*chatHeadSignal

	chatScrollState
	chatNavigation
}

type chatScrollState struct {
	mode              chatScrollMode
	motion            chatMotionMask
	scrollY           core.Points
	contentH          core.Points
	hasPlatformScroll bool
	belowPushed       core.Points
	viewableFirst     int
	viewableLast      int
	lastPin           *chatPinTarget
	lastReadRow       id.EventID
	lastLiveCheck     id.EventID
}

type chatBindings struct {
	bindCx            *core.Scope
	modelSig          *core.Signal[*chatTimelineModel]
	viewportWidth     *core.Signal[core.Points]
	hasMoreOlderSig   *core.Signal[bool]
	hasEndFooterSig   *core.Signal[bool]
	focusedSig        *core.Signal[bool]
	followEndSig      *core.Signal[bool]
	awayFromBottomSig *core.Signal[bool]
	unreadJumpedSig   *core.Signal[bool]
	restoredSig       *core.Signal[bool]
	jumpBackTopSig    *core.Signal[chatJumpBackTop]
	jumpLoadingSig    *core.Signal[chatJumpSource]
	motionHeldSig     *core.Signal[bool]
	dayPill           *chatDayPill
	jumpSlide         *chatJumpSlide
}

func newChatRoomSession(roomID id.RoomID, gen uint64) chatRoomSession {
	return chatRoomSession{
		roomID:       roomID,
		roomGen:      gen,
		headBodyYMap: make(map[string]core.Points),
		headSignals:  make(map[string]*chatHeadSignal),
		chatScrollState: chatScrollState{
			mode:          chatModeFollowBottom,
			viewableFirst: -1,
			viewableLast:  -1,
		},
	}
}

func newChatView(host chatHost) *chatView {
	return &chatView{host: host, chatRoomSession: newChatRoomSession("", 0)}
}

func (v *chatView) resetRoomStateLocked(nextRoomID id.RoomID) {
	v.cancelJumpLocked()
	v.motionSeq++
	v.chatRoomSession = newChatRoomSession(nextRoomID, v.roomGen+1)
}

func (v *chatView) ResetForAccountSwitch() {
	v.resetSession("", true)
}

func (v *chatView) ResetForRoom(nextRoomID id.RoomID) {
	v.resetSession(nextRoomID, false)
}

func (v *chatView) resetSession(roomID id.RoomID, accountSwitch bool) {
	v.mu.Lock()
	v.resetRoomStateLocked(roomID)
	if accountSwitch {
		v.belowH, v.hasBelowH = 0, false
	}
	v.mu.Unlock()
	v.cancelJumpSlide()
	v.syncJumpLoading()
	v.syncMotionHeld(false)
	v.publishSignals()
	v.syncJumpBackTop()
}

// BindSignals initializes the fine-grained reactive signals owned by cx.
func (v *chatView) BindSignals(cx *core.Scope) {
	v.mu.Lock()
	v.bindCx = cx
	v.modelSig = core.NewSignal[*chatTimelineModel](cx, v.model)
	v.viewportWidth = core.NewSignal(cx, v.viewportW)
	v.hasMoreOlderSig = core.NewSignal(cx, false)
	v.hasEndFooterSig = core.NewSignal(cx, false)
	v.focusedSig = core.NewSignal(cx, false)
	v.followEndSig = core.NewSignal(cx, true)
	v.awayFromBottomSig = core.NewSignal(cx, false)
	v.unreadJumpedSig = core.NewSignal(cx, false)
	v.restoredSig = core.NewSignal(cx, true)
	v.jumpBackTopSig = core.NewSignal(cx, chatJumpBackTop{})
	v.jumpLoadingSig = core.NewSignal(cx, jumpSourceNone)
	v.motionHeldSig = core.NewSignal(cx, false)
	clear(v.headSignals)
	v.dayPill = newChatDayPill(cx)
	v.jumpSlide = newChatJumpSlide(cx)
	v.mu.Unlock()
	v.publishSignals()
}

// Measurements survive cell recycling. Only mounted accessories need signals.
type chatHeadSignal struct {
	revision *core.Signal[uint64]
	readers  int
}

func (v *chatView) setHeadBodyY(headKey string, y core.Points) {
	if headKey == "" {
		return
	}
	v.mu.Lock()
	if old, ok := v.headBodyYMap[headKey]; ok && old == y {
		v.mu.Unlock()
		return
	}
	v.headBodyYMap[headKey] = y
	head := v.headSignals[headKey]
	v.mu.Unlock()
	if head != nil {
		head.revision.Update(func(n uint64) uint64 { return n + 1 })
	}
}

func (v *chatView) headBodyY(headKey string, fallback core.Points) core.Points {
	if headKey == "" {
		return fallback
	}
	v.mu.Lock()
	y, ok := v.headBodyYMap[headKey]
	cx := v.bindCx
	head := v.headSignals[headKey]
	if cx != nil {
		if head == nil {
			head = &chatHeadSignal{revision: core.NewSignal(cx, uint64(0))}
			v.headSignals[headKey] = head
		}
		head.readers++
	}
	v.mu.Unlock()
	if head != nil {
		_ = head.revision.Get()
		// Cleanup runs on the accessory's next style evaluation or disposal.
		cx.Cleanup(func() {
			v.mu.Lock()
			head.readers--
			if head.readers == 0 && v.headSignals[headKey] == head {
				delete(v.headSignals, headKey)
			}
			v.mu.Unlock()
		})
	}
	if !ok {
		return fallback
	}
	return y
}

func (v *chatView) IsEmpty() bool {
	return v.modelSig == nil || v.modelSig.Get().Len() == 0
}

func (v *chatView) HasMoreOlder() bool {
	return v.hasMoreOlderSig != nil && v.hasMoreOlderSig.Get()
}

func (v *chatView) HasEndFooter() bool {
	return v.hasEndFooterSig != nil && v.hasEndFooterSig.Get()
}

func (v *chatView) IsFocused() bool {
	return v.focusedSig != nil && v.focusedSig.Get()
}

// ShouldFollowEnd reports whether chatView is actively following the live
// bottom (not viewing a focused history window and not in free-scroll mode).
func (v *chatView) ShouldFollowEnd() bool {
	if v.followEndSig == nil {
		return !v.IsFocused()
	}
	return v.followEndSig.Get()
}

// EnterFreeScroll leaves bottom-follow mode so expanding an inline row (such
// as a collapsed status group) grows downward without scrolling the viewport.
func (v *chatView) EnterFreeScroll() {
	v.mu.Lock()
	v.mode = chatModeFreeScroll
	v.mu.Unlock()
	v.syncAwayFromBottom()
}

func (v *chatView) IsAwayFromBottom() bool {
	return v.awayFromBottomSig != nil && v.awayFromBottomSig.Get()
}

func (v *chatView) IsRestoredSig() bool {
	return v.restoredSig == nil || v.restoredSig.Get()
}

func (v *chatView) SetOnLoadMoreAtStart(fn func(id.RoomID)) {
	v.mu.Lock()
	v.onLoadMoreAtStart = fn
	v.mu.Unlock()
}

func (v *chatView) RearmLoadMoreAtStart(roomID id.RoomID) {
	v.mu.Lock()
	if v.roomID == roomID {
		v.lastLoadTopKey = ""
	}
	v.mu.Unlock()
}

func (v *chatView) SetOnLoadMoreAtEnd(fn func(id.RoomID)) {
	v.mu.Lock()
	v.onLoadMoreAtEnd = fn
	v.mu.Unlock()
}

func (v *chatView) RearmLoadMoreAtEnd(roomID id.RoomID) {
	v.mu.Lock()
	if v.roomID == roomID {
		v.lastLoadEndKey = ""
	}
	v.mu.Unlock()
}

func (v *chatView) rootScope(fallback *core.Scope) *core.Scope {
	if v.host != nil {
		if root := v.host.chatRootScope(); root != nil {
			return root
		}
	}
	if fallback != nil {
		return fallback
	}
	return v.bindCx
}

func (v *chatView) isChatFocused(cx *core.Scope, roomID id.RoomID) bool {
	if v.host == nil || roomID == "" {
		return false
	}
	if sig := v.host.chatSelectedRoomSignal(); sig != nil {
		if sig.GetUntracked() != roomID {
			return false
		}
	} else if v.host.chatInitialRoom() != roomID {
		return false
	}
	if v.host.chatInviteOpen() {
		return false
	}
	if v.host.isSinglePane() {
		if paneSig := v.host.chatActivePaneSignal(); paneSig != nil && paneSig.GetUntracked() != paneChat {
			return false
		}
	}
	focusCx := v.rootScope(cx)
	if focusCx == nil {
		return true
	}
	return focusCx.Env().Lifecycle() == core.LifecycleActive
}

func (v *chatView) IsMotionHeld() bool {
	return v.motionHeldSig != nil && v.motionHeldSig.Get()
}

func (v *chatView) isFollowBottomLocked() bool {
	return v.mode == chatModeFollowBottom && v.focusedSession == 0
}

func (v *chatView) computeAwayFromBottomLocked() bool {
	return v.focusedSession != 0 || (v.restored && v.mode != chatModeFollowBottom && v.model.Len() > 0 &&
		v.contentH > v.viewportH && v.contentH-v.viewportH-v.scrollY > chatAwayFromBottomThreshold)
}

func (v *chatView) syncAwayFromBottom() {
	v.mu.Lock()
	away, follow := v.computeAwayFromBottomLocked(), v.isFollowBottomLocked()
	v.mu.Unlock()
	v.publishScrollMode(away, follow)
}

func (v *chatView) publishScrollMode(away, follow bool) {
	if sig := v.awayFromBottomSig; sig != nil && sig.GetUntracked() != away {
		sig.Set(away)
	}
	if sig := v.followEndSig; sig != nil && sig.GetUntracked() != follow {
		sig.Set(follow)
	}
}

func (v *chatView) publishSignals() {
	v.mu.Lock()
	bindings, model := v.chatBindings, v.model
	focused, restored := v.focusedSession != 0, v.restored
	away, follow := v.computeAwayFromBottomLocked(), v.isFollowBottomLocked()
	v.mu.Unlock()
	if bindings.bindCx == nil {
		return
	}
	bindings.bindCx.Batch(func() {
		bindings.modelSig.Set(model)
		if model == nil {
			bindings.unreadJumpedSig.Set(false)
		}
		bindings.hasMoreOlderSig.Set(model != nil && model.Source.HasMoreOlder)
		bindings.hasEndFooterSig.Set(model != nil && model.Source.HasEndFooter)
		bindings.focusedSig.Set(focused)
		bindings.followEndSig.Set(follow)
		bindings.awayFromBottomSig.Set(away)
		bindings.restoredSig.Set(model.Len() == 0 || restored)
	})
}

func (v *chatView) scheduleSync() {
	postCx := v.rootScope(nil)
	if postCx == nil {
		return
	}
	postCx.Post(func() { v.SyncFromStore(postCx) })
}

func (v *chatView) IsProgrammaticScrolling() bool {
	if v.ref.IsProgrammaticScrolling() {
		return true
	}
	v.mu.Lock()
	s := v.jumpSlide
	v.mu.Unlock()
	return s != nil && s.active()
}

func (v *chatView) SnapshotAndLeaveRoom(prevRoomID, nextRoomID id.RoomID) {
	if prevRoomID != "" && prevRoomID != nextRoomID {
		v.snapshotRoomAnchor(prevRoomID, false)
	}
	v.ResetForRoom(nextRoomID)
}

func (v *chatView) snapshotRoomAnchor(roomID id.RoomID, queueOnly bool) {
	if v.host == nil || v.host.chatStore() == nil || roomID == "" || v.host.previewFor(roomID) != nil {
		return
	}
	v.mu.Lock()
	if v.roomID != roomID || !v.restored || v.model.Len() == 0 {
		v.mu.Unlock()
		return
	}
	if v.isFollowBottomLocked() || (v.hasPlatformScroll && !v.computeAwayFromBottomLocked()) {
		v.mu.Unlock()
		v.setScrollAnchor(roomID, "", 0, !queueOnly)
		return
	}
	_, evID, off, ok := v.topPositionLocked()
	v.mu.Unlock()
	if !ok || evID == "" {
		return
	}
	v.prof.Record(uiprof.ActorUI, "anchor.snapshot", string(roomID), map[string]any{
		"anchor_id": string(evID), "offset": float32(off),
	})
	v.setScrollAnchor(roomID, evID, float32(off), !queueOnly)
}

func readRoomSourceLocked(st *state.Store, rid id.RoomID) (chatTimelineSource, chatSourceStamp) {
	src := chatTimelineSource{RoomID: rid}
	if rid == "" || st == nil {
		return src, stampFromSource(src)
	}
	src.ThreadsRev = st.ThreadsRev[rid]
	src.HasReadReceipts = len(st.ReadReceipts[rid]) > 0 || st.ReceiptsRev[rid] > 0
	src.ReceiptsRev = st.ReceiptsRev[rid]
	if ft := st.FocusedTimelines[rid]; ft != nil {
		src.FocusedSession = ft.Session
		src.FocusTargetID = ft.TargetEventID
		src.Rev = ft.Rev
		src.HasMoreOlder = ft.LoadingOlder || ft.HistoryStart != state.HistoryReached
		src.HasEndFooter = ft.LoadingNewer || ft.HistoryEnd != state.HistoryReached
		stamp := stampFromSource(src)
		stamp.rawLen = len(ft.Messages)
		return src, stamp
	}
	src.Rev = st.TimelineRev[rid]
	if r := st.TimelineRoomLocked(rid); r != nil {
		src.HasMoreOlder = r.LoadingOlder || r.HistoryStart != state.HistoryReached
	}
	stamp := stampFromSource(src)
	stamp.rawLen = len(st.Timelines[rid])
	return src, stamp
}

func (src *chatTimelineSource) snapshotLocked(st *state.Store, messages []*state.Message) {
	src.Raw = slices.Clone(messages)
	src.Threads = maps.Clone(st.Threads[src.RoomID])
	src.ThreadUnread = maps.Clone(st.ThreadUnread[src.RoomID])
	if src.HasReadReceipts {
		src.ReadReceipts = maps.Clone(st.ReadReceipts[src.RoomID])
	}
}

// SyncFromStore is the single reactive entry point driven by App.selectedRoom
// and App.activeRoomTimelineRev.
func (v *chatView) SyncFromStore(cx *core.Scope) {
	if v.host == nil || v.host.chatStore() == nil {
		return
	}
	if rev := v.host.chatRevSignal(); rev != nil {
		_ = rev.Get()
	}
	var rid id.RoomID
	if selected := v.host.chatSelectedRoomSignal(); selected != nil {
		rid = selected.Get()
	} else {
		rid = v.host.chatInitialRoom()
	}
	held := v.IsMotionHeld()

	v.mu.Lock()
	prevStamp := v.lastStamp
	deferred := held && rid == v.roomID && v.model.Len() > 0
	needDivider := rid != "" && v.dividerRoom != rid
	switchedRoom := rid != v.roomID
	v.mu.Unlock()
	if deferred {
		return
	}

	ignoredMode := v.host.chatIgnoredMessagesMode()
	hideJoinLeaves := v.host.chatHidesJoinLeaves()
	hideDeletedMessages := v.host.chatHidesDeletedMessages()
	if p := v.host.previewFor(rid); p != nil {
		h := p.history.Get()
		src := chatTimelineSource{RoomID: rid, Rev: h.rev, IgnoredMode: ignoredMode, HideJoinLeaves: hideJoinLeaves, HideDeletedMessages: hideDeletedMessages, Raw: h.messages, HasMoreOlder: h.older != "" && h.err == nil}
		if stampFromSource(src) != prevStamp {
			cx.Untrack(func() { v.ApplyModel(cx, buildChatTimelineModel(src)) })
		}
		return
	}
	var src chatTimelineSource
	var stamp chatSourceStamp
	var divider chatUnreadDivider
	froze := false
	unchanged := false
	jumped := v.unreadJumpedSig != nil && v.unreadJumpedSig.GetUntracked()
	var unread int
	v.host.chatStore().WithRLock(func(st *state.Store) {
		if jumped && !switchedRoom {
			unread, _ = st.UnreadCountAfterReadLocked(rid)
		}
		src, stamp = readRoomSourceLocked(st, rid)
		stamp.ignoredMode = ignoredMode
		stamp.hideJoinLeaves = hideJoinLeaves
		stamp.hideDeletedMessages = hideDeletedMessages
		if needDivider && len(st.Timelines[rid]) > 0 {
			divider, froze = unreadDividerLocked(st, rid), true
		}
		if prevStamp.valid && prevStamp == stamp && !froze {
			unchanged = true
			return
		}
		messages := st.Timelines[rid]
		if ft := st.FocusedTimelines[rid]; ft != nil {
			messages = ft.Messages
		}
		src.snapshotLocked(st, messages)
	})
	if jumped && unread == 0 {
		v.unreadJumpedSig.Set(false)
	}
	if unchanged {
		return
	}
	if froze {
		v.mu.Lock()
		if v.dividerRoom != rid {
			v.dividerRoom, v.divider = rid, divider
		}
		v.mu.Unlock()
	}
	model := v.buildModel(src)
	if cx != nil {
		cx.Untrack(func() { v.ApplyModel(cx, model) })
	} else {
		v.ApplyModel(cx, model)
	}
}

func (v *chatView) buildModel(src chatTimelineSource) *chatTimelineModel {
	if v.host != nil {
		src.IgnoredMode = v.host.chatIgnoredMessagesMode()
		src.HideJoinLeaves = v.host.chatHidesJoinLeaves()
		src.HideDeletedMessages = v.host.chatHidesDeletedMessages()
	}
	v.mu.Lock()
	if v.dividerRoom == src.RoomID {
		src.UnreadDivider = v.divider
	}
	v.mu.Unlock()
	return buildChatTimelineModel(src)
}

// ApplyModel applies a newly compiled chatTimelineModel and runs one-shot
// room restoration or live incoming-message auto-follow.
func (v *chatView) ApplyModel(cx *core.Scope, model *chatTimelineModel) {
	if model == nil || model.Source.RoomID == "" {
		v.ResetForRoom("")
		return
	}
	rid, session := model.Source.RoomID, model.Source.FocusedSession
	v.mu.Lock()
	sameRoom := v.roomID == rid
	if !sameRoom || (model.Len() == 0 && v.focusedSession != session) {
		// SyncFromStore freezes the new divider before compiling the first model.
		frozen := v.dividerRoom == rid
		firstMotion := v.motion
		initial := v.roomID == "" && session == 0 && model.Len() > 0
		v.resetRoomStateLocked(rid)
		if frozen {
			v.dividerRoom, v.divider = rid, model.Source.UnreadDivider
		}
		if initial {
			v.motion = firstMotion
		}
	}
	if model.Len() == 0 {
		v.focusedSession = session
		v.mu.Unlock()
		v.installModel(model, false)
		return
	}
	if session != 0 {
		switched := v.focusedSession != session
		v.focusedSession, v.mode = session, chatModeFreeScroll
		v.restored, v.pendingRestore = true, false
		var focus chatFocusTarget
		if switched {
			focus, v.pendingFocus = v.pendingFocus, chatFocusTarget{}
		}
		v.mu.Unlock()
		v.applyFocusedModel(model, focus, switched, sameRoom)
		return
	}
	if v.focusedSession != 0 {
		v.focusedSession, v.restored = 0, true
	}
	gen, restored, vpReady := v.roomGen, v.restored, v.viewportReady
	follow, inMotion := v.isFollowBottomLocked(), v.motion != 0
	prevTailID := v.lastSeenTailID
	v.pendingRestore = !restored && !vpReady
	v.mu.Unlock()

	var tailID id.EventID
	var ownTail bool
	if tail := model.LatestReal; tail != nil {
		tailID, ownTail = tail.EventID, tail.IsPending
		if !ownTail && tail.Sender != "" && v.host != nil && v.host.chatStore() != nil {
			v.host.chatStore().WithRLock(func(st *state.Store) { ownTail = tail.Sender == st.Account.UserID })
		}
	}
	keepBottom := restored && follow && !inMotion && (prevTailID == "" || tailID == prevTailID || ownTail)

	v.prof.Record(uiprof.ActorUI, "scroll.timeline_changed", string(rid), map[string]any{
		"msg_count": model.Len(), "restored": restored, "follow_bottom": follow,
		"viewport_ready": vpReady, "keep_bottom": keepBottom, "tail_id": string(tailID),
	})

	if !restored {
		if !vpReady {
			v.installModelWith(model, chatInstallOpts{deferPublish: true})
			return
		}
		v.installAndRestore(cx, gen, rid, model)
		return
	}

	v.installModel(model, keepBottom)

	if tailID == "" || tailID == prevTailID {
		return
	}
	v.mu.Lock()
	if v.roomGen != gen {
		v.mu.Unlock()
		return
	}
	v.lastSeenTailID = tailID
	follow, inMotion = v.isFollowBottomLocked(), v.motion != 0
	v.mu.Unlock()

	if follow && !inMotion && v.isChatFocused(cx, rid) {
		v.applyUnreadAutoFollow(cx, gen, rid)
	}
}

// A short timeline needs a first page even if no scroll event fires.
func (v *chatView) topLoadLocked(onlyIfShort bool) func() {
	if v.onLoadMoreAtStart == nil || v.model == nil || !v.model.Source.HasMoreOlder {
		return nil
	}
	rid := v.roomID
	if rid == "" {
		rid = v.model.Source.RoomID
	}
	key := chatEmptyTopLoadKey
	if v.model.Len() > 0 {
		if !v.restored || (onlyIfShort && (v.viewportH <= 0 || v.contentHeightLocked(uiPt(56)) >= v.viewportH)) {
			return nil
		}
		key = v.model.Rows[0].Key
	}
	if rid == "" || key == "" || v.lastLoadTopKey == key {
		return nil
	}
	v.lastLoadTopKey = key
	fn := v.onLoadMoreAtStart
	return func() { fn(rid) }
}

func (v *chatView) OnLoadMoreAtStart() {
	v.mu.Lock()
	load := v.topLoadLocked(false)
	v.mu.Unlock()
	if load != nil {
		load()
	}
}

func (v *chatView) OnLoadMoreAtEnd() {
	v.mu.Lock()
	if v.onLoadMoreAtEnd == nil || v.roomID == "" || v.focusedSession == 0 || v.model == nil || !v.model.Source.HasEndFooter || v.model.Len() == 0 {
		v.mu.Unlock()
		return
	}
	key := v.model.Rows[v.model.Len()-1].Key
	if key == "" || v.lastLoadEndKey == key {
		v.mu.Unlock()
		return
	}
	v.lastLoadEndKey = key
	rid, fn := v.roomID, v.onLoadMoreAtEnd
	v.mu.Unlock()
	fn(rid)
}

// OnLayout records viewport dimensions, kicks off any deferred restore, and
// shifts scrolled-up timelines when views stacked under the timeline grow/shrink.
func (v *chatView) OnLayout(cx *core.Scope, b core.Bounds) {
	if b.Size.Height <= 0 {
		return
	}
	below, hasBelow := v.belowTimelineHeight()
	var targetEvent id.EventID
	if v.host != nil {
		targetEvent = v.host.chatComposerTargetEvent()
	}

	v.mu.Lock()
	prevViewportH := v.viewportH
	v.viewportW = b.Size.Width
	v.viewportH = b.Size.Height
	v.viewportReady = true
	vwSig := v.viewportWidth
	var composerShift core.Points
	var modeChanged bool
	if hasBelow {
		if v.hasBelowH && v.restored && v.motion == 0 {
			delta := below - v.belowH
			if math.Abs(float64(delta)) > 0.5 {
				if delta > 0 && targetEvent != "" {
					// When replying/editing a target message, only nudge enough to uncover
					// the target if the growing composer/keyboard would occlude it; leave
					// unoccluded targets untouched. Use ListItemRange rather than mounted
					// cell Bounds so a large keyboard shrink that recycles the bottom row
					// still knows its exact content geometry.
					if v.model != nil {
						if idx := v.model.IndexByEventID(targetEvent); idx >= 0 {
							if start, size, ok := v.ref.ListItemRange(idx); ok && size > 0 {
								rowTop := start - v.scrollY
								rowBottom := start + size - v.scrollY
								newBottom := b.Size.Height
								nudge := core.Points(0)
								if rowBottom > newBottom {
									pad := min(uiPt(8), max(core.Points(0), b.Size.Height-size))
									nudge = (rowBottom + pad) - newBottom
									if rowTop > 0 && nudge > rowTop {
										nudge = rowTop
									}
									if nudge < 0 {
										nudge = 0
									}
								}
								if v.contentH > 0 {
									if maxNudge := max(core.Points(0), v.contentH-b.Size.Height-v.scrollY); nudge > maxNudge {
										nudge = maxNudge
									}
								}
								composerShift = nudge
								v.belowPushed += nudge
								if v.mode != chatModeFreeScroll {
									v.mode = chatModeFreeScroll
									modeChanged = true
								}
							}
						}
					}
				} else if !v.isFollowBottomLocked() {
					if delta > 0 {
						composerShift = delta
						v.belowPushed += delta
					} else if v.belowPushed > 0 {
						undo := min(v.belowPushed, -delta)
						composerShift = -undo
						v.belowPushed -= undo
					}
				}
			}
		}
		v.belowH = below
		v.hasBelowH = true
	}
	pendingRestore := v.pendingRestore && !v.restored && v.model.Len() > 0
	gen := v.roomGen
	rid := v.roomID
	model := v.model
	var reachedBottom bool
	if !pendingRestore && v.restored && v.hasPlatformScroll && prevViewportH > 0 && b.Size.Height > prevViewportH+0.5 &&
		v.mode == chatModeFreeScroll && v.focusedSession == 0 && v.motion == 0 && v.contentH > 0 {
		nextY := v.scrollY + composerShift
		if nextY < 0 {
			nextY = 0
		}
		if maxY := max(core.Points(0), v.contentH-b.Size.Height); nextY > maxY {
			nextY = maxY
		}
		if v.contentH-b.Size.Height-nextY <= chatAtBottomThreshold {
			v.mode = chatModeFollowBottom
			v.belowPushed = 0
			v.clearJumpBackLocked()
			reachedBottom = true
		}
	}
	v.mu.Unlock()

	if vwSig != nil && vwSig.GetUntracked() != b.Size.Width {
		vwSig.Set(b.Size.Width)
	}
	if pendingRestore {
		v.installAndRestore(cx, gen, rid, model)
		return
	}
	if composerShift != 0 {
		v.ref.ScrollBy(core.Point{Y: composerShift})
	}
	if modeChanged || reachedBottom {
		v.syncAwayFromBottom()
	}
	if reachedBottom {
		v.markReadAtBottom(cx, rid)
	}
}

// markReadAtBottom marks the focused room read after a layout change brings
// its newest message into view.
func (v *chatView) markReadAtBottom(cx *core.Scope, roomID id.RoomID) {
	v.syncJumpBackTop()
	if !v.isChatFocused(cx, roomID) {
		return
	}
	v.mu.Lock()
	var latest *state.Message
	if v.roomID == roomID && v.model != nil {
		latest = v.model.LatestReal
	}
	v.mu.Unlock()
	v.markRoomReadUpTo(roomID, latest, true)
}

func (v *chatView) belowTimelineHeight() (core.Points, bool) {
	col, okCol := v.columnRef.Bounds()
	box, okBox := v.boxRef.Bounds()
	if !okCol || !okBox || col.Size.Height <= 0 || box.Size.Height <= 0 {
		return 0, false
	}
	below := (col.Origin.Y + col.Size.Height) - (box.Origin.Y + box.Size.Height)
	if below < 0 {
		below = 0
	}
	return below, true
}

func (v *chatView) OnViewableItemsChange(vi core.ViewableItems) {
	first, last := -1, -1
	for _, tok := range vi.Viewable {
		if first < 0 || tok.Index < first {
			first = tok.Index
		}
		if tok.Index > last {
			last = tok.Index
		}
	}
	v.mu.Lock()
	v.viewableFirst = first
	v.viewableLast = last
	landing := v.unreadLanding != nil
	v.mu.Unlock()
	if landing {
		v.finishUnreadLanding()
	}
}

// Take one viewport snapshot. Estimates are for navigation only; receipts
// always use the range actually reported by the list.
func (v *chatView) OnScroll(cx *core.Scope, ev core.ScrollEvent) {
	if ev.Stale {
		return
	}
	v.mu.Lock()
	v.scrollY, v.contentH = ev.Offset.Y, ev.ContentSize.Height
	if ev.Size.Height > 0 {
		v.viewportH = ev.Size.Height
	}
	v.hasPlatformScroll, v.lastPin = true, nil
	rid, model := v.roomID, v.model
	focused := v.focusedSession != 0
	atBottom := v.contentH <= v.viewportH || v.contentH-v.viewportH-v.scrollY <= chatAtBottomThreshold
	userScroll := v.restored && !ev.Programmatic
	stackLen := len(v.jumpBack)
	loading := v.jumpLoading
	if userScroll {
		if !focused && atBottom {
			v.mode = chatModeFollowBottom
			if stackLen > 0 {
				v.clearJumpBackLocked()
			}
		} else {
			v.mode = chatModeFreeScroll
			if v.jumpCancel != nil || v.unreadLanding != nil {
				v.cancelJumpLocked()
			}
		}
	}
	var pillDay time.Time
	var anchor chatLiveAnchor
	if !atBottom {
		v.lastLiveCheck = ""
	}
	showDay := userScroll && v.contentH > v.viewportH+chatAtBottomThreshold
	if v.restored && model.Len() > 0 && (showDay || len(v.jumpBack) > 0 || (focused && atBottom)) {
		if first, last, off, ok := v.viewableRowRangeWithOffsetLocked(); ok {
			if len(v.jumpBack) > 0 {
				v.pruneJumpBackForViewportLocked(first, last)
			}
			if showDay {
				pillDay = chatRowTimestamp(model.Rows[first])
			}
			if top := model.Rows[first].AnchorEventID; focused && atBottom && top != v.lastLiveCheck {
				v.lastLiveCheck = top
				anchor = chatLiveAnchor{eventID: top, offset: off, estimated: model.Rows[v.estimatedFirstLocked()].AnchorEventID}
			}
		}
	}
	var readMsg *state.Message
	if userScroll && (focused || atBottom) {
		if first, last, ok := v.reportedRowRangeLocked(); ok && (focused || last == model.Len()-1) {
			if msg := model.lastReadMessage(first, last); msg != nil && msg.EventID != v.lastReadRow {
				readMsg, v.lastReadRow = msg, msg.EventID
			}
		}
	} else if !atBottom {
		v.lastReadRow = ""
	}
	away, follow := v.computeAwayFromBottomLocked(), v.isFollowBottomLocked()
	stackChanged, loadingChanged := len(v.jumpBack) != stackLen, v.jumpLoading != loading
	cancelSlide := !atBottom && v.motion != 0 && v.jumpSlide != nil && v.jumpSlide.active()
	v.mu.Unlock()

	if cancelSlide {
		v.cancelJumpSlide()
	}
	v.publishScrollMode(away, follow)
	if loadingChanged {
		v.syncJumpLoading()
	}
	if stackChanged {
		v.syncJumpBackTop()
	}
	if !pillDay.IsZero() && v.dayPill != nil {
		v.dayPill.Show(pillDay)
	}
	if anchor.eventID != "" && v.returnToLive(cx, rid, &anchor, false) {
		return
	}
	if readMsg != nil && v.isChatFocused(cx, rid) && (!focused || v.focusedContinuesReading(rid, model)) {
		v.markRoomReadUpTo(rid, readMsg, !focused)
	}
}

func (v *chatView) OnDragStart(roomID id.RoomID) {
	v.setMotion(motionDragging, true)
}

func (v *chatView) OnDragEnd(roomID id.RoomID, _ core.ScrollEvent) {
	v.setMotion(motionDragging, false)
}

func (v *chatView) OnMomentumStart() {
	v.setMotion(motionMomentum, true)
}

func (v *chatView) OnMomentumEnd() {
	v.setMotion(motionMomentum, false)
}

func (v *chatView) OnScrollEnd() {
	v.setMotion(0, false)
}

func (v *chatView) setMotion(kind chatMotionMask, active bool) {
	v.mu.Lock()
	if kind == 0 && v.motion&motionDragging != 0 {
		// An instant ScrollTo landed under the finger; OnDragEnd ends the drag.
		v.mu.Unlock()
		return
	}
	switch {
	case active:
		v.motion |= kind
	case kind == 0:
		v.motion = 0
	default:
		v.motion &^= kind
	}
	v.motionSeq++
	seq, held, cx, rid := v.motionSeq, v.motion != 0, v.bindCx, v.roomID
	v.mu.Unlock()
	if active && kind == motionDragging {
		v.cancelJumpSlide()
	}
	if held {
		v.syncMotionHeld(true)
		return
	}
	finish := func() {
		v.syncMotionHeld(false)
		v.scheduleSync()
	}
	if kind == motionDragging && cx != nil {
		// A fling can start immediately after drag end, before the next tick.
		cx.Post(func() {
			v.mu.Lock()
			idle := v.motionSeq == seq && v.motion == 0
			v.mu.Unlock()
			if idle {
				finish()
			}
		})
		return
	}
	if kind == 0 {
		v.finishUnreadLanding()
	}
	finish()
	if kind == 0 && rid != "" {
		v.snapshotRoomAnchor(rid, true)
	}
}

func (v *chatView) syncMotionHeld(held bool) {
	v.mu.Lock()
	sig := v.motionHeldSig
	v.mu.Unlock()
	if sig != nil && sig.GetUntracked() != held {
		sig.Set(held)
	}
}

func (v *chatView) markRoomReadUpTo(roomID id.RoomID, msg *state.Message, atBottom bool) {
	if v.host == nil || v.host.chatStore() == nil || roomID == "" || msg == nil || msg.EventID == "" || v.host.previewFor(roomID) != nil {
		return
	}
	svc := v.host.chatLocalMatrix()
	if svc == nil || !svc.AdvanceReadPosition(context.Background(), roomID, msg, atBottom) {
		return
	}
	v.host.chatStateChanged()
}

func (v *chatView) setScrollAnchor(roomID id.RoomID, anchorID id.EventID, offset float32, immediate bool) bool {
	if v.host == nil || v.host.chatLocalMatrix() == nil || v.host.previewFor(roomID) != nil {
		return false
	}
	return v.host.chatLocalMatrix().SetScrollAnchor(roomID, anchorID, offset, immediate)
}

func (v *chatView) FlushAsync() {
	if v.host == nil || v.host.chatLocalMatrix() == nil {
		return
	}
	v.host.chatLocalMatrix().FlushReadPositions()
}

func (v *chatView) SnapshotActiveAnchor() {
	v.mu.Lock()
	rid := v.roomID
	v.mu.Unlock()
	if rid != "" {
		v.snapshotRoomAnchor(rid, false)
	}
}

// Only core.List's viewability report can advance the read position. Pins and
// scroll geometry may approximate the viewport for navigation and jump slides.
func (v *chatView) reportedRowRangeLocked() (first, last int, ok bool) {
	first, last = v.viewableFirst, v.viewableLast
	return first, last, first >= 0 && last >= first && last < v.model.Len()
}

func (v *chatView) estimatedFirstLocked() int {
	if v.contentH <= 0 || v.scrollY <= 0 {
		return 0
	}
	return min(int(float64(v.scrollY)/float64(v.contentH)*float64(v.model.Len())), v.model.Len()-1)
}

func (v *chatView) viewableRowRangeWithOffsetLocked() (first, last int, topOffset core.Points, ok bool) {
	n := v.model.Len()
	if n == 0 {
		return -1, -1, 0, false
	}
	if pos, hasPos := v.ref.ListPosition(); hasPos && pos.Index >= 0 && pos.Index < n {
		first = pos.Index
		topOffset = pos.Offset
		last = v.viewableLast
		if last < first || last >= n {
			last = min(n-1, first+16)
		}
		return first, last, topOffset, true
	}
	if first, last, ok := v.reportedRowRangeLocked(); ok {
		return first, last, 0, true
	}
	if pin := v.lastPin; pin != nil && pin.rowIndex < n {
		return pin.rowIndex, min(n-1, pin.rowIndex+16), -pin.viewOffset, true
	}
	if v.hasPlatformScroll {
		first = v.estimatedFirstLocked()
		return first, min(n-1, first+16), 0, true
	}
	return -1, -1, 0, false
}

func (v *chatView) viewableRowRangeLocked() (first, last int, ok bool) {
	first, last, _, ok = v.viewableRowRangeWithOffsetLocked()
	return first, last, ok
}

func (v *chatView) topPositionLocked() (index int, eventID id.EventID, offset core.Points, ok bool) {
	first, _, off, has := v.viewableRowRangeWithOffsetLocked()
	if !has || first < 0 || first >= v.model.Len() {
		return -1, "", 0, false
	}
	return first, v.model.Rows[first].AnchorEventID, off, true
}

func (v *chatView) TopPosition() (index int, eventID id.EventID, offset core.Points, ok bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.topPositionLocked()
}

func (v *chatView) Metrics() (offsetY, contentH, viewportH core.Points) {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.scrollY, v.contentHeightLocked(uiPt(64)), v.viewportH
}

func (v *chatView) contentHeightLocked(estimate core.Points) core.Points {
	if v.contentH <= 0 {
		return core.Points(v.model.Len()) * estimate
	}
	return v.contentH
}

// NudgeScroll updates scrollY before the list commits. Use the same geometry
// as ListIndexAtPoint when measuring rows relative to the viewport.
func (v *chatView) committedListPosition() (first int, scrollY core.Points, ok bool) {
	pos, ok := v.ref.ListPosition()
	if !ok {
		return 0, 0, false
	}
	start, _, ok := v.ref.ListItemRange(pos.Index)
	return pos.Index, start + pos.Offset, ok
}

func (v *chatView) EventIDAtPageY(pageY core.Points) (evID id.EventID, localY, viewportH core.Points, ok bool) {
	bounds, ok := v.ref.Bounds()
	if !ok || bounds.Size.Height <= 0 {
		return "", 0, 0, false
	}
	localY = pageY - bounds.Origin.Y
	viewportH = bounds.Size.Height
	if v.modelSig == nil {
		return "", localY, viewportH, true
	}
	model := v.modelSig.GetUntracked()
	selectableID := func(index int) id.EventID {
		if index < 0 || index >= model.Len() {
			return ""
		}
		row := &model.Rows[index]
		if row.Kind != chatRowMessage || row.Msg == nil {
			return ""
		}
		return row.Msg.EventID
	}
	point := core.Point{X: bounds.Origin.X + bounds.Size.Width/2, Y: pageY}
	if index, hit := v.ref.ListIndexAtPoint(point); hit {
		if target := selectableID(index); target != "" {
			return target, localY, viewportH, true
		}
	}

	// Gaps, dividers and points beyond either edge select the nearest visible
	// message. Keep localY unbounded for dragEdgeSpeed even without a target.
	first, scrollY, placed := v.committedListPosition()
	if !placed {
		return "", localY, viewportH, true
	}
	contentY := scrollY + localY
	bestDist := core.Points(math.MaxFloat32)
	for index := first; index < model.Len(); index++ {
		start, size, found := v.ref.ListItemRange(index)
		if !found || start >= scrollY+viewportH {
			break
		}
		target := selectableID(index)
		if target == "" || size <= 0 || start+size <= scrollY {
			continue
		}
		dist := max(start-contentY, contentY-(start+size), 0)
		if dist < bestDist {
			evID, bestDist = target, dist
		}
		if start+size >= contentY {
			break
		}
	}
	return evID, localY, viewportH, true
}

func (v *chatView) IsFollowingBottom() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.isFollowBottomLocked()
}

func (v *chatView) IsRestored() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.restored
}

func (v *chatView) Mode() chatScrollMode {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.mode
}

// SnapshotActiveAnchor captures the active room's viewport anchor before
// matrix.Service.Stop flushes queued read positions to SQLite.
func (a *App) SnapshotActiveAnchor() {
	a.chatView.SnapshotActiveAnchor()
}
