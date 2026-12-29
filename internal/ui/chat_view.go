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
	"crychic/internal/locales"
	"crychic/internal/matrix/mxerr"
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
	chatModePinned
	chatModeAnimatingJump
	chatModePageScroll
)

// chatMotionMask tracks active user scroll motion (drag and/or momentum).
type chatMotionMask uint8

const (
	motionDragging chatMotionMask = 1 << iota
	motionMomentum
)

// chatPinTarget describes the destination of a programmatic scroll or room restore.
type chatPinTarget struct {
	end            bool
	key            string
	rowHint        int
	viewPos        float32
	viewOffset     core.Points
	followOnSettle bool
}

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

type chatRestoreKind uint8

const (
	restoreNone chatRestoreKind = iota
	restoreImmediate
	restoreAsyncAnchor
	restoreHydrationStub
	restoreAsyncMarker
)

type chatRestorePlan struct {
	kind           chatRestoreKind
	branch         string
	extra          map[string]any
	unread         int
	pin            chatPinTarget
	setUserMoved   bool
	markRead       bool
	markReadMsg    *state.Message
	clearFocused   bool
	anchorTarget   id.EventID
	markerTarget   id.EventID
	fallback       *chatRestorePlan
	deferredReason map[string]any
}

type chatInstallOpts struct {
	keepBottom   bool
	initialPin   *chatPinTarget
	animated     bool
	setUserMoved bool
	deferPublish bool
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

	model     *chatTimelineModel
	lastStamp chatSourceStamp

	roomID         id.RoomID
	focusedSession uint64
	roomGen        uint64
	mode           chatScrollMode
	motion         chatMotionMask
	motionSeq      uint64
	restored       bool
	pendingRestore bool
	viewportReady  bool
	userMoved      bool
	lastPinRow     int
	lastPinOffset  core.Points
	lastPinValid   bool
	lastSeenTailID id.EventID

	scrollY           core.Points
	contentH          core.Points
	viewportH         core.Points
	viewportW         core.Points
	hasPlatformScroll bool
	belowH            core.Points
	belowPushed       core.Points
	hasBelowH         bool
	viewableFirst     int
	viewableLast      int

	headBodyYMap map[string]core.Points
	headBodyYRev *core.Signal[uint64]

	onLoadMoreAtStart func(id.RoomID)
	onLoadMoreAtEnd   func(id.RoomID)
	lastLoadTopKey    string
	lastLoadEndKey    string

	// divider freezes the room's unread divider while the user stays in it.
	dividerRoom id.RoomID
	divider     chatUnreadDivider

	jumpSeq            uint64
	jumpCancel         context.CancelFunc
	jumpLoading        chatJumpSource
	markerFocusPending bool
	unreadMarker       id.EventID // Explicit pill jump, as opposed to initial restore.
	unreadLanding      *chatPinTarget
	anchorFocusPending bool
	anchorFocusOffset  core.Points
	anchorLoadingGen   uint64
	jumpBack           []chatJumpBackEntry

	// Test hooks for focused timeline / anchor context loading.
	focusMessageFn       func(ctx context.Context, roomID id.RoomID, target id.EventID) (id.EventID, error)
	loadMessageContextFn func(ctx context.Context, roomID id.RoomID, target id.EventID) bool
	focusReadMarkerFn    func(ctx context.Context, roomID id.RoomID, target id.EventID) (id.EventID, bool)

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

func newChatView(host chatHost) *chatView {
	return &chatView{
		host:          host,
		mode:          chatModeFollowBottom,
		viewableFirst: -1,
		viewableLast:  -1,
		headBodyYMap:  make(map[string]core.Points),
	}
}

// ResetForAccountSwitch clears room-indexed timeline caches and pending jumps
// so switching accounts never matches a previous account's room stamp.
func (v *chatView) ResetForAccountSwitch() {
	v.mu.Lock()
	cancel := v.jumpCancel
	v.jumpCancel = nil
	v.jumpSeq++
	v.jumpLoading = jumpSourceNone
	v.markerFocusPending = false
	v.unreadMarker = ""
	v.unreadLanding = nil
	v.anchorFocusPending = false
	v.anchorFocusOffset = 0
	v.anchorLoadingGen = 0
	v.roomID = ""
	v.focusedSession = 0
	v.roomGen++
	v.lastStamp = chatSourceStamp{}
	v.model = nil
	v.mode = chatModeFollowBottom
	v.motion = 0
	v.restored = false
	v.pendingRestore = false
	v.userMoved = false
	v.scrollY = 0
	v.contentH = 0
	v.hasPlatformScroll = false
	v.belowH = 0
	v.hasBelowH = false
	v.viewableFirst = -1
	v.viewableLast = -1
	v.lastSeenTailID = ""
	v.dividerRoom = ""
	v.divider = chatUnreadDivider{}
	v.lastLoadTopKey = ""
	v.lastLoadEndKey = ""
	v.jumpBack = nil
	v.mu.Unlock()
	v.cancelJumpSlide()
	v.syncJumpLoading()
	v.syncMotionHeld(false)
	if cancel != nil {
		cancel()
	}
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
	v.headBodyYRev = core.NewSignal(cx, uint64(0))
	v.dayPill = newChatDayPill(cx)
	v.jumpSlide = newChatJumpSlide(cx)
	v.mu.Unlock()
	v.publishSignals()
}

func (v *chatView) setHeadBodyY(headKey string, y core.Points) {
	if headKey == "" {
		return
	}
	v.mu.Lock()
	if cur, ok := v.headBodyYMap[headKey]; ok && cur == y {
		v.mu.Unlock()
		return
	}
	v.headBodyYMap[headKey] = y
	sig := v.headBodyYRev
	v.mu.Unlock()
	if sig != nil {
		sig.Update(func(n uint64) uint64 { return n + 1 })
	}
}

func (v *chatView) headBodyY(headKey string, fallback core.Points) core.Points {
	if v.headBodyYRev != nil {
		_ = v.headBodyYRev.Get()
	}
	if headKey == "" {
		return fallback
	}
	v.mu.Lock()
	y, ok := v.headBodyYMap[headKey]
	v.mu.Unlock()
	if !ok {
		return fallback
	}
	return y
}

func (v *chatView) IsEmpty() bool {
	if v.modelSig == nil {
		return true
	}
	return v.modelSig.Get().Len() == 0
}

func (v *chatView) HasMoreOlder() bool {
	if v.hasMoreOlderSig == nil {
		return false
	}
	return v.hasMoreOlderSig.Get()
}

func (v *chatView) HasEndFooter() bool {
	if v.hasEndFooterSig == nil {
		return false
	}
	return v.hasEndFooterSig.Get()
}

func (v *chatView) IsFocused() bool {
	if v.focusedSig == nil {
		return false
	}
	return v.focusedSig.Get()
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
	if v.mode == chatModeFollowBottom {
		v.mode = chatModeFreeScroll
	}
	v.mu.Unlock()
	v.syncAwayFromBottom()
}

func (v *chatView) IsAwayFromBottom() bool {
	if v.awayFromBottomSig == nil {
		return false
	}
	return v.awayFromBottomSig.Get()
}

func (v *chatView) IsRestoredSig() bool {
	if v.restoredSig == nil {
		return true
	}
	return v.restoredSig.Get()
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
	if v.host != nil && v.host.chatRootScope() != nil {
		return v.host.chatRootScope()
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
	if v.motionHeldSig == nil {
		return false
	}
	return v.motionHeldSig.Get()
}

func (v *chatView) isFollowBottomLocked() bool {
	return v.mode == chatModeFollowBottom && v.focusedSession == 0
}

func (v *chatView) computeAwayFromBottomLocked() bool {
	if v.focusedSession != 0 {
		return true
	}
	if v.model.Len() == 0 {
		return false
	}
	if !v.restored || v.mode == chatModeFollowBottom {
		return false
	}
	if v.contentH <= v.viewportH {
		return false
	}
	return v.contentH-v.viewportH-v.scrollY > chatAwayFromBottomThreshold
}

func (v *chatView) syncAwayFromBottom() {
	v.mu.Lock()
	awaySig := v.awayFromBottomSig
	followSig := v.followEndSig
	away := v.computeAwayFromBottomLocked()
	follow := v.isFollowBottomLocked()
	v.mu.Unlock()
	if awaySig != nil {
		awaySig.Set(away)
	}
	if followSig != nil {
		followSig.Set(follow)
	}
}

func (v *chatView) syncRestoredSig() {
	v.mu.Lock()
	sig := v.restoredSig
	restoredVis := v.model.Len() == 0 || v.restored
	v.mu.Unlock()
	if sig != nil {
		sig.Set(restoredVis)
	}
}

func (v *chatView) cancelJumpLocked() {
	if v.jumpCancel != nil {
		v.jumpCancel()
		v.jumpCancel = nil
	}
	v.jumpSeq++
	v.jumpLoading = jumpSourceNone
	v.markerFocusPending = false
	v.unreadMarker = ""
	v.unreadLanding = nil
	v.anchorFocusPending = false
	v.anchorFocusOffset = 0
}

func (v *chatView) resetRoomStateLocked(nextRoomID id.RoomID) {
	v.cancelJumpLocked()
	v.roomID = nextRoomID
	v.focusedSession = 0
	v.roomGen++
	v.mode = chatModeFollowBottom
	v.motion = 0
	v.motionSeq++
	v.restored = false
	v.pendingRestore = false
	v.userMoved = false
	v.lastPinRow = 0
	v.lastPinOffset = 0
	v.lastPinValid = false
	v.scrollY = 0
	v.contentH = 0
	v.hasPlatformScroll = false
	v.viewableFirst = -1
	v.viewableLast = -1
	v.lastSeenTailID = ""
	v.anchorLoadingGen = 0
	v.lastLoadTopKey = ""
	v.lastLoadEndKey = ""
	v.belowPushed = 0
	clear(v.headBodyYMap)
	if v.dividerRoom != nextRoomID {
		v.dividerRoom = ""
		v.divider = chatUnreadDivider{}
	}
	v.jumpBack = nil
}

func (v *chatView) publishSignals() {
	v.mu.Lock()
	cx := v.bindCx
	m := v.model
	modelSig := v.modelSig
	hasMoreSig := v.hasMoreOlderSig
	endFooterSig := v.hasEndFooterSig
	focusedSig := v.focusedSig
	followSig := v.followEndSig
	awaySig := v.awayFromBottomSig
	restoredSig := v.restoredSig
	focused := v.focusedSession != 0
	follow := v.isFollowBottomLocked()
	away := v.computeAwayFromBottomLocked()
	restoredVis := m.Len() == 0 || v.restored
	var hasMoreOlder, hasEndFooter bool
	if m != nil {
		hasMoreOlder = m.Source.HasMoreOlder
		hasEndFooter = m.Source.HasEndFooter
	}
	v.mu.Unlock()
	if cx == nil {
		return
	}
	cx.Batch(func() {
		if modelSig != nil {
			modelSig.Set(m)
		}
		if m == nil && v.unreadJumpedSig != nil {
			v.unreadJumpedSig.Set(false)
		}
		if hasMoreSig != nil {
			hasMoreSig.Set(hasMoreOlder)
		}
		if endFooterSig != nil {
			endFooterSig.Set(hasEndFooter)
		}
		if focusedSig != nil {
			focusedSig.Set(focused)
		}
		if followSig != nil {
			followSig.Set(follow)
		}
		if awaySig != nil {
			awaySig.Set(away)
		}
		if restoredSig != nil {
			restoredSig.Set(restoredVis)
		}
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

func (v *chatView) ResetForRoom(nextRoomID id.RoomID) {
	v.mu.Lock()
	v.dividerRoom = ""
	v.divider = chatUnreadDivider{}
	v.resetRoomStateLocked(nextRoomID)
	v.lastStamp = chatSourceStamp{}
	v.model = nil
	v.mu.Unlock()
	v.cancelJumpSlide()
	v.syncJumpLoading()
	v.syncMotionHeld(false)
	v.publishSignals()
	v.syncJumpBackTop()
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
		stamp.threadsRev = st.ThreadsRev[rid]
		return src, stamp
	}
	src.Rev = st.TimelineRev[rid]
	if r := st.TimelineRoomLocked(rid); r != nil {
		src.HasMoreOlder = r.LoadingOlder || r.HistoryStart != state.HistoryReached
	}
	stamp := stampFromSource(src)
	stamp.rawLen = len(st.Timelines[rid])
	stamp.threadsRev = st.ThreadsRev[rid]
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
	hasSelectedSig := v.host.chatSelectedRoomSignal() != nil
	if hasSelectedSig {
		rid = v.host.chatSelectedRoomSignal().Get()
	}
	if !hasSelectedSig {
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

func unreadDividerLocked(st *state.Store, rid id.RoomID) chatUnreadDivider {
	count, lastReadID := st.UnreadSummaryLocked(rid)
	if count == 0 {
		return chatUnreadDivider{}
	}
	if msgs := st.Timelines[rid]; len(msgs) > 0 {
		if idx := state.MessageIndexInSlice(msgs, lastReadID); idx >= 0 && msgs[idx] != nil {
			return chatUnreadDivider{AfterID: lastReadID, AfterTS: msgs[idx].Timestamp}
		}
	}
	pos := st.ReadPositions[rid]
	return chatUnreadDivider{AfterID: pos.EventID, AfterTS: pos.Timestamp}
}

func (v *chatView) buildModel(src chatTimelineSource) *chatTimelineModel {
	if v.host != nil {
		src.IgnoredMode = v.host.chatIgnoredMessagesMode()
		src.HideJoinLeaves = v.host.chatHidesJoinLeaves()
		src.HideDeletedMessages = v.host.chatHidesDeletedMessages()
		if svc := v.host.chatMatrix(); svc != nil {
			src.URLPreviews = svc.URLPreviewsAllowed(src.RoomID)
		}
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
	rid := model.Source.RoomID
	if model.Len() == 0 {
		v.mu.Lock()
		if v.roomID != rid || v.focusedSession != model.Source.FocusedSession {
			v.resetRoomStateLocked(rid)
			v.focusedSession = model.Source.FocusedSession
		}
		v.lastStamp = stampFromSource(model.Source)
		v.mu.Unlock()
		v.installModel(model, false)
		return
	}

	if model.Source.FocusedSession != 0 {
		v.mu.Lock()
		sameRoom := v.roomID == rid
		if !sameRoom {
			v.resetRoomStateLocked(rid)
		}
		switched := v.focusedSession != model.Source.FocusedSession
		v.focusedSession = model.Source.FocusedSession
		v.restored = true
		v.pendingRestore = false
		if v.mode == chatModeFollowBottom {
			v.mode = chatModeFreeScroll
		}
		v.lastStamp = stampFromSource(model.Source)
		markerFocus := switched && v.markerFocusPending
		unreadMarker := v.unreadMarker
		anchorFocus := switched && v.anchorFocusPending
		anchorOff := v.anchorFocusOffset
		if markerFocus {
			v.markerFocusPending = false
			v.unreadMarker = ""
		}
		if anchorFocus {
			v.anchorFocusPending = false
			v.anchorFocusOffset = 0
		}
		target := model.Source.FocusTargetID
		var ghostSnap chatGhostSnapshot
		if sameRoom && switched && !markerFocus && !anchorFocus && target != "" {
			if idx := model.IndexByEventID(target); idx >= 0 {
				ghostSnap = v.captureJumpGhostLocked(v.jumpDirectionToRowLocked(model.Rows[idx]))
			}
		}
		v.mu.Unlock()

		if markerFocus {
			model = v.withMarkerDivider(model, target)
			if unreadMarker != "" {
				v.landAtUnread(model, unreadRowAfter(model, unreadMarker, target), false)
				return
			}
		}
		var pin *chatPinTarget
		var highlightTarget id.EventID
		switch {
		case markerFocus:
			pin = dividerPinTarget(model, target)
		case anchorFocus && target != "":
			if idx := model.IndexByEventID(target); idx >= 0 {
				pin = &chatPinTarget{rowHint: idx, viewPos: 0, viewOffset: -anchorOff}
			}
		case switched && target != "":
			if idx := model.IndexByEventID(target); idx >= 0 {
				pin = &chatPinTarget{rowHint: idx, viewPos: 0.4}
				highlightTarget = target
			}
		}
		if switched && !ghostSnap.Active {
			v.cancelJumpSlide()
		}
		v.installModelWith(model, chatInstallOpts{initialPin: pin, setUserMoved: pin != nil})
		if ghostSnap.Active {
			v.startJumpSlide(ghostSnap)
		}
		if highlightTarget != "" && v.host != nil {
			v.host.highlightMessage(highlightTarget)
		}
		v.syncAwayFromBottom()
		return
	}

	var tailID id.EventID
	var ownTail bool
	if model.LatestReal != nil {
		tailID = model.LatestReal.EventID
		ownTail = model.LatestReal.IsPending
		if !ownTail && model.LatestReal.Sender != "" && v.host != nil && v.host.chatStore() != nil {
			var selfID id.UserID
			v.host.chatStore().WithRLock(func(st *state.Store) {
				selfID = st.Account.UserID
			})
			ownTail = selfID != "" && model.LatestReal.Sender == selfID
		}
	}

	v.mu.Lock()
	if v.roomID != rid {
		prevRoom := v.roomID
		prevMotion := v.motion
		prevMoved := v.userMoved
		v.resetRoomStateLocked(rid)
		if prevRoom == "" {
			v.motion = prevMotion
			v.userMoved = prevMoved
		}
	}
	if v.focusedSession != 0 {
		v.focusedSession = 0
		v.restored = true
	}
	gen := v.roomGen
	restored := v.restored
	follow := v.isFollowBottomLocked()
	inMotion := v.motion != 0
	prevTailID := v.lastSeenTailID
	vpReady := v.viewportReady
	if !restored && !vpReady {
		v.pendingRestore = true
	}
	keepBottom := restored && follow && !inMotion && (prevTailID == "" || tailID == prevTailID || ownTail)
	v.lastStamp = stampFromSource(model.Source)
	v.mu.Unlock()

	v.prof.Record(uiprof.ActorUI, "scroll.timeline_changed", string(rid), map[string]any{
		"msg_count": model.Len(), "restored": restored, "follow_bottom": follow,
		"viewport_ready": vpReady, "keep_bottom": keepBottom, "tail_id": string(tailID),
	})

	if !restored {
		if !vpReady {
			v.installModelWith(model, chatInstallOpts{deferPublish: true})
			v.syncRestoredSig()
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

func (v *chatView) installModel(model *chatTimelineModel, keepBottom bool) {
	v.installModelWith(model, chatInstallOpts{keepBottom: keepBottom})
}

func (v *chatView) installModelWith(model *chatTimelineModel, opts chatInstallOpts) {
	v.mu.Lock()
	v.model = model
	if opts.setUserMoved {
		v.userMoved = true
	}
	var scrollEnd bool
	scrollRow := -1
	var scrollViewPos float32
	var scrollViewOff core.Points
	if opts.initialPin != nil && model.Len() > 0 {
		if opts.initialPin.end {
			scrollEnd = true
			if opts.initialPin.followOnSettle && v.focusedSession == 0 {
				v.mode = chatModeFollowBottom
			} else {
				v.mode = chatModeFreeScroll
			}
		} else {
			rIdx := opts.initialPin.rowHint
			if rIdx < 0 || rIdx >= model.Len() {
				rIdx = -1
			}
			if rIdx < 0 && opts.initialPin.key != "" {
				if kIdx, ok := model.KeyToRow[opts.initialPin.key]; ok {
					rIdx = kIdx
				}
			}
			if rIdx >= 0 {
				scrollRow = rIdx
				scrollViewPos = opts.initialPin.viewPos
				scrollViewOff = opts.initialPin.viewOffset
				v.lastPinRow = rIdx
				v.lastPinOffset = -scrollViewOff
				v.lastPinValid = true
				if opts.initialPin.followOnSettle && v.focusedSession == 0 {
					v.mode = chatModeFollowBottom
				} else {
					v.mode = chatModeFreeScroll
				}
			}
		}
	} else if opts.keepBottom && v.focusedSession == 0 {
		v.mode = chatModeFollowBottom
	}
	loadEmptyTop := v.triggerEmptyTopLoadLocked()
	v.mu.Unlock()

	if !opts.deferPublish {
		v.publishSignals()
	}
	if scrollEnd {
		v.ref.ScrollToEnd(opts.animated)
	} else if scrollRow >= 0 {
		v.ref.ScrollToIndexAt(scrollRow, scrollViewPos, scrollViewOff, opts.animated)
	}
	if loadEmptyTop != nil {
		loadEmptyTop()
	}
}

func (v *chatView) triggerEmptyTopLoadLocked() func() {
	if v.onLoadMoreAtStart == nil || v.model == nil || !v.model.Source.HasMoreOlder {
		return nil
	}
	rid := v.roomID
	if rid == "" {
		rid = v.model.Source.RoomID
	}
	if rid == "" {
		return nil
	}
	if v.model.Len() > 0 {
		// Short timelines (e.g. a 1-message room preview) fill the viewport
		// immediately instead of waiting for a scroll gesture.
		if !v.restored || v.viewportH <= 0 {
			return nil
		}
		estH := v.contentH
		if estH <= 0 {
			estH = core.Points(v.model.Len()) * uiPt(56)
		}
		if estH >= v.viewportH {
			return nil
		}
		key := v.model.Rows[0].Key
		if key == "" || v.lastLoadTopKey == key {
			return nil
		}
		v.lastLoadTopKey = key
		fn := v.onLoadMoreAtStart
		return func() { fn(rid) }
	}
	if v.lastLoadTopKey == chatEmptyTopLoadKey {
		return nil
	}
	v.lastLoadTopKey = chatEmptyTopLoadKey
	fn := v.onLoadMoreAtStart
	return func() { fn(rid) }
}

func (v *chatView) OnLoadMoreAtStart() {
	v.mu.Lock()
	if v.onLoadMoreAtStart == nil || v.roomID == "" || v.model == nil || !v.model.Source.HasMoreOlder {
		v.mu.Unlock()
		return
	}
	if !v.restored && v.model.Len() > 0 {
		v.mu.Unlock()
		return
	}
	key := chatEmptyTopLoadKey
	if v.model.Len() > 0 {
		key = v.model.Rows[0].Key
	}
	if key == "" || v.lastLoadTopKey == key {
		v.mu.Unlock()
		return
	}
	v.lastLoadTopKey = key
	rid, fn := v.roomID, v.onLoadMoreAtStart
	v.mu.Unlock()
	fn(rid)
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

func (v *chatView) planOneShotRestore(cx *core.Scope, rid id.RoomID, model *chatTimelineModel) chatRestorePlan {
	if v.host == nil || v.host.chatStore() == nil || model == nil || model.Len() == 0 {
		return chatRestorePlan{kind: restoreNone}
	}
	if v.host.previewFor(rid) != nil {
		return chatRestorePlan{
			kind: restoreImmediate, branch: "preview", extra: map[string]any{},
			pin: chatPinTarget{end: true, followOnSettle: true},
		}
	}
	var pos state.ReadPosition
	var hasPos bool
	var unread int
	var lastReadEvID id.EventID
	var latestLive *state.Message
	v.host.chatStore().WithRLock(func(st *state.Store) {
		pos, hasPos = st.ReadPositions[rid]
		unread, lastReadEvID = st.UnreadSummaryLocked(rid)
		if tl := st.Timelines[rid]; len(tl) > 0 {
			latestLive = tl[len(tl)-1]
		}
	})

	anchorIdx := model.IndexByEventID(pos.ScrollAnchorID)
	savedReadIdx := model.IndexByEventID(pos.EventID)
	lastReadIdx := model.IndexByEventID(lastReadEvID)
	if lastReadIdx < 0 && savedReadIdx >= 0 {
		lastReadIdx = savedReadIdx
	}

	hasContextLoader := v.loadMessageContextFn != nil || v.focusReadMarkerFn != nil || v.host.chatMatrix() != nil
	if pos.ScrollAnchorID != "" && anchorIdx < 0 && hasContextLoader {
		return chatRestorePlan{
			kind:         restoreAsyncAnchor,
			anchorTarget: normalizeAnchorEventID(pos.ScrollAnchorID),
		}
	}
	if hasPos && model.Len() < chatMinHydrationMsgCount &&
		((pos.ScrollAnchorID != "" && anchorIdx < 0) || (pos.EventID != "" && savedReadIdx < 0)) {
		return chatRestorePlan{
			kind: restoreHydrationStub,
			deferredReason: map[string]any{
				"reason": "hydration_stub", "msg_count": model.Len(),
				"anchor_id": string(pos.ScrollAnchorID), "read_id": string(pos.EventID),
			},
		}
	}
	return v.planRestoreOrFocusMarker(cx, rid, pos, hasPos, anchorIdx, unread, lastReadIdx, model, latestLive)
}

func (v *chatView) planRestoreOrFocusMarker(
	cx *core.Scope, rid id.RoomID,
	pos state.ReadPosition, hasPos bool, anchorIdx, unread, lastReadIdx int, model *chatTimelineModel, latestLive *state.Message,
) chatRestorePlan {
	fallback := v.buildImmediateRestorePlan(cx, rid, pos, hasPos, anchorIdx, unread, lastReadIdx, model, latestLive)
	savedAnchor := pos.ScrollAnchorID != "" && anchorIdx >= 0
	hasMarkerLoader := (v.focusReadMarkerFn != nil || (v.host != nil && v.host.chatMatrix() != nil)) && v.rootScope(cx) != nil
	if hasMarkerLoader && !savedAnchor && unread >= chatAutoFollowMaxUnread && model.UnreadDividerRow < 0 && lastReadIdx < 0 {
		marker := pos.EventID
		v.mu.Lock()
		if v.dividerRoom == rid {
			marker = v.divider.AfterID
		}
		v.mu.Unlock()
		if marker != "" {
			return chatRestorePlan{kind: restoreAsyncMarker, markerTarget: marker, fallback: &fallback}
		}
	}
	return fallback
}

func (v *chatView) buildImmediateRestorePlan(
	cx *core.Scope, rid id.RoomID,
	pos state.ReadPosition, hasPos bool, anchorIdx, unread, lastReadIdx int, model *chatTimelineModel, latestLive *state.Message,
) chatRestorePlan {
	latest := model.LatestReal
	switch {
	case pos.ScrollAnchorID != "" && anchorIdx >= 0:
		return chatRestorePlan{
			kind:         restoreImmediate,
			branch:       "saved_anchor",
			unread:       unread,
			extra:        map[string]any{"anchor_idx": anchorIdx, "anchor_id": string(pos.ScrollAnchorID), "anchor_offset": pos.ScrollAnchorOffset},
			pin:          chatPinTarget{rowHint: anchorIdx, viewPos: 0, viewOffset: -core.Points(pos.ScrollAnchorOffset)},
			setUserMoved: true,
		}
	case unread >= chatAutoFollowMaxUnread && model.UnreadDividerRow >= 0:
		return chatRestorePlan{
			kind:         restoreImmediate,
			branch:       "unread_divider",
			unread:       unread,
			extra:        map[string]any{"divider_idx": model.UnreadDividerRow},
			pin:          chatPinTarget{rowHint: model.UnreadDividerRow, viewPos: 1.0},
			setUserMoved: true,
		}
	case unread >= chatAutoFollowMaxUnread && lastReadIdx >= 0:
		return chatRestorePlan{
			kind:         restoreImmediate,
			branch:       "unread_marker",
			unread:       unread,
			extra:        map[string]any{"last_read_idx": lastReadIdx},
			pin:          chatPinTarget{rowHint: lastReadIdx, viewPos: 1.0},
			setUserMoved: true,
		}
	case unread > 0 && unread < chatAutoFollowMaxUnread && v.isChatFocused(cx, rid):
		markMsg := latestLive
		if markMsg == nil {
			markMsg = latest
		}
		return chatRestorePlan{
			kind:         restoreImmediate,
			branch:       "unread_auto_follow",
			unread:       unread,
			extra:        map[string]any{},
			pin:          chatPinTarget{end: true, followOnSettle: true},
			markRead:     markMsg != nil,
			markReadMsg:  markMsg,
			clearFocused: true,
		}
	case unread > 0 && unread < chatAutoFollowMaxUnread && lastReadIdx >= 0:
		return chatRestorePlan{
			kind:         restoreImmediate,
			branch:       "unread_unfocused",
			unread:       unread,
			extra:        map[string]any{"last_read_idx": lastReadIdx},
			pin:          chatPinTarget{rowHint: lastReadIdx, viewPos: 1.0},
			setUserMoved: true,
		}
	default:
		return chatRestorePlan{
			kind:        restoreImmediate,
			branch:      "bottom",
			unread:      unread,
			extra:       map[string]any{"has_pos": hasPos},
			pin:         chatPinTarget{end: true, followOnSettle: true},
			markRead:    !hasPos && latest != nil && v.isChatFocused(cx, rid),
			markReadMsg: latest,
		}
	}
}

func (v *chatView) commitRestorePlan(cx *core.Scope, gen uint64, rid id.RoomID, model *chatTimelineModel, plan chatRestorePlan, install bool) bool {
	switch plan.kind {
	case restoreNone:
		if install {
			v.installModel(model, false)
			return true
		}
		return false
	case restoreAsyncAnchor:
		if install {
			v.installModel(model, false)
		}
		v.loadAnchorContextAsync(cx, gen, rid, plan.anchorTarget)
		return install
	case restoreHydrationStub:
		if install {
			v.installModel(model, false)
		}
		v.prof.Record(uiprof.ActorUI, "scroll.restore_deferred", string(rid), plan.deferredReason)
		return install
	case restoreAsyncMarker:
		if install {
			v.installModel(model, false)
		}
		if v.focusReadMarkerAsync(cx, gen, rid, plan.markerTarget, false) {
			return install
		}
		if plan.fallback == nil {
			return install
		}
		plan = *plan.fallback
		install = false
	}

	latest := model.LatestReal
	if plan.clearFocused {
		v.clearFocusedTimeline(rid)
	}
	v.mu.Lock()
	if v.roomGen != gen || v.restored || v.motion != 0 || v.markerFocusPending {
		v.mu.Unlock()
		return false
	}
	v.restored = true
	v.pendingRestore = false
	if plan.clearFocused {
		v.focusedSession = 0
		v.cancelJumpLocked()
		v.clearJumpBackLocked()
	}
	if plan.markReadMsg != nil && plan.clearFocused {
		v.lastSeenTailID = plan.markReadMsg.EventID
	} else if latest != nil {
		v.lastSeenTailID = latest.EventID
	}
	v.mu.Unlock()
	if plan.clearFocused {
		v.syncJumpBackTop()
	}

	plan.extra["branch"], plan.extra["unread"] = plan.branch, plan.unread
	v.prof.Record(uiprof.ActorUI, "scroll.restore", string(rid), plan.extra)

	if install {
		v.installModelWith(model, chatInstallOpts{
			initialPin:   &plan.pin,
			setUserMoved: plan.setUserMoved,
		})
	} else if plan.pin.end {
		v.ScrollToEnd(false, plan.pin.followOnSettle)
	} else {
		v.ScrollToIndexAt(plan.pin.rowHint, plan.pin.viewPos, plan.pin.viewOffset, false, plan.pin.followOnSettle)
	}
	if plan.markRead && plan.markReadMsg != nil {
		v.markRoomReadUpTo(rid, plan.markReadMsg, true)
	}
	v.syncAwayFromBottom()
	return true
}

func (v *chatView) installAndRestore(cx *core.Scope, gen uint64, rid id.RoomID, model *chatTimelineModel) {
	plan := v.planOneShotRestore(cx, rid, model)
	v.commitRestorePlan(cx, gen, rid, model, plan, true)
}

func (v *chatView) runOneShotRestore(cx *core.Scope, gen uint64, rid id.RoomID, model *chatTimelineModel) bool {
	plan := v.planOneShotRestore(cx, rid, model)
	return v.commitRestorePlan(cx, gen, rid, model, plan, false)
}

func (v *chatView) focusReadMarkerAsync(cx *core.Scope, gen uint64, rid id.RoomID, marker id.EventID, explicit bool) bool {
	loader := v.focusReadMarkerFn
	if loader == nil && v.host != nil && v.host.chatMatrix() != nil {
		loader = v.host.chatMatrix().FocusReadMarker
	}
	postCx := v.rootScope(cx)
	if loader == nil || postCx == nil {
		return false
	}
	v.mu.Lock()
	if v.markerFocusPending && !explicit {
		v.mu.Unlock()
		return true
	}
	if v.roomGen != gen || (!explicit && (v.restored || v.motion != 0)) {
		v.mu.Unlock()
		return false
	}
	v.cancelJumpLocked()
	ctx, cancel := context.WithCancel(context.Background())
	v.markerFocusPending = true
	if explicit {
		v.unreadMarker = marker
	}
	v.jumpCancel = cancel
	seq := v.jumpSeq
	v.mu.Unlock()
	v.prof.Record(uiprof.ActorUI, "scroll.restore_marker_focus", string(rid), map[string]any{"marker": string(marker)})

	go func() {
		defer cancel()
		resolved, found := loader(ctx, rid, marker)
		postCx.Post(func() {
			v.mu.Lock()
			waiting := v.jumpSeq == seq && v.markerFocusPending && v.roomGen == gen
			if waiting {
				v.markerFocusPending = false
				v.unreadMarker = ""
				v.jumpCancel = nil
				v.restored = true
				v.pendingRestore = false
			}
			model := v.model
			v.mu.Unlock()
			if !waiting || model == nil {
				return
			}
			if !found {
				if explicit {
					v.landAtUnread(model, 0, false)
				} else {
					v.ScrollToIndexAt(0, 0, 0, false, false)
				}
				v.syncAwayFromBottom()
				if v.host != nil {
					v.host.showToast(locales.ChatUnreadLoadFailed(postCx))
				}
				return
			}
			model = v.withMarkerDivider(model, resolved)
			if explicit {
				v.landAtUnread(model, unreadRowAfter(model, marker, resolved), false)
				return
			}
			pin := dividerPinTarget(model, resolved)
			v.installModelWith(model, chatInstallOpts{initialPin: pin, setUserMoved: pin != nil})
			v.syncAwayFromBottom()
		})
	}()
	return true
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
	return &chatPinTarget{rowHint: idx, viewPos: 1.0}
}

func (v *chatView) loadAnchorContextAsync(cx *core.Scope, gen uint64, rid id.RoomID, anchorTarget id.EventID) {
	v.mu.Lock()
	already := v.anchorLoadingGen == gen
	if !already && v.roomGen == gen && !v.restored {
		v.anchorLoadingGen = gen
	}
	legacyLoader := v.loadMessageContextFn
	focusLoader := v.focusReadMarkerFn
	v.mu.Unlock()
	if already {
		return
	}
	if legacyLoader == nil {
		if focusLoader == nil && v.host != nil && v.host.chatMatrix() != nil {
			focusLoader = v.host.chatMatrix().FocusReadMarker
		}
		if focusLoader != nil {
			v.focusAnchorAsync(cx, gen, rid, anchorTarget, focusLoader)
			return
		}
	}
	if legacyLoader == nil {
		return
	}
	postCx := v.rootScope(cx)
	go func() {
		found := legacyLoader(context.Background(), rid, anchorTarget)
		if postCx == nil {
			return
		}
		postCx.Post(func() {
			v.finishAnchorRestore(postCx, gen, rid, found)
		})
	}()
}

func (v *chatView) focusAnchorAsync(cx *core.Scope, gen uint64, rid id.RoomID, anchorTarget id.EventID, loader func(context.Context, id.RoomID, id.EventID) (id.EventID, bool)) {
	postCx := v.rootScope(cx)
	if postCx == nil {
		return
	}
	var anchorOff core.Points
	if v.host != nil && v.host.chatStore() != nil {
		v.host.chatStore().WithRLock(func(st *state.Store) {
			anchorOff = core.Points(st.ReadPositions[rid].ScrollAnchorOffset)
		})
	}
	v.mu.Lock()
	if v.roomGen != gen || v.restored || v.motion != 0 {
		if v.anchorLoadingGen == gen {
			v.anchorLoadingGen = 0
		}
		v.mu.Unlock()
		return
	}
	v.cancelJumpLocked()
	ctx, cancel := context.WithCancel(context.Background())
	v.anchorFocusPending = true
	v.anchorFocusOffset = anchorOff
	v.jumpCancel = cancel
	seq := v.jumpSeq
	v.mu.Unlock()

	go func() {
		defer cancel()
		_, found := loader(ctx, rid, anchorTarget)
		postCx.Post(func() {
			v.mu.Lock()
			if v.anchorLoadingGen == gen {
				v.anchorLoadingGen = 0
			}
			waiting := v.jumpSeq == seq && v.anchorFocusPending && v.roomGen == gen
			if waiting {
				v.anchorFocusPending = false
				v.anchorFocusOffset = 0
				v.jumpCancel = nil
			}
			v.mu.Unlock()
			if !waiting {
				return
			}
			v.finishAnchorRestore(postCx, gen, rid, found)
		})
	}()
}

func (v *chatView) finishAnchorRestore(postCx *core.Scope, gen uint64, rid id.RoomID, found bool) {
	v.mu.Lock()
	if v.anchorLoadingGen == gen {
		v.anchorLoadingGen = 0
	}
	stillWaiting := v.roomGen == gen && !v.restored && v.motion == 0
	v.mu.Unlock()
	if !stillWaiting || v.host == nil || v.host.chatStore() == nil {
		return
	}

	var pos state.ReadPosition
	var hasPos bool
	var unread int
	var lastReadEvID id.EventID
	var latestLive *state.Message
	var src chatTimelineSource
	v.host.chatStore().WithRLock(func(st *state.Store) {
		pos, hasPos = st.ReadPositions[rid]
		unread, lastReadEvID = st.UnreadSummaryLocked(rid)
		src, _ = readRoomSourceLocked(st, rid)
		if tl := st.Timelines[rid]; len(tl) > 0 {
			latestLive = tl[len(tl)-1]
			src.FocusedSession = 0
			src.HasEndFooter = false
			src.snapshotLocked(st, tl)
		}
	})

	model := v.buildModel(src)
	anchorIdx := model.IndexByEventID(pos.ScrollAnchorID)
	lastReadIdx := model.IndexByEventID(lastReadEvID)
	if lastReadIdx < 0 && pos.EventID != "" {
		lastReadIdx = model.IndexByEventID(pos.EventID)
	}
	if !found || anchorIdx < 0 {
		pos.ScrollAnchorID, pos.ScrollAnchorOffset, anchorIdx = "", 0, -1
	}
	if model.Len() > 0 {
		v.mu.Lock()
		if v.roomGen != gen || v.restored || v.motion != 0 {
			v.mu.Unlock()
			return
		}
		v.lastStamp = stampFromSource(src)
		v.mu.Unlock()
		plan := v.planRestoreOrFocusMarker(postCx, rid, pos, hasPos, anchorIdx, unread, lastReadIdx, model, latestLive)
		v.commitRestorePlan(postCx, gen, rid, model, plan, true)
		return
	}
	plan := v.planRestoreOrFocusMarker(postCx, rid, pos, hasPos, anchorIdx, unread, lastReadIdx, model, latestLive)
	v.commitRestorePlan(postCx, gen, rid, model, plan, false)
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
	if v.roomID != rid || !v.restored || !v.isFollowBottomLocked() || v.motion != 0 {
		v.mu.Unlock()
		return
	}
	gen := v.roomGen
	v.mu.Unlock()
	v.applyUnreadAutoFollow(cx, gen, rid)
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
				if delta > 0 && targetEvent != "" && (v.mode == chatModeFreeScroll || v.mode == chatModeFollowBottom) {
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

// ReleaseReadingPosition lets a restored reading position scroll freely when
// the user raises the composer (keyboard or emoji panel).
func (v *chatView) ReleaseReadingPosition() {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.mode == chatModePinned {
		v.mode = chatModeFreeScroll
		v.belowPushed = 0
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
	v.mu.Unlock()
	v.finishUnreadLanding()
}

// OnScroll processes core.List scroll events for bottom-follow state, day pill,
// jump-back pruning, focused-to-live promotion, and read receipts.
func (v *chatView) OnScroll(cx *core.Scope, ev core.ScrollEvent) {
	if ev.Stale {
		return
	}
	v.mu.Lock()
	v.scrollY = ev.Offset.Y
	v.contentH = ev.ContentSize.Height
	if ev.Size.Height > 0 {
		v.viewportH = ev.Size.Height
	}
	v.hasPlatformScroll = true
	v.lastPinValid = false
	roomID := v.roomID
	focused := v.focusedSession != 0
	atBottom := v.contentH <= v.viewportH || v.contentH-v.viewportH-v.scrollY <= chatAtBottomThreshold
	isProgram := ev.Programmatic

	var tryReturnToLive bool
	var reachedBottom bool
	var focusedReadMsg *state.Message
	if v.restored {
		if focused {
			v.mode = chatModeFreeScroll
			if !isProgram {
				v.cancelJumpLocked()
			}
			if atBottom && roomID != "" {
				tryReturnToLive = true
			}
			if !isProgram && v.model != nil && v.model.Len() > 0 {
				if _, lastVis, ok := v.viewableRowRangeLocked(); ok && lastVis >= 0 && lastVis < v.model.Len() {
					focusedReadMsg = v.model.Rows[lastVis].ReadMsg
				}
			}
		} else if !atBottom {
			if !isProgram {
				v.mode = chatModeFreeScroll
				v.cancelJumpLocked()
			}
		} else if !isProgram {
			reachedBottom = !v.isFollowBottomLocked()
			v.mode = chatModeFollowBottom
			v.clearJumpBackLocked()
		}
		v.pruneJumpBackForViewportLocked()
	}
	var pillDay time.Time
	if v.restored && !isProgram && v.model.Len() > 0 && v.contentH > v.viewportH+chatAtBottomThreshold {
		if idx, _, _, ok := v.topPositionLocked(); ok && idx >= 0 && idx < v.model.Len() {
			if ts := chatRowTimestamp(v.model.Rows[idx]); !ts.IsZero() {
				pillDay = ts
			}
		}
	}
	var readMsg *state.Message
	if (reachedBottom || (v.restored && atBottom && !focused && v.isFollowBottomLocked() && !isProgram)) && v.model != nil && v.model.LatestReal != nil {
		readMsg = v.model.LatestReal
	}
	v.mu.Unlock()

	if !atBottom && v.motion != 0 {
		v.cancelJumpSlide()
	}
	v.syncAwayFromBottom()
	v.syncJumpLoading()
	v.syncJumpBackTop()
	if !pillDay.IsZero() && v.dayPill != nil {
		v.dayPill.Show(pillDay)
	}
	if tryReturnToLive && v.trySeamlessReturnToLive(roomID) {
		return
	}
	if focusedReadMsg != nil && roomID != "" && v.focusedContinuesReading(roomID) && v.isChatFocused(cx, roomID) {
		v.markRoomReadUpTo(roomID, focusedReadMsg, false)
	}
	if readMsg != nil && roomID != "" && v.isChatFocused(cx, roomID) {
		v.markRoomReadUpTo(roomID, readMsg, true)
	}
}

func (v *chatView) OnDragStart(roomID id.RoomID) {
	v.mu.Lock()
	v.motion |= motionDragging
	v.motionSeq++
	v.userMoved = true
	v.mu.Unlock()
	v.cancelJumpSlide()
	v.syncMotionHeld(true)
}

func (v *chatView) OnDragEnd(roomID id.RoomID, _ core.ScrollEvent) {
	v.mu.Lock()
	v.motion &^= motionDragging
	v.motionSeq++
	seq := v.motionSeq
	held := v.motion != 0
	postCx := v.bindCx
	v.mu.Unlock()
	if held {
		return
	}
	finish := func() {
		v.syncMotionHeld(false)
		v.scheduleSync()
	}
	if postCx == nil {
		finish()
		return
	}
	postCx.Post(func() {
		v.mu.Lock()
		stillIdle := v.motionSeq == seq && v.motion == 0
		v.mu.Unlock()
		if stillIdle {
			finish()
		}
	})
}

func (v *chatView) OnMomentumStart() {
	v.mu.Lock()
	v.motion |= motionMomentum
	v.motionSeq++
	v.mu.Unlock()
	v.syncMotionHeld(true)
}

func (v *chatView) OnMomentumEnd() {
	v.mu.Lock()
	v.motion &^= motionMomentum
	v.motionSeq++
	held := v.motion != 0
	v.mu.Unlock()
	v.syncMotionHeld(held)
	if !held {
		v.scheduleSync()
	}
}

func (v *chatView) OnScrollEnd() {
	v.mu.Lock()
	if v.motion&motionDragging != 0 {
		// An instant ScrollTo landed under the finger; OnDragEnd ends the drag.
		v.mu.Unlock()
		return
	}
	v.motion = 0
	v.motionSeq++
	roomID := v.roomID
	v.mu.Unlock()
	v.finishUnreadLanding()
	v.syncMotionHeld(false)
	v.scheduleSync()
	if roomID != "" {
		v.snapshotRoomAnchor(roomID, true)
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

func (v *chatView) PageScroll(cx *core.Scope, dir int) {
	if dir == 0 {
		return
	}
	animated := true
	if postCx := v.rootScope(cx); postCx != nil && postCx.Env().ReduceMotion() {
		animated = false
	}
	v.mu.Lock()
	v.restored = true
	v.userMoved = true
	v.cancelJumpLocked()
	vpH := v.viewportH
	if dir < 0 {
		v.mode = chatModeFreeScroll
	}
	target := v.scrollY + core.Points(dir)*vpH*chatPageFraction
	if target < 0 {
		target = 0
	}
	maxY := max(core.Points(0), v.contentH-vpH)
	if target > maxY {
		target = maxY
	}
	if dir > 0 && maxY-target <= chatAtBottomThreshold && v.focusedSession == 0 {
		v.mode = chatModeFollowBottom
	}
	v.mu.Unlock()
	v.cancelJumpSlide()
	if vpH <= 0 {
		return
	}
	if v.host != nil {
		v.host.clearMessageSelectionPress()
	}
	v.ref.ScrollTo(core.Point{Y: target}, animated)
}

func (v *chatView) NudgeScroll(deltaY core.Points) bool {
	if deltaY == 0 {
		return false
	}
	v.mu.Lock()
	if v.model.Len() == 0 || v.viewportH <= 0 {
		v.mu.Unlock()
		return false
	}
	v.restored = true
	v.userMoved = true
	v.mode = chatModeFreeScroll
	v.cancelJumpLocked()
	nextY := v.scrollY + deltaY
	if nextY < 0 {
		nextY = 0
	}
	if maxY := max(core.Points(0), v.contentH-v.viewportH); v.contentH > 0 && nextY > maxY {
		nextY = maxY
	}
	v.scrollY = nextY
	v.mu.Unlock()
	v.ref.ScrollBy(core.Point{Y: deltaY})
	return true
}

func (v *chatView) ScrollToIndexAt(rowIdx int, viewPos float32, viewOffset core.Points, animated, followOnSettle bool) {
	v.mu.Lock()
	if v.model == nil || v.model.Len() == 0 {
		v.mu.Unlock()
		return
	}
	rowIdx = max(0, min(rowIdx, v.model.Len()-1))
	v.restored = true
	v.motion &^= motionMomentum
	v.lastPinRow = rowIdx
	v.lastPinOffset = -viewOffset
	v.lastPinValid = true
	if followOnSettle && v.focusedSession == 0 {
		v.mode = chatModeFollowBottom
	} else {
		v.mode = chatModeFreeScroll
	}
	var ghostSnap chatGhostSnapshot
	nativeAnim := animated
	if animated {
		firstR, lastR, _, ok := v.viewableRowRangeWithOffsetLocked()
		farByRows := ok && (rowIdx < firstR-chatFarJumpGroupThreshold || rowIdx > lastR+chatFarJumpGroupThreshold)
		farByDist := false
		var estTargetY core.Points
		if v.viewportH > 0 && v.model.Len() > 0 {
			contentH := v.contentH
			if contentH == 0 {
				contentH = core.Points(v.model.Len()) * uiPt(56)
			}
			estTargetY = core.Points(float64(rowIdx)/float64(v.model.Len())) * contentH
			farByDist = math.Abs(float64(estTargetY-v.scrollY)) > float64(v.viewportH*chatMaxAnimatedScreens)
		}
		if farByRows || farByDist {
			dir := 1
			if (ok && rowIdx < firstR) || (farByDist && estTargetY < v.scrollY) {
				dir = -1
			}
			ghostSnap = v.captureJumpGhostLocked(dir)
			nativeAnim = false
		}
	}
	v.mu.Unlock()

	if v.dayPill != nil {
		v.dayPill.Hide()
	}
	if v.host != nil {
		v.host.clearMessageSelectionPress()
	}
	if !ghostSnap.Active {
		v.cancelJumpSlide()
	}
	v.ref.ScrollToIndexAt(rowIdx, viewPos, viewOffset, nativeAnim)
	if ghostSnap.Active {
		v.startJumpSlide(ghostSnap)
	}
	v.syncAwayFromBottom()
}

func (v *chatView) ScrollToEnd(animated, followOnSettle bool) {
	v.mu.Lock()
	if v.model == nil || v.model.Len() == 0 {
		v.mu.Unlock()
		return
	}
	v.restored = true
	v.motion &^= motionMomentum
	if followOnSettle && v.focusedSession == 0 {
		v.mode = chatModeFollowBottom
	} else {
		v.mode = chatModeFreeScroll
	}
	var ghostSnap chatGhostSnapshot
	nativeAnim := animated
	contentH := v.contentH
	if contentH == 0 {
		contentH = core.Points(v.model.Len()) * uiPt(64)
	}
	if animated && v.viewportH > 0 && contentH-v.viewportH-v.scrollY > v.viewportH*chatMaxAnimatedScreens {
		ghostSnap = v.captureJumpGhostLocked(1)
		nativeAnim = false
	}
	v.mu.Unlock()

	if v.dayPill != nil {
		v.dayPill.Hide()
	}
	if v.host != nil {
		v.host.clearMessageSelectionPress()
	}
	if !ghostSnap.Active {
		v.cancelJumpSlide()
	}
	v.ref.ScrollToEnd(nativeAnim)
	if ghostSnap.Active {
		v.startJumpSlide(ghostSnap)
	}
	v.syncAwayFromBottom()
}

func (v *chatView) trySeamlessReturnToLive(roomID id.RoomID) bool {
	if v.host == nil || v.host.chatStore() == nil {
		return false
	}
	_, topID, topOff, ok := v.TopPosition()
	if !ok || topID == "" {
		return false
	}
	switched, caughtUp := v.promoteFocusedToLive(roomID, topID)
	if !switched {
		// Synthetic scroll events in tests can advance scrollY without moving
		// core.List's ListPosition; fall back to the row estimated from scrollY.
		v.mu.Lock()
		var estID id.EventID
		if v.model != nil && v.model.Len() > 0 && v.contentH > 0 {
			est := int(float64(v.scrollY) / float64(v.contentH) * float64(v.model.Len()))
			est = max(0, min(est, v.model.Len()-1))
			estID = v.model.Rows[est].AnchorEventID
		}
		v.mu.Unlock()
		if estID != "" && estID != topID {
			topID, topOff = estID, 0
			switched, caughtUp = v.promoteFocusedToLive(roomID, topID)
		}
	}
	if !switched {
		return false
	}
	var liveSrc chatTimelineSource
	v.host.chatStore().WithRLock(func(st *state.Store) {
		liveSrc, _ = readRoomSourceLocked(st, roomID)
		liveSrc.snapshotLocked(st, st.Timelines[roomID])
	})

	liveModel := v.buildModel(liveSrc)
	liveTopIdx := liveModel.IndexByEventID(topID)
	if liveTopIdx < 0 {
		return false
	}

	v.mu.Lock()
	v.focusedSession = 0
	v.restored = true
	v.lastStamp = stampFromSource(liveModel.Source)
	if liveModel.LatestReal != nil {
		v.lastSeenTailID = liveModel.LatestReal.EventID
	}
	if caughtUp {
		v.mode = chatModeFollowBottom
		v.clearJumpBackLocked()
	} else {
		v.mode = chatModeFreeScroll
	}
	v.mu.Unlock()

	if caughtUp {
		v.installModelWith(liveModel, chatInstallOpts{
			initialPin: &chatPinTarget{end: true, followOnSettle: true},
		})
		if liveModel.LatestReal != nil && v.isChatFocused(v.rootScope(nil), roomID) {
			v.markRoomReadUpTo(roomID, liveModel.LatestReal, true)
		}
	} else {
		v.installModelWith(liveModel, chatInstallOpts{
			initialPin:   &chatPinTarget{rowHint: liveTopIdx, viewPos: 0, viewOffset: -topOff},
			setUserMoved: true,
		})
	}
	v.syncJumpBackTop()
	v.syncAwayFromBottom()
	v.host.chatStateChanged()
	return true
}

func (v *chatView) ScrollToBottomAndMarkRead(cx *core.Scope, roomID id.RoomID, animated bool) {
	if roomID == "" {
		return
	}
	var exitedFocused bool
	var liveSrc chatTimelineSource
	var latest *state.Message
	if v.host != nil && v.host.chatStore() != nil {
		exitedFocused = v.clearFocusedTimeline(roomID)
		v.host.chatStore().WithRLock(func(st *state.Store) {
			if tl := st.Timelines[roomID]; len(tl) > 0 {
				latest = tl[len(tl)-1]
				if exitedFocused {
					liveSrc, _ = readRoomSourceLocked(st, roomID)
					liveSrc.snapshotLocked(st, tl)
				}
			}
		})
	}

	v.mu.Lock()
	v.focusedSession = 0
	v.restored = true
	v.cancelJumpLocked()
	v.clearJumpBackLocked()
	if latest != nil {
		v.lastSeenTailID = latest.EventID
	}
	v.mu.Unlock()
	v.syncJumpBackTop()
	if v.unreadJumpedSig != nil {
		v.unreadJumpedSig.Set(false)
	}

	if postCx := v.rootScope(cx); postCx != nil && postCx.Env().ReduceMotion() {
		animated = false
	}

	if exitedFocused {
		liveModel := v.buildModel(liveSrc)
		var ghostSnap chatGhostSnapshot
		v.mu.Lock()
		if animated && liveModel.Len() > 0 {
			ghostSnap = v.captureJumpGhostLocked(1)
		}
		v.lastStamp = stampFromSource(liveSrc)
		v.mu.Unlock()
		if !ghostSnap.Active {
			v.cancelJumpSlide()
		}
		v.installModelWith(liveModel, chatInstallOpts{
			initialPin: &chatPinTarget{end: true, followOnSettle: true},
		})
		if ghostSnap.Active {
			v.startJumpSlide(ghostSnap)
		}
		v.host.chatStateChanged()
	} else {
		v.ScrollToEnd(animated, true)
	}

	if latest != nil {
		v.markRoomReadUpTo(roomID, latest, true)
	}
}

func (v *chatView) HasJumpedToUnread() bool {
	return v.unreadJumpedSig != nil && v.unreadJumpedSig.Get()
}

// JumpToFirstUnread uses the current read position even if the divider was
// frozen when the room opened and the user has since read past it.
func (v *chatView) JumpToFirstUnread(cx *core.Scope, rid id.RoomID, animated bool) {
	v.mu.Lock()
	model, gen, divider := v.model, v.roomGen, v.divider
	v.mu.Unlock()
	if model.Len() == 0 || model.Source.RoomID != rid {
		return
	}
	var count, last int
	var pos state.ReadPosition
	var self id.UserID
	var reachedStart bool
	v.host.chatStore().WithRLock(func(st *state.Store) {
		count, last = st.UnreadCountAfterReadLocked(rid)
		pos, self = st.ReadPositions[rid], st.Account.UserID
		if ft := st.FocusedTimelines[rid]; ft != nil {
			reachedStart = ft.HistoryStart == state.HistoryReached
		}
	})
	if count == 0 {
		v.ScrollToBottomAndMarkRead(cx, rid, animated)
		return
	}
	focused := model.Source.FocusedSession != 0
	if last < 0 && focused {
		raw := model.Source.Raw
		idx := state.MessageIndexInSlice(raw, pos.EventID)
		if idx < 0 && !pos.Timestamp.IsZero() {
			for i, m := range raw {
				if m != nil && !m.IsPending && !m.Timestamp.After(pos.Timestamp) {
					idx = i
				}
			}
		}
		if idx >= 0 || (reachedStart && !pos.Timestamp.IsZero()) {
			for i := idx + 1; i < len(raw); i++ {
				if self != "" && raw[i] != nil && raw[i].Sender == self {
					idx = i
				}
			}
			v.landAtUnread(model, firstUnreadRow(model, idx+1), animated)
			return
		}
	}
	if last < 0 {
		marker := pos.EventID
		if marker == "" {
			marker = divider.AfterID
		}
		if marker != "" && v.focusReadMarkerAsync(cx, gen, rid, marker, true) {
			return
		}
	}
	if focused {
		v.clearFocusedTimeline(rid)
		var src chatTimelineSource
		v.host.chatStore().WithRLock(func(st *state.Store) {
			src, _ = readRoomSourceLocked(st, rid)
			src.snapshotLocked(st, st.Timelines[rid])
		})
		model = v.buildModel(src)
	}
	v.landAtUnread(model, firstUnreadRow(model, last+1), animated && !focused)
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
	v.lastStamp = stampFromSource(model.Source)
	pin := &chatPinTarget{rowHint: row}
	v.unreadLanding = pin
	same := model == v.model
	v.mu.Unlock()
	if same {
		v.ScrollToIndexAt(row, 0, 0, animated && (v.bindCx == nil || !v.bindCx.Env().ReduceMotion()), false)
		v.finishUnreadLanding()
	} else {
		v.installModelWith(model, chatInstallOpts{initialPin: pin, setUserMoved: true})
	}
}

// Only the rows visible at the destination count, never intermediate frames
// of an animated jump or an estimated range of unmeasured rows.
func (v *chatView) finishUnreadLanding() {
	v.mu.Lock()
	first, last := v.viewableFirst, v.viewableLast
	atEnd := last == v.model.Len()-1
	if v.unreadLanding == nil || first < 0 || last >= v.model.Len() ||
		first > v.unreadLanding.rowHint || (first < v.unreadLanding.rowHint && !atEnd) {
		v.mu.Unlock()
		return
	}
	v.unreadLanding = nil
	rid := v.roomID
	bottom := v.focusedSession == 0 && atEnd
	var msg *state.Message
	if bottom {
		v.mode = chatModeFollowBottom
		v.clearJumpBackLocked()
		msg = v.model.LatestReal
	} else {
		for i := last; i >= first && msg == nil; i-- {
			msg = v.model.Rows[i].ReadMsg
		}
	}
	v.mu.Unlock()
	if v.unreadJumpedSig != nil {
		v.unreadJumpedSig.Set(!bottom)
	}
	v.syncAwayFromBottom()
	v.syncJumpBackTop()
	v.markRoomReadUpTo(rid, msg, bottom)
}

func (v *chatView) focusedContinuesReading(roomID id.RoomID) bool {
	if v.host == nil || v.host.chatStore() == nil {
		return false
	}
	var readID id.EventID
	v.host.chatStore().WithRLock(func(st *state.Store) {
		readID = st.ReadPositions[roomID].EventID
	})
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.model != nil && (v.model.UnreadDividerRow >= 0 || v.model.IndexByEventID(readID) >= 0)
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

func (v *chatView) clearFocusedTimeline(roomID id.RoomID) bool {
	if v.host == nil || v.host.chatLocalMatrix() == nil {
		return false
	}
	return v.host.chatLocalMatrix().ClearFocusedTimeline(roomID)
}

func (v *chatView) promoteFocusedToLive(roomID id.RoomID, topID id.EventID) (switched, caughtUp bool) {
	if v.host == nil || roomID == "" || topID == "" {
		return false, false
	}
	if svc := v.host.chatLocalMatrix(); svc != nil {
		return svc.PromoteFocusedToLive(roomID, topID)
	}
	return false, false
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
		if v.contentH > 0 && v.viewportH > 0 && v.scrollY > 0 {
			estLast := int(float64(v.scrollY+v.viewportH) / float64(v.contentH) * float64(n))
			estLast = max(0, min(estLast, n-1))
			if estLast > last {
				last = estLast
			}
		}
		return first, last, topOffset, true
	}
	if v.viewableFirst >= 0 && v.viewableLast >= v.viewableFirst && v.viewableLast < n {
		return v.viewableFirst, v.viewableLast, 0, true
	}
	if v.lastPinValid && v.lastPinRow >= 0 && v.lastPinRow < n {
		return v.lastPinRow, min(n-1, v.lastPinRow+16), v.lastPinOffset, true
	}
	if v.hasPlatformScroll {
		estFirst := 0
		if v.contentH > 0 && v.scrollY > 0 {
			estFirst = max(0, min(int(float64(v.scrollY)/float64(v.contentH)*float64(n)), n-1))
		}
		return estFirst, min(n-1, estFirst+16), 0, true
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
	contentH = v.contentH
	if contentH == 0 && v.model.Len() > 0 {
		contentH = core.Points(v.model.Len()) * uiPt(64)
	}
	return v.scrollY, contentH, v.viewportH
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
	reqCtx, cancel := context.WithCancel(context.Background())
	a.chatView.mu.Lock()
	a.chatView.cancelJumpLocked()
	seq := a.chatView.jumpSeq
	a.chatView.jumpCancel = cancel
	a.chatView.jumpLoading = source
	a.chatView.mu.Unlock()
	a.chatView.syncJumpLoading()

	go func() {
		defer cancel()
		root, err := svc.ThreadRootOf(reqCtx, roomID, eventID)
		post := func() {
			a.chatView.mu.Lock()
			stillCurrent := a.chatView.jumpSeq == seq
			if stillCurrent {
				a.chatView.jumpCancel = nil
				a.chatView.jumpLoading = jumpSourceNone
			}
			a.chatView.mu.Unlock()
			a.chatView.syncJumpLoading()
			if !stillCurrent || a.matrix != svc {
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
		if cx == nil {
			post()
			return
		}
		cx.Post(post)
	}()
}

// SnapshotActiveAnchor captures the active room's viewport anchor before
// matrix.Service.Stop flushes queued read positions to SQLite.
func (a *App) SnapshotActiveAnchor() {
	a.chatView.SnapshotActiveAnchor()
}
