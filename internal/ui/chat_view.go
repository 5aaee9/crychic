// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

// Scroll stability invariants for chatView:
//
//  1. Bottom-follow ("managed"): when resting within chatAtBottomThreshold of
//     the live bottom (not in focused history), own messages and focused
//     incoming messages (< chatAutoFollowMaxUnread) animate to the new bottom,
//     and layout/scale changes keep the bottom pinned.
//  2. Anchored reading ("free"): everywhere else, the topmost visible message's
//     upper border (TopAnchor) stays fixed across prepends, appends, edits,
//     reactions, previews, translations, and resizes; growth above it pushes
//     content upward, and growth at or below it pushes content downward.
//     Views stacked under the timeline (composer, banners) are
//     the exception: when they grow or shrink, they push the content up or
//     let it back down, so what sat above them stays in view.
//  3. User motion wins: while dragging or coasting in momentum (motion != 0),
//     never issue programmatic ScrollTo, and defer store splices and async row
//     expansions (translations, link previews) until motion settles, then flush
//     in one anchored batch.
//  4. Scrollbar stability: while user motion is active, freeze totalHSig so row
//     measurements along the drag/glide path never slip the thumb. Background
//     pagination (OnLoadMoreAtStart) still starts immediately, and its splice +
//     totalHSig unfreeze apply once motion settles.
//  5. Persistence across room switches, focus changes, and restarts: anchored
//     rooms restore their exact saved (ScrollAnchorID, ScrollAnchorOffset);
//     managed rooms advance to the bottom when < chatAutoFollowMaxUnread new
//     messages arrived, and otherwise hold at the original bottom position
//     (last-read message / unread divider pinned at viewPos 1.0).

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
	// chatEmptyTopLoadKey dedups the older-history request of a window that
	// renders no rows yet, such as a page holding only thread replies.
	chatEmptyTopLoadKey = "empty-top-load"
	// chatRoomHeightCacheLimit caps how many rooms keep their measured row
	// heights across room switches so re-entering a recent room lands on the
	// exact pixel on frame 1.
	chatRoomHeightCacheLimit = 24
)

type chatRoomHeightCache struct {
	key     layoutCacheKey
	heights map[string]core.Points
}

// chatScrollMode is the single mutually exclusive scroll state of a chatView.
type chatScrollMode uint8

const (
	// chatModeFreeScroll is user-controlled reading (or focused history mode,
	// or an active pointer drag). AnchorContent + ItemScrollBy keeps the top
	// visible row pinned across prepends and row measurements.
	chatModeFreeScroll chatScrollMode = iota
	// chatModeFollowBottom rests at the live timeline bottom and auto-follows
	// incoming messages, resizes, and row height changes. Valid only when
	// focusedSession == 0 and motion == 0.
	chatModeFollowBottom
	// chatModePinned holds an instant programmatic scroll target across
	// timeline splices and row height changes until the user takes over.
	chatModePinned
	// chatModeAnimatingJump tracks a smooth programmatic jump (<= 2 viewports)
	// without unmounting the current window or flashing the bottom pill.
	chatModeAnimatingJump
	// chatModePageScroll tracks an in-flight Page Up / Page Down animation so
	// repeated key presses step from the in-flight target instead of mid-flight.
	chatModePageScroll
)

// chatMotionMask tracks active user scroll motion (drag and/or momentum).
type chatMotionMask uint8

const (
	motionDragging chatMotionMask = 1 << iota
	motionMomentum
)

// chatPinTarget describes the destination of chatModePinned or chatModeAnimatingJump.
type chatPinTarget struct {
	end            bool
	key            string
	rowHint        int
	viewPos        float32
	viewOffset     core.Points
	followOnSettle bool
}

type chatAnimState struct {
	started bool
	fromY   core.Points
	targetY core.Points
	lastY   core.Points
}

func (a *chatAnimState) shift(delta core.Points) {
	if delta == 0 {
		return
	}
	a.fromY += delta
	a.targetY += delta
	a.lastY += delta
}

func (a *chatAnimState) acceptOffset(y core.Points) bool {
	const tol = core.Points(2)
	if !a.started {
		if a.targetY > a.fromY {
			if y > a.targetY+uiPt(tol) {
				return false
			}
			a.fromY = min(a.fromY, y)
		} else {
			if y < a.targetY-uiPt(tol) {
				return false
			}
			a.fromY = max(a.fromY, y)
		}
		a.started = true
		a.lastY = y
		return true
	}
	if a.targetY > a.fromY {
		if y < a.lastY-uiPt(tol) || y > a.targetY+uiPt(tol) {
			return false
		}
	} else {
		if y > a.lastY+uiPt(tol) || y < a.targetY-uiPt(tol) {
			return false
		}
	}
	a.lastY = y
	return true
}

type chatPageState struct {
	fromY core.Points
	toY   core.Points
}

// chatSourceStamp identifies the store state last compiled into chatView.model
// so unrelated App.rev updates skip model reconstruction in O(1).
type chatSourceStamp struct {
	ignoredMode    config.IgnoredMessageMode
	hideJoinLeaves bool
	valid          bool
	roomID         id.RoomID
	focusedSession uint64
	rev            uint64
	rawLen         int
	hasMoreOlder   bool
	hasEndFooter   bool
	threadsRev     uint64
}

func stampFromSource(src chatTimelineSource) chatSourceStamp {
	return chatSourceStamp{
		valid:          true,
		ignoredMode:    src.IgnoredMode,
		hideJoinLeaves: src.HideJoinLeaves,
		roomID:         src.RoomID,
		focusedSession: src.FocusedSession,
		rev:            src.Rev,
		rawLen:         len(src.Raw),
		hasMoreOlder:   src.HasMoreOlder,
		hasEndFooter:   src.HasEndFooter,
	}
}

// chatGroupSlot holds the per-group reactive signals for one mounted group box.
type chatGroupSlot struct {
	rowKeysSig *core.Signal[[]string]
	headSig    *core.Signal[chatHeadSnapshot]
	active     bool
	mounts     int
}

// chatRowSlot holds the per-row reactive snapshot signal for one mounted row.
type chatRowSlot struct {
	viewportW *core.Signal[core.Points]
	sig       *core.Signal[chatRowSnapshot]
	active    bool
	mounts    int
	// inThread marks rows of the thread view, whose actions use its composer.
	inThread bool
}

// chatView is the single authoritative controller for the chat timeline: it
// owns the compiled display projection, Fenwick layout engine, explicit scroll
// state machine, fine-grained mounted-window signals, and read-position saving.
type chatView struct {
	host chatHost
	ref  core.Ref
	// boxRef is the timeline's box and columnRef the column that stacks it
	// with the composer, so OnLayout can tell how tall the views under the
	// timeline are.
	boxRef    core.Ref
	columnRef core.Ref
	prof      *chatTraceMonitor

	mu sync.Mutex

	layout    *chatLayout
	model     *chatTimelineModel
	lastStamp chatSourceStamp
	// rowSnaps memoizes publishWindow's row snapshots for snapModel. Store
	// edits that rows must show bump TimelineRev, which installs a new model,
	// so scrolling and measuring within one model never re-clone a row.
	snapModel *chatTimelineModel
	rowSnaps  map[string]chatRowSnapshot
	pubValid  bool
	pubModel  *chatTimelineModel
	pubFirst  int
	pubLast   int
	pubCx     *core.Scope

	roomID           id.RoomID
	focusedSession   uint64
	roomGen          uint64
	restored         bool
	motion           chatMotionMask
	motionSeq        uint64
	userMoved        bool
	viewportReady    bool
	belowH           core.Points
	belowPushed      core.Points
	belowKnown       bool
	pendingRestore   bool
	lastSeenTailID   id.EventID
	anchorLoadingGen uint64
	jumpSeq          uint64
	jumpCancel       context.CancelFunc
	jumpLoading      chatJumpSource

	// divider is the unread divider frozen when the user entered dividerRoom.
	divider     chatUnreadDivider
	dividerRoom id.RoomID
	// markerFocusPending holds while the divider's surrounding history loads
	// outside the live window; the focused timeline that arrives scrolls to
	// the divider instead of highlighting a jump target.
	markerFocusPending bool
	// anchorFocusPending holds while an out-of-window saved scroll anchor
	// loads via /context; the focused timeline pins at (viewPos: 0, -anchorFocusOffset).
	anchorFocusPending bool
	anchorFocusOffset  core.Points

	scrollY core.Points
	mode    chatScrollMode
	pin     chatPinTarget
	anim    chatAnimState
	page    chatPageState

	expectedY             core.Points
	hasExpectedY          bool
	programScrollExpected bool
	lastPlatformY         core.Points
	hasPlatformScroll     bool
	targetTopSpacer       core.Points
	syncSeq               uint64
	needsSync             bool
	rowFlushPending       bool
	rowFlushWantScroll    bool
	rowFlushWantRetarget  bool

	lastLoadStartKey string
	onLoadMoreAtTop  func(id.RoomID)
	lastLoadEndKey   string
	onLoadMoreAtEnd  func(id.RoomID)

	jumpBack []chatJumpBackEntry

	roomHeights     map[id.RoomID]chatRoomHeightCache
	roomHeightOrder []id.RoomID

	// Optional hooks used in tests to simulate async history loads without Matrix.
	loadMessageContextFn func(ctx context.Context, roomID id.RoomID, target id.EventID) bool
	focusReadMarkerFn    func(ctx context.Context, roomID id.RoomID, marker id.EventID) (id.EventID, bool)
	focusMessageFn       func(ctx context.Context, roomID id.RoomID, target id.EventID) (id.EventID, error)

	// Reactive signals owned and mutated exclusively on the UI thread.
	bindCx            *core.Scope
	postFn            func(func())
	topSpacerSig      *core.Signal[core.Points]
	totalHSig         *core.Signal[core.Points]
	viewportWidth     *core.Signal[core.Points]
	groupsSig         *core.Signal[[]chatGroupItem]
	emptySig          *core.Signal[bool]
	hasMoreOlderSig   *core.Signal[bool]
	hasEndFooterSig   *core.Signal[bool]
	focusedSig        *core.Signal[bool]
	awayFromBottomSig *core.Signal[bool]
	restoredSig       *core.Signal[bool]
	jumpBackTopSig    *core.Signal[chatJumpBackTop]
	jumpLoadingSig    *core.Signal[chatJumpSource]
	// motionHeldSig is true while a pointer drag or scroll momentum is active.
	// Store splices and async row expansions (translations, link previews) wait
	// until motion settles so nothing fights drag or momentum velocity.
	motionHeldSig *core.Signal[bool]
	dayPill       *chatDayPill
	jumpSlide     *chatJumpSlide
	groupSlots    map[string]*chatGroupSlot
	rowSlots      map[string]*chatRowSlot
}

func newChatView(host chatHost) *chatView {
	layout := newChatLayout()
	if host != nil {
		layout.peekLinkPreview = func(url string) bool {
			svc := host.chatMatrix()
			return svc != nil && svc.PeekURLPreview(url) != nil
		}
	}
	return &chatView{
		host:       host,
		layout:     layout,
		groupSlots: make(map[string]*chatGroupSlot),
		rowSlots:   make(map[string]*chatRowSlot),
	}
}

// ResetForAccountSwitch clears room-indexed timeline caches and pending jumps
// so switching accounts never matches a previous account's room stamp or slots.
func (v *chatView) ResetForAccountSwitch() {
	if v == nil {
		return
	}
	v.mu.Lock()
	cancel := v.jumpCancel
	v.jumpCancel = nil
	v.jumpSeq++
	v.roomGen++
	v.anchorLoadingGen++
	v.model = nil
	v.snapModel = nil
	v.rowSnaps = nil
	v.pubValid = false
	v.pubModel = nil
	v.pubFirst, v.pubLast = -1, -1
	v.pubCx = nil
	v.lastStamp = chatSourceStamp{}
	v.roomID = ""
	v.focusedSession = 0
	v.restored = false
	v.motion = 0
	v.userMoved = false
	v.viewportReady = false
	v.pendingRestore = false
	v.lastSeenTailID = ""
	v.divider = chatUnreadDivider{}
	v.dividerRoom = ""
	v.markerFocusPending = false
	v.anchorFocusPending = false
	v.anchorFocusOffset = 0
	v.scrollY = 0
	v.mode = chatModeFreeScroll
	v.belowPushed = 0
	v.pin = chatPinTarget{}
	v.anim = chatAnimState{}
	v.page = chatPageState{}
	v.expectedY = 0
	v.hasExpectedY = false
	v.programScrollExpected = false
	v.lastPlatformY = 0
	v.hasPlatformScroll = false
	v.targetTopSpacer = 0
	v.needsSync = false
	v.rowFlushPending = false
	v.rowFlushWantScroll = false
	v.rowFlushWantRetarget = false
	v.lastLoadStartKey = ""
	v.lastLoadEndKey = ""
	v.jumpBack = nil
	v.roomHeights = nil
	v.roomHeightOrder = nil
	v.groupSlots = make(map[string]*chatGroupSlot)
	v.rowSlots = make(map[string]*chatRowSlot)
	v.mu.Unlock()
	v.cancelJumpSlide()
	v.syncJumpLoading()
	v.syncMotionHeld(false)
	if cancel != nil {
		cancel()
	}
}

// BindSignals attaches chatView's reactive signals to the chat pane scope.
func (v *chatView) BindSignals(cx *core.Scope) {
	v.mu.Lock()
	v.bindCx = cx
	v.postFn = cx.Post
	v.topSpacerSig = core.NewSignal(cx, core.Points(0))
	v.totalHSig = core.NewSignal(cx, core.Points(0))
	v.viewportWidth = core.NewSignal(cx, v.layout.viewportW)
	v.groupsSig = core.NewSignalFunc(cx, []chatGroupItem(nil), slices.Equal[[]chatGroupItem])
	v.emptySig = core.NewSignal(cx, true)
	v.hasMoreOlderSig = core.NewSignal(cx, false)
	v.hasEndFooterSig = core.NewSignal(cx, false)
	v.focusedSig = core.NewSignal(cx, false)
	v.awayFromBottomSig = core.NewSignal(cx, false)
	v.restoredSig = core.NewSignal(cx, true)
	v.jumpBackTopSig = core.NewSignal(cx, chatJumpBackTop{})
	v.jumpLoadingSig = core.NewSignal(cx, jumpSourceNone)
	v.motionHeldSig = core.NewSignal(cx, false)
	v.dayPill = newChatDayPill(cx)
	v.jumpSlide = newChatJumpSlide(cx)
	v.groupSlots = make(map[string]*chatGroupSlot)
	v.rowSlots = make(map[string]*chatRowSlot)
	v.pubValid = false
	v.pubModel = nil
	v.pubFirst, v.pubLast = -1, -1
	v.pubCx = nil
	v.mu.Unlock()
	v.publishWindow()
}

// BindGroupSlot acquires the mounted group's reactive signals and releases
// them automatically when groupCx is disposed by core.Each.
func (v *chatView) BindGroupSlot(groupCx *core.Scope, key string) *chatGroupSlot {
	slot := v.groupSlots[key]
	if slot == nil {
		slot = &chatGroupSlot{
			rowKeysSig: core.NewSignalFunc(groupCx, []string(nil), slices.Equal[[]string]),
			headSig:    core.NewSignal(groupCx, chatHeadSnapshot{}),
		}
		v.groupSlots[key] = slot
	}
	slot.mounts++
	groupCx.Cleanup(func() {
		slot.mounts--
		if !slot.active && slot.mounts <= 0 && v.groupSlots[key] == slot {
			delete(v.groupSlots, key)
		}
	})
	return slot
}

// BindRowSlot acquires the mounted row's reactive snapshot signal and releases
// it automatically when rowCx is disposed by core.Each.
func (v *chatView) BindRowSlot(rowCx *core.Scope, key string) *chatRowSlot {
	slot := v.rowSlots[key]
	if slot == nil {
		slot = &chatRowSlot{
			sig: core.NewSignalFunc(rowCx, chatRowSnapshot{Key: key}, chatRowSnapshotEqual),
		}
		v.rowSlots[key] = slot
	}
	slot.viewportW = v.viewportWidth
	slot.mounts++
	rowCx.Cleanup(func() {
		slot.mounts--
		if !slot.active && slot.mounts <= 0 && v.rowSlots[key] == slot {
			delete(v.rowSlots, key)
		}
	})
	return slot
}

func (v *chatView) IsEmpty() bool {
	if v.emptySig == nil {
		return true
	}
	return v.emptySig.Get()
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

func (v *chatView) IsAwayFromBottom() bool {
	if v.awayFromBottomSig == nil {
		return false
	}
	return v.awayFromBottomSig.Get()
}

// IsRestoredSig reports reactively whether the active room has finished its
// initial scroll restore (or has no messages to restore). Used to avoid
// flashing wrong messages at Y=0 while an async restore loads.
func (v *chatView) IsRestoredSig() bool {
	if v == nil || v.restoredSig == nil {
		return true
	}
	return v.restoredSig.Get()
}

func (v *chatView) SetOnLoadMoreAtStart(fn func(id.RoomID)) {
	v.mu.Lock()
	v.onLoadMoreAtTop = fn
	v.mu.Unlock()
}

func (v *chatView) RearmLoadMoreAtStart(roomID id.RoomID) {
	v.mu.Lock()
	if v.roomID == roomID {
		v.lastLoadStartKey = ""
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
		if cx := v.host.chatRootScope(); cx != nil {
			return cx
		}
	}
	return fallback
}

func (v *chatView) isChatFocused(cx *core.Scope, roomID id.RoomID) bool {
	if v.host == nil || roomID == "" || v.host.chatSelectedRoomSignal() == nil || v.host.chatSelectedRoomSignal().Get() != roomID || v.host.chatInviteOpen() {
		return false
	}
	if v.host.isSinglePane() && v.host.chatActivePaneSignal() != nil && v.host.chatActivePaneSignal().Get() != paneChat {
		return false
	}
	if cx != nil {
		env := cx.Env()
		if env.Lifecycle() != core.LifecycleActive || env.Minimized() {
			return false
		}
	}
	return true
}

// IsMotionHeld reports whether user drag or scroll momentum is currently
// active. Callers inside reactive effects read this to defer store splices and
// async height expansions until motion settles.
func (v *chatView) IsMotionHeld() bool {
	if v == nil || v.motionHeldSig == nil {
		return false
	}
	return v.motionHeldSig.Get()
}

func (v *chatView) isMotionActiveLocked() bool {
	return v.motion != 0
}

func (v *chatView) captureAnchorLocked(keepBottom bool) (key string, screenY core.Points, ok bool) {
	if (v.mode != chatModePinned && !keepBottom) || v.mode == chatModeAnimatingJump {
		return v.layout.TopAnchor(v.scrollY)
	}
	return "", 0, false
}

func (v *chatView) isFollowBottomLocked() bool {
	if v.focusedSession != 0 || v.isMotionActiveLocked() {
		return false
	}
	switch v.mode {
	case chatModeFollowBottom:
		return true
	case chatModePinned, chatModeAnimatingJump:
		return v.pin.followOnSettle
	default:
		return false
	}
}

func (v *chatView) computeAwayFromBottomLocked() bool {
	if v.focusedSession != 0 {
		return true
	}
	if !v.restored || v.isFollowBottomLocked() {
		return false
	}
	maxY := v.layout.MaxScrollY()
	dist := max(core.Points(0), maxY-v.scrollY)
	return maxY > uiPt(chatAwayFromBottomThreshold) && dist > uiPt(chatAwayFromBottomThreshold)
}

func (v *chatView) syncAwayFromBottom() {
	v.mu.Lock()
	cx := v.bindCx
	awaySig := v.awayFromBottomSig
	focusedSig := v.focusedSig
	away := v.computeAwayFromBottomLocked()
	focused := v.focusedSession != 0
	v.mu.Unlock()
	if cx == nil {
		return
	}
	cx.Untrack(func() {
		cx.Batch(func() {
			if focusedSig != nil && focusedSig.GetUntracked() != focused {
				focusedSig.Set(focused)
			}
			if awaySig != nil && awaySig.GetUntracked() != away {
				awaySig.Set(away)
			}
		})
	})
}

func (v *chatView) cancelJumpLocked() {
	v.jumpSeq++
	v.jumpLoading = jumpSourceNone
	v.markerFocusPending = false
	v.anchorFocusPending = false
	v.anchorFocusOffset = 0
	if v.jumpCancel != nil {
		v.jumpCancel()
		v.jumpCancel = nil
	}
}

func (v *chatView) saveRoomHeightsLocked() {
	if v.roomID == "" || v.focusedSession != 0 {
		return
	}
	key, heights := v.layout.ExportHeights()
	if len(heights) == 0 {
		return
	}
	if v.roomHeights == nil {
		v.roomHeights = make(map[id.RoomID]chatRoomHeightCache)
	}
	v.roomHeights[v.roomID] = chatRoomHeightCache{key: key, heights: heights}
	if idx := slices.Index(v.roomHeightOrder, v.roomID); idx >= 0 {
		v.roomHeightOrder = append(v.roomHeightOrder[:idx], v.roomHeightOrder[idx+1:]...)
	}
	v.roomHeightOrder = append(v.roomHeightOrder, v.roomID)
	for len(v.roomHeightOrder) > chatRoomHeightCacheLimit {
		evict := v.roomHeightOrder[0]
		v.roomHeightOrder = v.roomHeightOrder[1:]
		delete(v.roomHeights, evict)
	}
}

func (v *chatView) restoreRoomHeightsLocked(rid id.RoomID) {
	if rid == "" || v.focusedSession != 0 || len(v.roomHeights) == 0 {
		return
	}
	if cached, ok := v.roomHeights[rid]; ok {
		v.layout.ImportHeights(cached.key, cached.heights)
	}
}

func (v *chatView) resetRoomStateLocked(nextRoomID id.RoomID) {
	v.saveRoomHeightsLocked()
	v.roomGen++
	v.roomID = nextRoomID
	v.focusedSession = 0
	v.restored = false
	v.motion = 0
	v.motionSeq++
	v.userMoved = false
	v.pendingRestore = false
	v.lastSeenTailID = ""
	v.anchorLoadingGen = 0
	v.cancelJumpLocked()
	v.clearJumpBackLocked()

	v.layout.Reset()
	v.restoreRoomHeightsLocked(nextRoomID)
	v.model = nil
	v.pubValid = false
	v.pubModel = nil
	v.pubFirst, v.pubLast = -1, -1
	v.lastStamp = chatSourceStamp{}
	v.mode = chatModeFreeScroll
	v.belowPushed = 0
	v.pin = chatPinTarget{}
	v.anim = chatAnimState{}
	v.page = chatPageState{}
	v.scrollY, v.expectedY, v.lastPlatformY, v.targetTopSpacer = 0, 0, 0, 0
	v.hasExpectedY, v.programScrollExpected, v.hasPlatformScroll, v.needsSync = false, false, false, false
	v.rowFlushPending, v.rowFlushWantScroll, v.rowFlushWantRetarget = false, false, false
	v.lastLoadStartKey, v.lastLoadEndKey = "", ""
	v.syncSeq++
}

func (v *chatView) setExpectedYLocked(y core.Points) {
	v.expectedY = y
	v.hasExpectedY = true
}

func (v *chatView) shouldAnimateLocked(target core.Points, animated bool) bool {
	if !animated || v.layout.viewportH <= 0 || !v.hasPlatformScroll {
		return false
	}
	dist := core.Points(math.Abs(float64(target - v.scrollY)))
	return dist > 1 && dist <= v.layout.viewportH*chatMaxAnimatedScreens
}

func (v *chatView) targetForPinLocked() (core.Points, bool) {
	if (v.mode != chatModePinned && v.mode != chatModeAnimatingJump) || v.model.Len() == 0 {
		return 0, false
	}
	if v.pin.end {
		return v.layout.MaxScrollY(), true
	}
	idx := v.pin.rowHint
	if v.pin.key != "" {
		if resolved := v.model.IndexByKey(v.pin.key); resolved >= 0 {
			idx, v.pin.rowHint = resolved, resolved
		}
	}
	idx = max(0, min(idx, v.model.Len()-1))
	free := v.layout.viewportH - v.layout.RowHeight(idx)
	return v.layout.ClampY(v.layout.OffsetAt(idx) - core.Points(v.pin.viewPos)*free - v.pin.viewOffset), true
}

// settlePinLocked hands a pin that follows the bottom over to
// chatModeFollowBottom. Other pins hold, so rows that change height after
// measuring, such as a link preview loading, cannot move the target.
func (v *chatView) settlePinLocked() {
	if v.mode != chatModePinned || !v.pin.followOnSettle || v.focusedSession != 0 || v.motion != 0 {
		return
	}
	v.mode = chatModeFollowBottom
	v.belowPushed = 0
	v.pin = chatPinTarget{}
	v.anim = chatAnimState{}
}

// ReleaseReadingPosition lets a restored reading position scroll freely, so
// the composer pushes it up like any other place in the history. The pin would
// hold its top row still instead, and the keyboard cover the rows at the
// bottom. Call it as the user raises the composer: a draft that grows the
// composer while its room opens must not move the position.
func (v *chatView) ReleaseReadingPosition() {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.mode != chatModePinned || v.pin.end || v.pin.viewPos != 0 || v.pin.followOnSettle {
		return
	}
	v.mode = chatModeFreeScroll
	v.belowPushed = 0
	v.pin = chatPinTarget{}
}

// followReachedBottomLocked follows new messages again once a taller viewport
// leaves free scrolling at the bottom, as scrolling there does. It reports
// whether the view just got there.
func (v *chatView) followReachedBottomLocked() bool {
	if v.mode != chatModeFreeScroll || !v.restored || v.focusedSession != 0 || v.isMotionActiveLocked() ||
		v.layout.MaxScrollY()-v.scrollY > uiPt(chatAtBottomThreshold) {
		return false
	}
	v.mode = chatModeFollowBottom
	v.belowPushed = 0
	v.clearJumpBackLocked()
	return true
}

func (v *chatView) issueScrollToLocked(y core.Points, animated bool) (core.Points, bool) {
	y = v.layout.ClampY(y)
	if animated {
		v.hasExpectedY = false
		if v.mode == chatModePinned || v.mode == chatModeAnimatingJump {
			v.mode = chatModeAnimatingJump
			v.anim = chatAnimState{
				started: false,
				fromY:   v.scrollY,
				targetY: y,
				lastY:   v.scrollY,
			}
		}
		return y, true
	}
	v.scrollY = y
	if v.mode == chatModeAnimatingJump {
		v.mode = chatModePinned
		v.anim = chatAnimState{}
	}
	return y, true
}

type chatLayoutReconcile struct {
	hasAnchor         bool
	anchorKey         string
	anchorScreenY     core.Points
	keepBottom        bool
	clampIfNoAnchor   bool
	settlePinIfReady  bool
	issueAnchorScroll bool
	deferRetarget     bool
}

func (v *chatView) abortProgrammaticScrollLocked() {
	v.hasExpectedY = false
	v.programScrollExpected = false
	v.needsSync = false
	v.rowFlushWantScroll, v.rowFlushWantRetarget = false, false
	v.syncSeq++
}

func (v *chatView) finishMotion(held bool) {
	v.syncMotionHeld(held)
	if !held && v.totalHSig != nil {
		v.mu.Lock()
		stale := v.totalHSig.GetUntracked() != v.layout.TotalHeight()
		v.mu.Unlock()
		if stale {
			v.publishWindow()
		}
	}
}

func (v *chatView) reconcileScrollAfterLayoutLocked(opts chatLayoutReconcile) (anchorShift core.Points, scrollTo *core.Points, scrollToAnim, scheduleRetarget bool) {
	shiftAnchor := func() core.Points {
		if opts.hasAnchor {
			if idx := v.model.IndexByKey(opts.anchorKey); idx >= 0 {
				newY := v.layout.ClampY(v.layout.OffsetAt(idx) - opts.anchorScreenY)
				if shift := newY - v.scrollY; math.Abs(float64(shift)) >= float64(chatHeightEpsilon) {
					v.scrollY = newY
					return shift
				}
			}
		} else if opts.clampIfNoAnchor {
			v.scrollY = v.layout.ClampY(v.scrollY)
		}
		return 0
	}
	if v.isMotionActiveLocked() {
		return shiftAnchor(), nil, false, false
	}
	switch v.mode {
	case chatModeAnimatingJump:
		anchorShift = shiftAnchor()
		v.anim.shift(anchorShift)
		if target, ok := v.targetForPinLocked(); ok && math.Abs(float64(target-v.anim.targetY)) > 2 {
			if opts.deferRetarget {
				scheduleRetarget = true
			} else {
				scrollToAnim = v.shouldAnimateLocked(target, true)
				if y, ok := v.issueScrollToLocked(target, scrollToAnim); ok {
					scrollTo = &y
				}
			}
		}
	case chatModePinned:
		if target, ok := v.targetForPinLocked(); ok {
			landed := v.hasPlatformScroll && math.Abs(float64(v.lastPlatformY-target)) <= 1
			if (!opts.settlePinIfReady && !landed) || math.Abs(float64(target-v.scrollY)) >= float64(chatHeightEpsilon) {
				if y, ok := v.issueScrollToLocked(target, false); ok {
					scrollTo = &y
				}
			}
		}
		if opts.settlePinIfReady && v.layout.ViewportMeasured(v.scrollY) {
			v.settlePinLocked()
		}
	default:
		if opts.keepBottom {
			target := v.layout.MaxScrollY()
			if opts.issueAnchorScroll || math.Abs(float64(target-v.scrollY)) >= float64(chatHeightEpsilon) {
				if y, ok := v.issueScrollToLocked(target, false); ok {
					scrollTo = &y
				}
			}
		} else if opts.issueAnchorScroll {
			prevY, nextY := v.scrollY, v.scrollY
			if opts.hasAnchor {
				if idx := v.model.IndexByKey(opts.anchorKey); idx >= 0 {
					nextY = v.layout.OffsetAt(idx) - opts.anchorScreenY
				}
			}
			nextY = v.layout.ClampY(nextY)
			if math.Abs(float64(nextY-prevY)) >= float64(chatHeightEpsilon) || (!v.hasPlatformScroll && nextY > 1) {
				if y, ok := v.issueScrollToLocked(nextY, false); ok {
					scrollTo = &y
				}
			} else {
				v.scrollY = nextY
			}
		} else {
			anchorShift = shiftAnchor()
			if anchorShift != 0 {
				v.setExpectedYLocked(v.scrollY)
			}
		}
	}
	return anchorShift, scrollTo, scrollToAnim, scheduleRetarget
}

func (v *chatView) pageInFlightLocked(dir int) bool {
	if v.mode != chatModePageScroll || (dir < 0) != (v.page.toY < v.page.fromY) {
		return false
	}
	return v.pageInFlightAtLocked(v.scrollY)
}

func (v *chatView) pageInFlightAtLocked(y core.Points) bool {
	if v.mode != chatModePageScroll {
		return false
	}
	lo, hi := min(v.page.fromY, v.page.toY), max(v.page.fromY, v.page.toY)
	return y >= lo-1 && y <= hi+1 && math.Abs(float64(v.page.toY-y)) > 1
}

func (v *chatView) loadMoreAtTopLocked(caller string) func() {
	if v.onLoadMoreAtTop == nil || v.layout.viewportH <= 0 {
		return nil
	}
	key := chatEmptyTopLoadKey
	if v.model.Len() > 0 {
		key = v.model.Rows[0].Key
	} else if v.model == nil || !v.model.Source.HasMoreOlder {
		return nil
	}
	nearTop := v.userMoved && v.scrollY <= v.layout.viewportH*chatLoadMoreScreens
	if !nearTop && v.layout.MaxScrollY() > 0 {
		return nil
	}
	if key == "" || key == v.lastLoadStartKey {
		return nil
	}
	v.lastLoadStartKey = key
	load, roomID, prof := v.onLoadMoreAtTop, v.roomID, v.prof
	data := map[string]any{
		"caller": caller, "earliest_key": key, "scroll_y": float32(v.scrollY),
		"viewport_h": float32(v.layout.viewportH), "total_h": float32(v.layout.TotalHeight()),
	}
	return func() {
		prof.Record(uiprof.ActorUI, "vlist.load_more_top", string(roomID), data)
		load(roomID)
	}
}

func (v *chatView) loadMoreAtEndLocked(caller string) func() {
	if v.focusedSession == 0 || v.onLoadMoreAtEnd == nil || v.model.Len() == 0 || v.layout.viewportH <= 0 {
		return nil
	}
	maxY := v.layout.MaxScrollY()
	nearEnd := v.userMoved && maxY-v.scrollY <= v.layout.viewportH*chatLoadMoreScreens
	if !nearEnd && maxY > 0 {
		return nil
	}
	key := v.model.Rows[v.model.Len()-1].Key
	if key == "" || key == v.lastLoadEndKey {
		return nil
	}
	v.lastLoadEndKey = key
	load, roomID, prof := v.onLoadMoreAtEnd, v.roomID, v.prof
	data := map[string]any{
		"caller": caller, "latest_key": key, "scroll_y": float32(v.scrollY),
		"viewport_h": float32(v.layout.viewportH), "total_h": float32(v.layout.TotalHeight()),
	}
	return func() {
		prof.Record(uiprof.ActorUI, "vlist.load_more_end", string(roomID), data)
		load(roomID)
	}
}

type groupPublishPlan struct {
	key       string
	hasAvatar bool
	headSnap  chatHeadSnapshot
	rowKeys   []string
}

func (v *chatView) rowSnapshotLocked(m *chatTimelineModel, row chatRow) chatRowSnapshot {
	if v.snapModel != m {
		v.snapModel, v.rowSnaps = m, make(map[string]chatRowSnapshot)
	}
	snap, ok := v.rowSnaps[row.Key]
	if !ok {
		snap = snapshotChatRow(row)
		v.rowSnaps[row.Key] = snap
	}
	return snap
}

func (v *chatView) publishWindow() {
	v.mu.Lock()
	first, last, topSpacer, bottomSpacer := v.layout.windowRange(v.scrollY)
	v.targetTopSpacer = topSpacer
	m := v.model
	scrollY := v.scrollY
	totalH := v.layout.TotalHeight()
	focused := v.focusedSession != 0
	away := v.computeAwayFromBottomLocked()
	restoredVis := m.Len() == 0 || v.restored
	if !restoredVis {
		totalH = 0
	}

	cx := v.bindCx
	topSig := v.topSpacerSig
	totalSig := v.totalHSig
	focusedSig := v.focusedSig
	awaySig := v.awayFromBottomSig
	restoredSig := v.restoredSig
	prof := v.prof

	// Fast path: when the immutable model and mounted range [first..last] are
	// unchanged (intra-window scroll or row measurement), skip groupMountedRows,
	// snapshot cloning, and slot sweeps; only update spacer/height/status signals.
	freezeTotal := v.motion != 0 && totalSig != nil && totalSig.GetUntracked() > 0
	if v.pubValid && v.pubModel == m && v.pubFirst == first && v.pubLast == last && v.pubCx == cx {
		v.mu.Unlock()
		if prof != nil {
			prof.NoteWindowOffsets(float32(topSpacer), float32(bottomSpacer), float32(scrollY))
		}
		if cx == nil {
			return
		}
		cx.Batch(func() {
			topSig.Set(topSpacer)
			if !freezeTotal {
				totalSig.Set(totalH)
			}
			focusedSig.Set(focused)
			awaySig.Set(away)
			restoredSig.Set(restoredVis)
		})
		return
	}

	empty := m.Len() == 0
	var hasMoreOlder, hasEndFooter bool
	if m != nil {
		hasMoreOlder = m.Source.HasMoreOlder
		hasEndFooter = m.Source.HasEndFooter
	}
	groupsSig := v.groupsSig
	emptySig := v.emptySig
	hasMoreSig := v.hasMoreOlderSig
	endFooterSig := v.hasEndFooterSig

	var activeKeys []string
	var groupItems []chatGroupItem
	var groupPlans []groupPublishPlan
	var rowSnaps map[string]chatRowSnapshot

	if m != nil && first >= 0 && last >= first && last < m.Len() {
		count := last - first + 1
		if prof != nil {
			activeKeys = make([]string, count)
			for i := 0; i < count; i++ {
				activeKeys[i] = m.Rows[first+i].Key
			}
		}
		if cx != nil {
			groups := v.layout.groupMountedRows(first, last)
			groupItems = make([]chatGroupItem, len(groups))
			groupPlans = make([]groupPublishPlan, len(groups))
			rowSnaps = make(map[string]chatRowSnapshot, count)
			for gi, g := range groups {
				hasAvatar := g.HeadIdx >= 0 && g.HeadIdx < m.Len()
				groupItems[gi] = chatGroupItem{Key: g.Key, HasAvatar: hasAvatar}
				rkeys := make([]string, len(g.RowIndices))
				for ri, rowIdx := range g.RowIndices {
					row := m.Rows[rowIdx]
					rkeys[ri] = row.Key
					rowSnaps[row.Key] = v.rowSnapshotLocked(m, row)
				}
				var headSnap chatHeadSnapshot
				if hasAvatar {
					headSnap = snapshotChatHead(m.Rows[g.HeadIdx])
				}
				groupPlans[gi] = groupPublishPlan{
					key:       g.Key,
					hasAvatar: hasAvatar,
					headSnap:  headSnap,
					rowKeys:   rkeys,
				}
			}
		}
	}
	v.pubValid = true
	v.pubModel = m
	v.pubFirst = first
	v.pubLast = last
	v.pubCx = cx
	v.mu.Unlock()

	if prof != nil {
		prof.NoteWindow(float32(topSpacer), float32(bottomSpacer), float32(scrollY), activeKeys)
	}
	if cx == nil {
		return
	}

	cx.Untrack(func() {
		for _, slot := range v.groupSlots {
			slot.active = false
		}
		for _, slot := range v.rowSlots {
			slot.active = false
		}

		cx.Batch(func() {
			for key, snap := range rowSnaps {
				slot := v.rowSlots[key]
				if slot == nil {
					slot = &chatRowSlot{
						sig: core.NewSignalFunc(cx, snap, chatRowSnapshotEqual),
					}
					v.rowSlots[key] = slot
				} else {
					slot.sig.Set(snap)
				}
				slot.active = true
			}

			for _, gp := range groupPlans {
				slot := v.groupSlots[gp.key]
				if slot == nil {
					slot = &chatGroupSlot{
						rowKeysSig: core.NewSignalFunc(cx, gp.rowKeys, slices.Equal[[]string]),
						headSig:    core.NewSignal(cx, gp.headSnap),
					}
					v.groupSlots[gp.key] = slot
				} else {
					slot.headSig.Set(gp.headSnap)
					slot.rowKeysSig.Set(gp.rowKeys)
				}
				slot.active = true
			}

			topSig.Set(topSpacer)
			if !freezeTotal {
				totalSig.Set(totalH)
			}
			emptySig.Set(empty)
			hasMoreSig.Set(hasMoreOlder)
			endFooterSig.Set(hasEndFooter)
			focusedSig.Set(focused)
			awaySig.Set(away)
			restoredSig.Set(restoredVis)
			groupsSig.Set(groupItems)
		})

		for key, slot := range v.groupSlots {
			if !slot.active && slot.mounts <= 0 {
				delete(v.groupSlots, key)
			}
		}
		for key, slot := range v.rowSlots {
			if !slot.active && slot.mounts <= 0 {
				delete(v.rowSlots, key)
			}
		}
	})
}

func (v *chatView) scheduleSync() {
	v.mu.Lock()
	post := v.postFn
	v.needsSync = true
	v.syncSeq++
	seq := v.syncSeq
	v.mu.Unlock()
	if post == nil {
		return
	}
	post(func() {
		v.mu.Lock()
		ok := v.syncSeq == seq
		v.mu.Unlock()
		if ok {
			v.SyncScrollTo()
		}
	})
}

func isProgrammaticScrollCaller(caller string) bool {
	switch caller {
	case "ScrollToIndexAt", "ScrollToEnd", "ScrollByPage", "SyncScrollTo", "OnPlatformScroll.settle", "SetMessages":
		return true
	default:
		return false
	}
}

// IsProgrammaticScrolling reports whether the timeline is currently executing
// a program-initiated scroll (animated jump, PageUp/PageDown animation, or an
// unsettled programmatic ScrollTo). Selection edge auto-scrolling
// (NudgeScroll) uses chatModeFreeScroll with expectEcho=false, so it returns
// false here.
func (v *chatView) IsProgrammaticScrolling() bool {
	if v == nil {
		return false
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.mode == chatModeAnimatingJump || v.pageInFlightAtLocked(v.scrollY) || v.programScrollExpected
}

func (v *chatView) applyScrollTo(prof *chatTraceMonitor, caller string, roomID id.RoomID, targetY core.Points, animated, expectEcho bool, extra map[string]any) {
	programmatic := isProgrammaticScrollCaller(caller)
	v.mu.Lock()
	if animated {
		v.hasExpectedY = false
		v.programScrollExpected = false
	} else if expectEcho {
		v.setExpectedYLocked(targetY)
		v.programScrollExpected = programmatic
	}
	host := v.host
	v.mu.Unlock()
	if programmatic && host != nil {
		host.clearMessageSelectionPress()
	}
	prof.NoteScrollTo(caller, string(roomID), float32(targetY), animated, extra)
	v.ref.ScrollTo(core.Point{Y: targetY}, animated)
}

// OnTopSpacerLayout re-syncs any explicitly deferred ScrollTo once native
// layout commits topSpacer's height.
func (v *chatView) OnTopSpacerLayout(laidOutH core.Points) {
	v.mu.Lock()
	matched := math.Abs(float64(laidOutH-v.targetTopSpacer)) <= 2
	shouldSync := matched && v.needsSync
	v.mu.Unlock()
	if shouldSync {
		v.SyncScrollTo()
	}
}

// ResetForRoom clears all per-room state and resets the mounted window.
func (v *chatView) ResetForRoom(nextRoomID id.RoomID) {
	v.resetForRoom(nextRoomID, true)
}

func (v *chatView) resetForRoom(nextRoomID id.RoomID, publish bool) {
	v.mu.Lock()
	v.resetRoomStateLocked(nextRoomID)
	v.dividerRoom, v.divider = "", chatUnreadDivider{}
	prof := v.prof
	v.mu.Unlock()
	v.cancelJumpSlide()
	v.syncJumpLoading()
	v.syncMotionHeld(false)
	prof.OnRoomReset(string(nextRoomID))
	v.syncJumpBackTop()
	if publish {
		v.publishWindow()
	}
}

// SnapshotAndLeaveRoom saves the leaving room's top-visible anchor and resets
// chatView for nextRoomID. Focused timelines are retained in RAM until LRU
// eviction or explicit return to live bottom so switching away and back is
// instant. When switching directly to another room, publishing the empty
// window is skipped because the room selection immediately installs and
// publishes the destination timeline.
func (v *chatView) SnapshotAndLeaveRoom(prevRoomID, nextRoomID id.RoomID) {
	if prevRoomID != "" && (v.host == nil || v.host.previewFor(prevRoomID) == nil) {
		v.snapshotRoomAnchor(prevRoomID, false)
		v.FlushAsync()
	}
	v.resetForRoom(nextRoomID, nextRoomID == "")
}

func (v *chatView) snapshotRoomAnchor(roomID id.RoomID, queueOnly bool) {
	v.mu.Lock()
	if v.roomID != roomID || !v.restored || v.focusedSession != 0 {
		v.mu.Unlock()
		return
	}
	atBottom := v.isFollowBottomLocked()
	v.mu.Unlock()

	var anchorID id.EventID
	var anchorOff float32
	if !atBottom {
		_, evID, off, ok := v.TopPosition()
		if !ok || evID == "" {
			return
		}
		anchorID, anchorOff = evID, float32(off)
	}

	if v.host == nil || v.host.chatStore() == nil {
		return
	}
	if !v.setScrollAnchor(roomID, anchorID, anchorOff, !queueOnly) {
		return
	}
	v.prof.Record(uiprof.ActorUI, "anchor.snapshot", string(roomID), map[string]any{
		"anchor_id": string(anchorID), "anchor_offset": anchorOff, "at_bottom": atBottom, "queue_only": queueOnly,
	})
}

func readRoomSourceLocked(st *state.Store, rid id.RoomID) (chatTimelineSource, chatSourceStamp) {
	src := chatTimelineSource{RoomID: rid}
	if rid == "" || st == nil {
		return src, stampFromSource(src)
	}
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

// SyncFromStore is the single reactive entry point driven by App.selectedRoom
// and App.rev. Unrelated store updates return in O(1) without rebuilding.
func (v *chatView) SyncFromStore(cx *core.Scope) {
	if v.host == nil || v.host.chatStore() == nil {
		return
	}
	if v.host.chatRevSignal() != nil {
		_ = v.host.chatRevSignal().Get()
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
	v.mu.Unlock()
	if deferred {
		return
	}

	ignoredMode := v.host.chatIgnoredMessagesMode()
	hideJoinLeaves := v.host.chatHidesJoinLeaves()
	if p := v.host.previewFor(rid); p != nil {
		h := p.history.Get()
		src := chatTimelineSource{RoomID: rid, Rev: h.rev, IgnoredMode: ignoredMode, HideJoinLeaves: hideJoinLeaves, Raw: h.messages, HasMoreOlder: h.older != "" && h.err == nil}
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
	v.host.chatStore().WithRLock(func(st *state.Store) {
		src, stamp = readRoomSourceLocked(st, rid)
		stamp.ignoredMode = ignoredMode
		stamp.hideJoinLeaves = hideJoinLeaves
		if needDivider && len(st.Timelines[rid]) > 0 {
			divider, froze = unreadDividerLocked(st, rid), true
		}
		if prevStamp.valid && prevStamp == stamp && !froze {
			unchanged = true
			return
		}
		if src.FocusedSession != 0 {
			if ft := st.FocusedTimelines[rid]; ft != nil && len(ft.Messages) > 0 {
				src.Raw = slices.Clone(ft.Messages)
			}
		} else if tl := st.Timelines[rid]; len(tl) > 0 {
			src.Raw = slices.Clone(tl)
		}
		src.Threads = maps.Clone(st.Threads[rid])
		src.ThreadUnread = maps.Clone(st.ThreadUnread[rid])
	})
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

// unreadDividerLocked freezes rid's unread divider after its effective last
// read message, or returns none when the room has nothing unread.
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

// buildModel compiles src with the unread divider frozen for its room.
func (v *chatView) buildModel(src chatTimelineSource) *chatTimelineModel {
	if v.host != nil {
		src.IgnoredMode = v.host.chatIgnoredMessagesMode()
		src.HideJoinLeaves = v.host.chatHidesJoinLeaves()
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
		anchorFocus := switched && v.anchorFocusPending
		anchorOff := v.anchorFocusOffset
		if markerFocus {
			v.markerFocusPending = false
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
		v.resetRoomStateLocked(rid)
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

	// Phase 1: One-shot room restore.
	if !restored {
		if !vpReady {
			v.installModelWith(model, chatInstallOpts{deferPublish: true})
			return
		}
		v.installAndRestore(cx, gen, rid, model)
		return
	}

	v.installModel(model, keepBottom)

	// Phase 2: Live new message(s) at tail.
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

type chatInstallOpts struct {
	keepBottom   bool
	initialPin   *chatPinTarget
	animated     bool
	setUserMoved bool
	// deferPublish installs model and layout without publishing rows or
	// issuing ScrollTo (cold start waiting for OnLayout's viewport size).
	deferPublish bool
}

// installModel installs model into chatLayout, reconciles scroll position and
// active pin/animation/anchor invariants, publishes the mounted window, and
// issues any required ScrollTo or pagination load.
func (v *chatView) installModel(model *chatTimelineModel, keepBottom bool) {
	v.installModelWith(model, chatInstallOpts{keepBottom: keepBottom})
}

func (v *chatView) installModelWith(model *chatTimelineModel, opts chatInstallOpts) {
	var scrollTo *core.Points
	var scrollToAnim bool
	var scheduleRetarget bool

	v.mu.Lock()
	prevModel := v.model
	oldCount := prevModel.Len()
	rid := model.Source.RoomID
	sameRoom := v.roomID == rid && v.focusedSession == model.Source.FocusedSession
	if !sameRoom {
		v.resetRoomStateLocked(rid)
		v.focusedSession = model.Source.FocusedSession
		v.lastStamp = stampFromSource(model.Source)
	}
	sameTimeline := sameRoom && (prevModel == nil || (prevModel.Source.RoomID == rid && prevModel.Source.FocusedSession == model.Source.FocusedSession))

	var anchorKey string
	var anchorScreenY core.Points
	hasAnchor := false
	if opts.initialPin == nil && sameTimeline {
		anchorKey, anchorScreenY, hasAnchor = v.captureAnchorLocked(opts.keepBottom)
	}

	v.model = model
	v.layout.SetModel(model, !sameTimeline)

	if opts.deferPublish {
		cx, emptySig := v.bindCx, v.emptySig
		empty := model.Len() == 0
		v.mu.Unlock()
		if cx != nil && emptySig != nil {
			cx.Untrack(func() {
				if emptySig.GetUntracked() != empty {
					emptySig.Set(empty)
				}
			})
		}
		return
	}

	prevTargetTopSpacer := v.targetTopSpacer
	lastPlatY, hasPlat := v.lastPlatformY, v.hasPlatformScroll
	var anchorShift core.Points
	if opts.initialPin != nil && model.Len() > 0 {
		pin := *opts.initialPin
		if !pin.end {
			idx := max(0, min(pin.rowHint, model.Len()-1))
			pin.rowHint = idx
			if pin.key == "" {
				pin.key = model.Rows[idx].Key
			}
		}
		pin.followOnSettle = pin.followOnSettle && v.focusedSession == 0
		v.mode = chatModePinned
		v.pin = pin
		v.anim = chatAnimState{}
		v.page = chatPageState{}
		if opts.setUserMoved {
			v.userMoved = true
		}
		if target, valid := v.targetForPinLocked(); valid {
			scrollToAnim = v.shouldAnimateLocked(target, opts.animated)
			if y, ok := v.issueScrollToLocked(target, scrollToAnim); ok {
				scrollTo = &y
			}
			if !scrollToAnim && v.layout.ViewportMeasured(v.scrollY) {
				v.settlePinLocked()
			}
		}
	} else {
		anchorShift, scrollTo, scrollToAnim, scheduleRetarget = v.reconcileScrollAfterLayoutLocked(chatLayoutReconcile{
			hasAnchor:       hasAnchor,
			anchorKey:       anchorKey,
			anchorScreenY:   anchorScreenY,
			keepBottom:      opts.keepBottom,
			clampIfNoAnchor: true,
		})
	}
	// The scroll view still holds the offset of the timeline shown before.
	// Left to the platform, it clamps that offset to this content and
	// reports the clamp as a user scroll, which cancels a pending restore.
	// Until the platform reports an offset for this timeline, set it here
	// so its report is an echo.
	if scrollTo == nil && !scheduleRetarget && !v.hasPlatformScroll && !v.hasExpectedY {
		if y, ok := v.issueScrollToLocked(v.scrollY, false); ok {
			scrollTo = &y
		}
	}

	prof := v.prof
	totalH := v.layout.TotalHeight()
	curY := v.scrollY
	hasPin := v.mode == chatModePinned || v.mode == chatModeAnimatingJump
	var winFirst, winLast int
	var winTopSpacer, winBotSpacer core.Points
	if prof != nil {
		winFirst, winLast, winTopSpacer, winBotSpacer = v.layout.windowRange(v.scrollY)
	}
	loadMore := v.loadMoreAtTopLocked("SetMessages")
	loadMoreEnd := v.loadMoreAtEndLocked("SetMessages")
	v.mu.Unlock()

	if prof != nil {
		visCount := 0
		if winFirst >= 0 && winLast >= winFirst {
			visCount = winLast - winFirst + 1
		}
		prof.NoteSetMessages(string(rid), model.Len(), float32(winTopSpacer), float32(winBotSpacer), float32(curY))
		prof.Record(uiprof.ActorUI, "vlist.set_messages", string(rid), map[string]any{
			"old_count": oldCount, "new_count": model.Len(), "same_room": sameRoom,
			"keep_bottom": opts.keepBottom, "has_pin": hasPin, "total_h": float32(totalH),
			"top_spacer": float32(winTopSpacer), "prev_top_spacer": float32(prevTargetTopSpacer),
			"bot_spacer": float32(winBotSpacer), "vis_first": winFirst, "vis_last": winLast,
			"vis_count": visCount, "scroll_y": float32(curY), "will_scroll": scrollTo != nil,
			"has_anchor": hasAnchor, "anchor_key": anchorKey, "anchor_screen_y": float32(anchorScreenY),
			"anchor_shift": float32(anchorShift), "has_platform_scroll": hasPlat,
			"last_platform_y": float32(lastPlatY),
		})
	}

	v.publishWindow()
	if scheduleRetarget {
		v.scheduleSync()
	} else if scrollTo != nil {
		v.applyScrollTo(prof, "SetMessages", rid, *scrollTo, scrollToAnim, true, map[string]any{"total_h": float32(totalH)})
	}
	if loadMore != nil {
		loadMore()
	}
	if loadMoreEnd != nil {
		loadMoreEnd()
	}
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
		if v.focusReadMarkerAsync(cx, gen, rid, plan.markerTarget) {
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

// focusReadMarkerAsync loads the history around marker as a focused timeline,
// which ApplyModel then scrolls to the unread divider. It reports whether the
// restore now waits for that load.
func (v *chatView) focusReadMarkerAsync(cx *core.Scope, gen uint64, rid id.RoomID, marker id.EventID) bool {
	loader := v.focusReadMarkerFn
	if loader == nil && v.host != nil && v.host.chatMatrix() != nil {
		loader = v.host.chatMatrix().FocusReadMarker
	}
	postCx := v.rootScope(cx)
	if loader == nil || postCx == nil {
		return false
	}
	v.mu.Lock()
	if v.markerFocusPending {
		v.mu.Unlock()
		return true
	}
	if v.roomGen != gen || v.restored || v.motion != 0 {
		v.mu.Unlock()
		return false
	}
	v.cancelJumpLocked()
	ctx, cancel := context.WithCancel(context.Background())
	v.markerFocusPending = true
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
				// Stay as close to the unread messages as the window allows.
				v.ScrollToIndexAt(0, 0, 0, false, false)
				v.syncAwayFromBottom()
				if v.host != nil {
					v.host.showToast(locales.ChatUnreadLoadFailed(postCx))
				}
				return
			}
			// The marker resolved inside the live window, so no focused
			// timeline arrived to consume the pending scroll.
			model = v.withMarkerDivider(model, resolved)
			pin := dividerPinTarget(model, resolved)
			v.installModelWith(model, chatInstallOpts{initialPin: pin, setUserMoved: pin != nil})
			v.syncAwayFromBottom()
		})
	}()
	return true
}

// withMarkerDivider returns model with the unread divider placed just above
// resolved, the rendered message a non-rendered read marker resolved to, when
// the frozen divider found no place in model.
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

// dividerPinTarget returns the pin targeting model's unread divider, or
// resolved when model has none, at the bottom edge of the viewport so the
// last read message stays in its original bottom position.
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
	// Prefer a single /context focused-timeline request over serial backward
	// pagination (up to 12 pages) when restoring an out-of-window scroll anchor.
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
			src.Raw = slices.Clone(tl)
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
	gen := v.roomGen
	ok := v.roomID == rid && v.focusedSession == 0 && v.restored && v.isFollowBottomLocked() && v.motion == 0
	v.mu.Unlock()
	if ok {
		v.applyUnreadAutoFollow(cx, gen, rid)
	}
}

// OnLayout records viewport dimensions and kicks off any deferred restore.
func (v *chatView) OnLayout(cx *core.Scope, b core.Bounds) {
	if b.Size.Height <= 0 {
		return
	}
	if v.viewportWidth != nil {
		v.viewportWidth.Set(b.Size.Width)
	}
	var scrollTo *core.Points
	var scrollToAnim bool
	var scheduleRetarget bool
	below, belowOK := v.belowTimelineHeight()
	var targetEvent id.EventID
	var selectionActive bool
	if v.host != nil {
		targetEvent = v.host.chatComposerTargetEvent()
		selectionActive = v.host.chatSelectionActive()
	}

	v.mu.Lock()
	v.viewportReady = true
	needRestore := !v.restored && v.pendingRestore && v.focusedSession == 0 && v.model.Len() > 0
	keepBottom := v.restored && v.isFollowBottomLocked()
	gen, roomID, prof, m := v.roomGen, v.roomID, v.prof, v.model
	oldViewportH := v.layout.viewportH

	var belowGrowth core.Points
	if belowOK {
		if v.belowKnown {
			belowGrowth = below - v.belowH
		}
		v.belowH, v.belowKnown = below, true
	}

	var anchorKey string
	var anchorScreenY core.Points
	hasAnchor := false
	if !needRestore && v.model.Len() > 0 {
		handledTarget := false
		if belowGrowth > 0 && targetEvent != "" && !v.isMotionActiveLocked() &&
			(v.mode == chatModeFreeScroll || v.mode == chatModeFollowBottom) {
			if idx := v.model.IndexByEventID(targetEvent); idx >= 0 {
				rowTop := v.layout.OffsetAt(idx)
				rowH := v.layout.RowHeight(idx)
				rowBottom := rowTop + rowH
				screenTop := rowTop - v.scrollY
				screenBottom := rowBottom - v.scrollY
				if screenBottom > 0 && screenTop < oldViewportH {
					newH := b.Size.Height
					desiredY := v.scrollY
					if screenBottom > newH {
						pad := min(uiPt(8), max(core.Points(0), newH-rowH))
						desiredY = rowBottom + pad - newH
						if desiredY > rowTop {
							desiredY = rowTop
						}
						if desiredY < v.scrollY {
							desiredY = v.scrollY
						}
					}
					newMaxY := max(core.Points(0), v.layout.TotalHeight()-newH)
					if desiredY > newMaxY {
						desiredY = newMaxY
					}
					push := max(core.Points(0), desiredY-v.scrollY)
					v.belowPushed += push
					if keepBottom && desiredY < newMaxY-chatHeightEpsilon {
						keepBottom = false
						v.mode = chatModeFreeScroll
					}
					if !keepBottom {
						anchorKey, anchorScreenY, hasAnchor = v.layout.TopAnchor(v.scrollY)
						if hasAnchor {
							anchorScreenY -= push
						}
					}
					handledTarget = true
				}
			}
		}
		if !handledTarget {
			anchorKey, anchorScreenY, hasAnchor = v.captureAnchorLocked(keepBottom)
			// The composer and the other views under the timeline push the
			// content up as they grow, and let it back down as they shrink.
			if hasAnchor && !keepBottom && v.mode == chatModeFreeScroll && !v.isMotionActiveLocked() {
				if belowGrowth > 0 && !selectionActive {
					anchorScreenY -= belowGrowth
					v.belowPushed += belowGrowth
				} else if belowGrowth < 0 && v.belowPushed > 0 {
					undo := min(-belowGrowth, v.belowPushed)
					v.belowPushed -= undo
					anchorScreenY += undo
				}
			}
		}
	}

	_, sizeChanged := v.layout.SetViewport(b.Size.Width, b.Size.Height)
	if !needRestore && sizeChanged && v.model.Len() > 0 {
		_, scrollTo, scrollToAnim, scheduleRetarget = v.reconcileScrollAfterLayoutLocked(chatLayoutReconcile{
			hasAnchor:         hasAnchor,
			anchorKey:         anchorKey,
			anchorScreenY:     anchorScreenY,
			keepBottom:        keepBottom,
			clampIfNoAnchor:   true,
			issueAnchorScroll: true,
		})
		if v.followReachedBottomLocked() {
			defer v.markReadAtBottom(cx, roomID)
		}
	}
	if !needRestore && sizeChanged && v.rowFlushPending {
		v.rowFlushWantScroll = v.rowFlushWantScroll || scrollTo != nil && !scrollToAnim
		v.rowFlushWantRetarget = v.rowFlushWantRetarget || scheduleRetarget || scrollToAnim
		v.mu.Unlock()
		prof.NoteViewportLayout(string(roomID), float32(b.Size.Width), float32(b.Size.Height), keepBottom)
		v.flushRowMeasurements("OnViewportLayout")
		return
	}
	totalH := v.layout.TotalHeight()
	var loadMore, loadMoreEnd func()
	if !needRestore && sizeChanged {
		loadMore = v.loadMoreAtTopLocked("OnViewportLayout")
		loadMoreEnd = v.loadMoreAtEndLocked("OnViewportLayout")
	}
	v.mu.Unlock()

	if sizeChanged {
		prof.NoteViewportLayout(string(roomID), float32(b.Size.Width), float32(b.Size.Height), keepBottom)
	}
	if needRestore {
		if !v.runOneShotRestore(v.rootScope(cx), gen, roomID, m) {
			v.publishWindow()
		}
		v.mu.Lock()
		loadMore = v.loadMoreAtTopLocked("OnViewportLayout")
		loadMoreEnd = v.loadMoreAtEndLocked("OnViewportLayout")
		v.mu.Unlock()
		if loadMore != nil {
			loadMore()
		}
		if loadMoreEnd != nil {
			loadMoreEnd()
		}
		return
	}

	if sizeChanged {
		v.publishWindow()
	}
	if scheduleRetarget {
		v.scheduleSync()
	} else if scrollTo != nil {
		v.applyScrollTo(prof, "OnViewportLayout", roomID, *scrollTo, scrollToAnim, true, map[string]any{"total_h": float32(totalH)})
	}
	if loadMore != nil {
		loadMore()
	}
	if loadMoreEnd != nil {
		loadMoreEnd()
	}
}

// belowTimelineHeight reports how tall the views stacked under the timeline
// (banners, composer) are in the column they share with it.
func (v *chatView) belowTimelineHeight() (core.Points, bool) {
	col, ok := v.columnRef.Frame()
	if !ok || col.Size.Height <= 0 {
		return 0, false
	}
	box, ok := v.boxRef.Frame()
	if !ok {
		return 0, false
	}
	return max(core.Points(0), col.Size.Height-box.Origin.Y-box.Size.Height), true
}

// OnLanguageChanged drops unmounted row heights after a live locale switch
// while preserving the current scroll anchor or bottom-follow state.
func (v *chatView) OnLanguageChanged() {
	v.reflow(func(l *chatLayout) bool {
		l.contentEpoch++
		l.InvalidateUnmountedHeights()
		return true
	})
}

// OnFontChanged drops unmounted row heights after a live font switch
// while preserving the current scroll anchor or bottom-follow state.
func (v *chatView) OnFontChanged() {
	v.reflow(func(l *chatLayout) bool {
		l.contentEpoch++
		l.InvalidateUnmountedHeights()
		return true
	})
}

func (v *chatView) OnScaleChanged(textScale, imageScale float32) {
	v.reflow(func(l *chatLayout) bool { return l.SetScales(textScale, imageScale) })
}

func (v *chatView) OnMessageGroupGapChanged(gap core.Points) {
	v.reflow(func(l *chatLayout) bool { return l.SetMessageGroupGap(gap) })
}

func (v *chatView) reflow(update func(*chatLayout) bool) {
	var scrollTo *core.Points
	var scrollToAnim bool
	var scheduleRetarget bool

	v.mu.Lock()
	keepBottom := v.restored && v.isFollowBottomLocked()
	anchorKey, anchorScreenY, hasAnchor := v.captureAnchorLocked(keepBottom)
	if !update(v.layout) || v.model.Len() == 0 {
		v.mu.Unlock()
		return
	}
	_, scrollTo, scrollToAnim, scheduleRetarget = v.reconcileScrollAfterLayoutLocked(chatLayoutReconcile{
		hasAnchor:       hasAnchor,
		anchorKey:       anchorKey,
		anchorScreenY:   anchorScreenY,
		keepBottom:      keepBottom,
		clampIfNoAnchor: true,
	})
	prof, roomID := v.prof, v.roomID
	v.mu.Unlock()

	v.publishWindow()
	if scheduleRetarget {
		v.scheduleSync()
	} else if scrollTo != nil {
		v.applyScrollTo(prof, "vlist.invalidate_heights", roomID, *scrollTo, scrollToAnim, true, nil)
	}
}

// OnRowMeasured records a mounted row's laid-out height in O(log N) and
// immediately publishes and reconciles scrollY (used directly by tests).
func (v *chatView) OnRowMeasured(key string, originY, h core.Points) {
	v.recordRowLayout(key, originY, h, false)
}

// onRowLayout records a mounted row's laid-out height during a commit round's
// OnLayout pass, deferring window publish and ScrollTo until OnRowsLayout runs
// in post-order at the end of the same round.
func (v *chatView) onRowLayout(key string, originY, h core.Points) {
	v.recordRowLayout(key, originY, h, true)
}

func (v *chatView) recordRowLayout(key string, originY, h core.Points, batched bool) {
	if key == "" || h <= 0 {
		return
	}
	var scrollTo *core.Points
	var scrollToAnim bool
	var scheduleRetarget bool

	v.mu.Lock()
	roomID, prof := v.roomID, v.prof
	if v.model == nil {
		v.mu.Unlock()
		return
	}
	idx := v.model.IndexByKey(key)
	if idx < 0 {
		v.mu.Unlock()
		return
	}
	prevH := v.layout.RowHeight(idx)
	if math.Abs(float64(h-prevH)) < float64(chatHeightEpsilon) {
		v.layout.MeasureRow(key, h)
		if v.mode == chatModePinned && v.layout.ViewportMeasured(v.scrollY) {
			v.settlePinLocked()
		}
		v.mu.Unlock()
		prof.NoteRowLayout(string(roomID), key, idx, float32(originY), float32(h), float32(prevH))
		return
	}

	keepBottom := v.restored && v.isFollowBottomLocked()
	anchorKey, anchorScreenY, hasAnchor := v.captureAnchorLocked(keepBottom)
	if hasAnchor && v.model.IndexByKey(anchorKey) <= idx {
		hasAnchor = false
	}

	v.layout.MeasureRow(key, h)
	_, scrollTo, scrollToAnim, scheduleRetarget = v.reconcileScrollAfterLayoutLocked(chatLayoutReconcile{
		hasAnchor:        hasAnchor,
		anchorKey:        anchorKey,
		anchorScreenY:    anchorScreenY,
		keepBottom:       keepBottom,
		settlePinIfReady: true,
		deferRetarget:    batched,
	})
	if batched {
		v.rowFlushPending = true
		if scrollTo != nil && !scrollToAnim {
			v.rowFlushWantScroll = true
		}
		if scheduleRetarget || (scrollTo != nil && scrollToAnim) {
			v.rowFlushWantRetarget = true
		}
		v.mu.Unlock()
		prof.NoteRowLayout(string(roomID), key, idx, float32(originY), float32(h), float32(prevH))
		return
	}

	totalH := v.layout.TotalHeight()
	loadMore := v.loadMoreAtTopLocked("OnRowMeasured")
	loadMoreEnd := v.loadMoreAtEndLocked("OnRowMeasured")
	v.mu.Unlock()

	prof.NoteRowLayout(string(roomID), key, idx, float32(originY), float32(h), float32(prevH))
	v.publishWindow()
	if scheduleRetarget {
		v.scheduleSync()
	} else if scrollTo != nil {
		v.applyScrollTo(prof, "OnRowMeasured", roomID, *scrollTo, scrollToAnim, true, map[string]any{"key": key, "idx": idx, "total_h": float32(totalH)})
	}
	if loadMore != nil {
		loadMore()
	}
	if loadMoreEnd != nil {
		loadMoreEnd()
	}
}

// OnRowsLayout flushes all row measurements recorded during the current commit
// round in one publishWindow and at most one ScrollTo, so corrected scroll
// positions land in the same MountBatch instead of the next frame.
func (v *chatView) OnRowsLayout() {
	// The parent frame is final before its callback. Let that callback
	// reconcile both changes if the viewport also resized.
	if b, ok := v.ref.Frame(); ok && b.Size.Height > 0 {
		v.mu.Lock()
		resized := math.Abs(float64(b.Size.Height-v.layout.viewportH)) >= float64(chatHeightEpsilon)
		v.mu.Unlock()
		if resized {
			return
		}
	}
	v.flushRowMeasurements("OnRowsLayout")
}

func (v *chatView) flushRowMeasurements(caller string) {
	v.mu.Lock()
	if !v.rowFlushPending {
		v.mu.Unlock()
		return
	}
	wantScroll := v.rowFlushWantScroll
	wantRetarget := v.rowFlushWantRetarget
	v.rowFlushPending = false
	v.rowFlushWantScroll = false
	v.rowFlushWantRetarget = false

	roomID, prof := v.roomID, v.prof
	var scrollTo *core.Points
	var scrollToAnim bool
	if v.model.Len() > 0 && !v.isMotionActiveLocked() {
		switch {
		case v.mode == chatModeAnimatingJump:
			if target, ok := v.targetForPinLocked(); ok && (wantRetarget || math.Abs(float64(target-v.anim.targetY)) > 2) {
				scrollToAnim = v.shouldAnimateLocked(target, true)
				if y, ok := v.issueScrollToLocked(target, scrollToAnim); ok {
					scrollTo = &y
				}
			}
		case wantScroll:
			var target core.Points
			var hasTarget bool
			switch {
			case v.mode == chatModePinned:
				target, hasTarget = v.targetForPinLocked()
			case v.restored && v.isFollowBottomLocked():
				target, hasTarget = v.layout.MaxScrollY(), true
			default:
				target, hasTarget = v.scrollY, true
			}
			if hasTarget {
				target = v.layout.ClampY(target)
				if y, ok := v.issueScrollToLocked(target, false); ok {
					scrollTo = &y
				}
			}
		}
	}
	totalH := v.layout.TotalHeight()
	loadMore := v.loadMoreAtTopLocked(caller)
	loadMoreEnd := v.loadMoreAtEndLocked(caller)
	v.mu.Unlock()

	v.publishWindow()
	if scrollTo != nil {
		v.applyScrollTo(prof, caller, roomID, *scrollTo, scrollToAnim, true, map[string]any{"total_h": float32(totalH)})
	}
	if loadMore != nil {
		loadMore()
	}
	if loadMoreEnd != nil {
		loadMoreEnd()
	}
}

// OnScroll processes native core.Scroll events directly against chatView's
// single authoritative model.
func (v *chatView) OnScroll(cx *core.Scope, ev core.ScrollEvent) {
	if ev.Stale {
		v.mu.Lock()
		scrollY, rid := v.scrollY, v.roomID
		v.mu.Unlock()
		if diff := ev.Offset.Y - scrollY; diff < -1 || diff > 1 {
			v.prof.Record(uiprof.ActorPlatform, "platform.scroll_stale", string(rid), map[string]any{
				"offset_y":   float32(ev.Offset.Y),
				"content_h":  float32(ev.ContentSize.Height),
				"viewport_h": float32(ev.Size.Height),
			})
		}
		return
	}

	var fallbackRoomID id.RoomID
	if v.host != nil && v.host.chatSelectedRoomSignal() != nil {
		fallbackRoomID = v.host.chatSelectedRoomSignal().GetUntracked()
	}

	v.mu.Lock()
	roomID, prof := v.roomID, v.prof
	if roomID == "" {
		roomID = fallbackRoomID
	}
	expectedQueued := 0
	if v.hasExpectedY {
		expectedQueued = 1
	}
	if ev.Size.Height > 0 {
		v.layout.viewportH = ev.Size.Height
	}
	v.lastPlatformY, v.hasPlatformScroll = ev.Offset.Y, true

	var isEcho bool
	var settleTo *core.Points
	switch {
	case v.hasExpectedY && math.Abs(float64(ev.Offset.Y-v.expectedY)) <= 2:
		isEcho, v.hasExpectedY, v.programScrollExpected = true, false, false
		v.scrollY = v.layout.ClampY(ev.Offset.Y)
	case v.mode == chatModeAnimatingJump:
		y := v.layout.ClampY(ev.Offset.Y)
		v.scrollY = y
		arrived := math.Abs(float64(ev.Offset.Y-v.anim.targetY)) <= 2 ||
			math.Abs(float64(y-v.anim.targetY)) <= 2
		if arrived {
			isEcho = true
			v.mode = chatModePinned
			v.anim = chatAnimState{}
			if target, ok := v.targetForPinLocked(); ok && math.Abs(float64(target-v.scrollY)) >= float64(chatHeightEpsilon) {
				if stY, hasRef := v.issueScrollToLocked(target, false); hasRef {
					settleTo = &stY
				}
			} else if v.layout.ViewportMeasured(v.scrollY) {
				v.settlePinLocked()
			}
		} else if v.anim.acceptOffset(ev.Offset.Y) {
			isEcho = true
		} else {
			v.mode = chatModeFreeScroll
			v.belowPushed = 0
			v.pin = chatPinTarget{}
			v.anim = chatAnimState{}
			v.userMoved = true
			v.abortProgrammaticScrollLocked()
			v.noteUserScroll()
		}
	default:
		v.userMoved = true
		v.abortProgrammaticScrollLocked()
		v.noteUserScroll()
		v.scrollY = v.layout.ClampY(ev.Offset.Y)
		if v.mode == chatModePinned {
			v.mode = chatModeFreeScroll
			v.belowPushed = 0
			v.pin = chatPinTarget{}
		} else if v.mode == chatModePageScroll && !v.pageInFlightAtLocked(v.scrollY) {
			v.mode = chatModeFreeScroll
			v.page = chatPageState{}
		}
	}

	pinActive := v.mode == chatModePinned || v.mode == chatModeAnimatingJump
	var topEvID string
	var topOff float32
	if _, evID, off, ok := v.layout.TopPosition(v.scrollY); ok {
		topEvID, topOff = string(evID), float32(off)
	}
	_, lastVis, visOK := v.layout.ViewableRange(v.scrollY)
	var lastVisReadMsg *state.Message
	var lastVisAtEnd bool
	var latestReal *state.Message
	if v.model != nil {
		latestReal = v.model.LatestReal
		if visOK && lastVis >= 0 && lastVis < v.model.Len() {
			lastVisReadMsg = v.model.Rows[lastVis].ReadMsg
			lastVisAtEnd = lastVis >= v.model.Len()-1
		}
	}

	var focused, restored, follow, atBottom, reachedBottom, tryReturnToLive bool
	var pillDay time.Time
	if !isEcho {
		if v.dayPill != nil {
			pillDay = v.dayUnderPillLocked(v.bindCx.WallTime().Location())
		}
		distFromBottom := max(core.Points(0), ev.ContentSize.Height-ev.Size.Height-ev.Offset.Y)
		atBottom = distFromBottom <= uiPt(chatAtBottomThreshold)
		focused = v.focusedSession != 0
		if focused {
			v.restored = true
			if v.mode != chatModePageScroll {
				v.mode = chatModeFreeScroll
			}
			v.belowPushed = 0
			v.pin = chatPinTarget{}
			v.anim = chatAnimState{}
			v.cancelJumpLocked()
			if atBottom && roomID != "" {
				tryReturnToLive = true
			}
		} else {
			if !atBottom {
				v.restored = true
				if v.mode != chatModePageScroll {
					v.mode = chatModeFreeScroll
				}
				v.belowPushed = 0
				v.pin = chatPinTarget{}
				v.anim = chatAnimState{}
				v.cancelJumpLocked()
				v.pruneJumpBackForViewportLocked()
			} else if v.restored {
				reachedBottom = !v.isFollowBottomLocked()
				v.mode = chatModeFollowBottom
				v.belowPushed = 0
				v.pin = chatPinTarget{}
				v.anim = chatAnimState{}
				v.page = chatPageState{}
				v.clearJumpBackLocked()
			}
		}
		if focused {
			v.pruneJumpBackForViewportLocked()
		}
		restored = v.restored
		follow = v.isFollowBottomLocked()
	}

	loadMore := v.loadMoreAtTopLocked("OnPlatformScroll")
	loadMoreEnd := v.loadMoreAtEndLocked("OnPlatformScroll")
	v.mu.Unlock()

	prof.NotePlatformScroll(string(roomID), float32(ev.Offset.Y), float32(ev.ContentSize.Height), float32(ev.Size.Height), isEcho, false, pinActive, expectedQueued, topEvID, topOff)
	v.publishWindow()
	if settleTo != nil {
		v.applyScrollTo(prof, "OnPlatformScroll.settle", roomID, *settleTo, false, true, nil)
	}
	if loadMore != nil {
		loadMore()
	}
	if loadMoreEnd != nil {
		loadMoreEnd()
	}
	if isEcho {
		return
	}
	if !atBottom {
		v.cancelJumpSlide()
	}
	v.syncJumpLoading()
	v.syncJumpBackTop()
	if !pillDay.IsZero() {
		v.dayPill.Show(pillDay)
	}
	if tryReturnToLive && v.trySeamlessReturnToLive(roomID) {
		return
	}
	if !restored {
		return
	}
	if focused {
		if visOK && lastVisReadMsg != nil && v.isChatFocused(cx, roomID) && v.focusedContinuesReading(roomID) {
			v.markRoomReadUpTo(roomID, lastVisReadMsg, false)
		}
		return
	}

	if !follow && roomID != "" && v.host != nil && v.host.chatStore() != nil {
		if _, evID, off, ok := v.TopPosition(); ok && evID != "" {
			v.setScrollAnchor(roomID, evID, float32(off), false)
		}
	}

	if visOK && lastVisReadMsg != nil && v.isChatFocused(cx, roomID) {
		v.markRoomReadUpTo(roomID, lastVisReadMsg, follow && lastVisAtEnd)
	}

	if reachedBottom && roomID != "" {
		if latestReal == nil && v.host != nil && v.host.chatStore() != nil {
			v.host.chatStore().WithRLock(func(st *state.Store) {
				if tl := st.Timelines[roomID]; len(tl) > 0 {
					latestReal = tl[len(tl)-1]
				}
			})
		}
		if latestReal != nil {
			v.markRoomReadUpTo(roomID, latestReal, true)
		}
	}
}

func (v *chatView) OnMomentumStart() {
	v.mu.Lock()
	rid := v.roomID
	v.motion |= motionMomentum
	v.motionSeq++
	v.abortProgrammaticScrollLocked()
	if v.mode == chatModePinned || v.mode == chatModeAnimatingJump {
		v.mode = chatModeFreeScroll
		v.belowPushed = 0
		v.pin = chatPinTarget{}
		v.anim = chatAnimState{}
	}
	v.mu.Unlock()
	v.syncMotionHeld(true)
	v.prof.Record(uiprof.ActorUser, "user.momentum_start", string(rid), nil)
}

func (v *chatView) OnMomentumEnd() {
	v.mu.Lock()
	rid := v.roomID
	v.motion &^= motionMomentum
	v.motionSeq++
	held := v.motion != 0
	v.mu.Unlock()
	v.finishMotion(held)
	v.prof.Record(uiprof.ActorUser, "user.momentum_end", string(rid), nil)
}

// noteUserScroll counts a user scroll as input for auto-away.
func (v *chatView) noteUserScroll() {
	if v.host != nil {
		v.host.noteInput()
	}
}

// OnDragStart immediately yields any automatic transition to the user.
func (v *chatView) OnDragStart(roomID id.RoomID) {
	v.prof.Record(uiprof.ActorUser, "user.drag_start", string(roomID), nil)
	v.mu.Lock()
	v.motion = motionDragging
	v.motionSeq++
	v.userMoved = true
	v.noteUserScroll()
	v.restored = true
	v.mode = chatModeFreeScroll
	v.belowPushed = 0
	v.pin = chatPinTarget{}
	v.anim = chatAnimState{}
	v.page = chatPageState{}
	v.abortProgrammaticScrollLocked()
	v.cancelJumpLocked()
	if v.roomID == "" && roomID != "" {
		v.roomID = roomID
	}
	v.mu.Unlock()
	v.cancelJumpSlide()
	v.syncJumpLoading()
	v.syncMotionHeld(true)
}

// OnDragEnd clears the drag bit and defers releasing the motion hold by one
// UI turn so an immediate OnMomentumStart fling never causes a 1-frame flicker
// that flushes deferred splices at the start of the glide.
func (v *chatView) OnDragEnd(roomID id.RoomID, ev core.ScrollEvent) {
	v.prof.Record(uiprof.ActorUser, "user.drag_end", string(roomID), map[string]any{
		"offset_y":  float32(ev.Offset.Y),
		"content_h": float32(ev.ContentSize.Height),
		"stale":     ev.Stale,
	})
	v.mu.Lock()
	v.motion &^= motionDragging
	v.motionSeq++
	seq := v.motionSeq
	held := v.motion != 0
	post := v.postFn
	v.mu.Unlock()
	if held {
		return
	}
	if post == nil {
		v.finishMotion(false)
		return
	}
	post(func() {
		v.mu.Lock()
		stillIdle := v.motionSeq == seq && v.motion == 0
		v.mu.Unlock()
		if stillIdle {
			v.finishMotion(false)
		}
	})
}

func (v *chatView) syncMotionHeld(held bool) {
	if v.motionHeldSig != nil && v.motionHeldSig.GetUntracked() != held {
		v.motionHeldSig.Set(held)
	}
}

// OnScrollEnd clears drag/momentum guards, unfreezes content height, finalizes
// any interrupted scroll animation, snapshots the top-visible anchor, and
// flushes to SQLite.
func (v *chatView) OnScrollEnd() {
	v.mu.Lock()
	if v.motion&motionDragging != 0 {
		// An instant ScrollTo landed under the finger; OnDragEnd ends the drag.
		v.mu.Unlock()
		return
	}
	v.motion = 0
	v.motionSeq++
	rid := v.roomID
	switch v.mode {
	case chatModeAnimatingJump:
		target, ok := v.targetForPinLocked()
		atTarget := math.Abs(float64(v.scrollY-v.anim.targetY)) <= 2 ||
			(ok && math.Abs(float64(v.scrollY-target)) <= 2)
		if atTarget {
			v.mode = chatModePinned
			v.anim = chatAnimState{}
			if (!ok || math.Abs(float64(target-v.scrollY)) < float64(chatHeightEpsilon)) && v.layout.ViewportMeasured(v.scrollY) {
				v.settlePinLocked()
			}
		} else {
			atBottom := v.focusedSession == 0 && max(core.Points(0), v.layout.MaxScrollY()-v.scrollY) <= uiPt(chatAtBottomThreshold)
			if atBottom && v.pin.followOnSettle {
				v.mode = chatModeFollowBottom
				v.clearJumpBackLocked()
			} else {
				v.mode = chatModeFreeScroll
				v.pruneJumpBackForViewportLocked()
			}
			v.belowPushed = 0
			v.pin = chatPinTarget{}
			v.anim = chatAnimState{}
			v.needsSync = false
			v.syncSeq++
			v.cancelJumpLocked()
		}
	case chatModePageScroll:
		v.page = chatPageState{}
		atBottom := v.focusedSession == 0 && v.restored && max(core.Points(0), v.layout.MaxScrollY()-v.scrollY) <= uiPt(chatAtBottomThreshold)
		if atBottom {
			v.mode = chatModeFollowBottom
			v.clearJumpBackLocked()
		} else {
			v.mode = chatModeFreeScroll
			v.pruneJumpBackForViewportLocked()
		}
	}
	v.mu.Unlock()

	v.finishMotion(false)
	v.syncJumpBackTop()
	v.syncAwayFromBottom()
	v.prof.Record(uiprof.ActorUser, "user.scroll_end", string(rid), nil)
	if rid != "" {
		v.snapshotRoomAnchor(rid, false)
	}
	v.FlushAsync()
}

// PageScroll scrolls the timeline one page up (dir < 0) or down (dir > 0) as
// user input, stepping from the in-flight page target when repeated mid-flight.
func (v *chatView) PageScroll(cx *core.Scope, dir int) {
	if dir == 0 {
		return
	}
	animated := true
	if postCx := v.rootScope(cx); postCx != nil && postCx.Env().ReduceMotion() {
		animated = false
	}

	v.mu.Lock()
	rid, prof := v.roomID, v.prof
	v.restored = true
	v.userMoved = true
	v.abortProgrammaticScrollLocked()
	v.cancelJumpLocked()
	if v.model.Len() == 0 || v.layout.viewportH <= 0 {
		if dir < 0 {
			v.mode = chatModeFreeScroll
			v.belowPushed = 0
			v.pin = chatPinTarget{}
			v.anim = chatAnimState{}
		}
		v.mu.Unlock()
		return
	}
	from := v.scrollY
	if v.pageInFlightLocked(dir) {
		from = v.page.toY
	}
	step := v.layout.viewportH * chatPageFraction
	if dir < 0 {
		step = -step
	}
	target := v.layout.ClampY(from + step)
	moves := math.Abs(float64(target-v.scrollY)) > 1
	v.belowPushed = 0
	v.pin = chatPinTarget{}
	v.anim = chatAnimState{}
	if moves {
		v.mode = chatModePageScroll
		v.page = chatPageState{fromY: v.scrollY, toY: target}
	} else if dir < 0 {
		v.mode = chatModeFreeScroll
		v.page = chatPageState{}
	}
	totalH := v.layout.TotalHeight()
	v.mu.Unlock()
	v.cancelJumpSlide()

	prof.Record(uiprof.ActorUser, "user.page_scroll", string(rid), map[string]any{"dir": dir})
	if moves {
		v.applyScrollTo(prof, "ScrollByPage", rid, target, animated, false, map[string]any{
			"dir": dir, "from_y": float32(from), "total_h": float32(totalH),
		})
	}
	v.syncAwayFromBottom()
}

// NudgeScroll scrolls the timeline by deltaY points as user input (used by
// edge auto-scrolling during multi-message drag selection).
func (v *chatView) NudgeScroll(deltaY core.Points) bool {
	if deltaY == 0 {
		return false
	}
	v.mu.Lock()
	rid, prof := v.roomID, v.prof
	if v.model.Len() == 0 || v.layout.viewportH <= 0 {
		v.mu.Unlock()
		return false
	}
	v.restored = true
	v.userMoved = true
	v.abortProgrammaticScrollLocked()
	v.cancelJumpLocked()
	target := v.layout.ClampY(v.scrollY + deltaY)
	moves := math.Abs(float64(target-v.scrollY)) > 0.5
	if moves {
		v.mode = chatModeFreeScroll
		v.belowPushed = 0
		v.pin = chatPinTarget{}
		v.anim = chatAnimState{}
		v.page = chatPageState{}
		v.scrollY = target
	}
	v.mu.Unlock()
	if !moves {
		return false
	}
	v.cancelJumpSlide()
	v.applyScrollTo(prof, "SelectAutoScroll", rid, target, false, false, nil)
	v.syncAwayFromBottom()
	return true
}

// ClearPin cancels any active programmatic pin or animated jump.
func (v *chatView) ClearPin() {
	v.mu.Lock()
	if v.mode == chatModePinned || v.mode == chatModeAnimatingJump {
		v.mode = chatModeFreeScroll
		v.belowPushed = 0
		v.pin = chatPinTarget{}
		v.anim = chatAnimState{}
	}
	v.needsSync = false
	v.userMoved = true
	v.syncSeq++
	v.mu.Unlock()
	v.cancelJumpSlide()
}

// ScrollToIndexAt pins row index at viewPos (0=top, 1=bottom) shifted by
// viewOffset. Long animated jumps (> 2 viewports) teleport the scroll view
// and cross-slide via chatJumpSlide so rows do not churn every frame.
func (v *chatView) ScrollToIndexAt(index int, viewPos float32, viewOffset core.Points, animated, followOnSettle bool) {
	v.mu.Lock()
	roomID, prof := v.roomID, v.prof
	if v.model.Len() == 0 {
		v.mu.Unlock()
		return
	}
	index = max(0, min(index, v.model.Len()-1))
	v.mode = chatModePinned
	v.pin = chatPinTarget{
		key:            v.model.Rows[index].Key,
		rowHint:        index,
		viewPos:        viewPos,
		viewOffset:     viewOffset,
		followOnSettle: followOnSettle && v.focusedSession == 0,
	}
	v.anim = chatAnimState{}
	v.page = chatPageState{}
	v.userMoved = true

	var targetY core.Points
	var ok, moved bool
	var ghostSnap chatGhostSnapshot
	wantAnimated := animated
	if target, valid := v.targetForPinLocked(); valid {
		moved = math.Abs(float64(target-v.scrollY)) > 1
		animated = v.shouldAnimateLocked(target, wantAnimated)
		ghostSnap = v.captureFarJumpGhostLocked(target, wantAnimated, animated)
		targetY, ok = v.issueScrollToLocked(target, animated)
		if !animated && v.layout.ViewportMeasured(v.scrollY) {
			v.settlePinLocked()
		}
	} else {
		animated = false
	}
	pinKey := v.pin.key
	totalH := v.layout.TotalHeight()
	v.mu.Unlock()

	v.finishPinScroll(prof, "ScrollToIndexAt", roomID, targetY, moved, animated, ok, ghostSnap, map[string]any{
		"index": index, "key": pinKey, "view_pos": viewPos, "view_offset": float32(viewOffset), "total_h": float32(totalH),
	})
}

// ScrollToEnd scrolls to the bottom of the timeline.
func (v *chatView) ScrollToEnd(animated, followOnSettle bool) {
	v.mu.Lock()
	roomID, prof := v.roomID, v.prof
	v.mode = chatModePinned
	v.pin = chatPinTarget{
		end:            true,
		followOnSettle: followOnSettle && v.focusedSession == 0,
	}
	v.anim = chatAnimState{}
	v.page = chatPageState{}
	v.motion &^= motionMomentum
	target := v.layout.MaxScrollY()
	moved := math.Abs(float64(target-v.scrollY)) > 1
	wantAnimated := animated
	animated = v.shouldAnimateLocked(target, wantAnimated)
	ghostSnap := v.captureFarJumpGhostLocked(target, wantAnimated, animated)
	targetY, ok := v.issueScrollToLocked(target, animated)
	if !animated && v.layout.ViewportMeasured(v.scrollY) {
		v.settlePinLocked()
	}
	totalH := v.layout.TotalHeight()
	v.mu.Unlock()

	v.finishPinScroll(prof, "ScrollToEnd", roomID, targetY, moved, animated, ok, ghostSnap, map[string]any{
		"total_h": float32(totalH),
	})
}

// SyncScrollTo re-issues the current pinned/animated/target ScrollTo once
// native layout commits the spacer and row content heights.
func (v *chatView) SyncScrollTo() {
	v.mu.Lock()
	roomID, prof := v.roomID, v.prof
	v.needsSync = false
	if v.model.Len() == 0 {
		v.mu.Unlock()
		return
	}
	hadPin := v.mode == chatModePinned || v.mode == chatModeAnimatingJump
	animating := v.mode == chatModeAnimatingJump
	desired, hasDesired := v.scrollY, true
	if hadPin {
		desired, hasDesired = v.targetForPinLocked()
	}
	var targetY core.Points
	var ok bool
	var animated bool
	if hasDesired {
		desired = v.layout.ClampY(desired)
		if animating {
			if math.Abs(float64(desired-v.anim.targetY)) > 2 {
				animated = v.shouldAnimateLocked(desired, true)
				targetY, ok = v.issueScrollToLocked(desired, animated)
				if !animated && v.layout.ViewportMeasured(v.scrollY) {
					v.settlePinLocked()
				}
			}
		} else {
			alreadyThere := v.hasPlatformScroll && math.Abs(float64(v.lastPlatformY-desired)) <= 1.0
			if !alreadyThere {
				targetY, ok = v.issueScrollToLocked(desired, false)
			}
		}
	}
	totalH := v.layout.TotalHeight()
	v.mu.Unlock()

	if ok && !animated {
		v.publishWindow()
	}
	if ok {
		v.applyScrollTo(prof, "SyncScrollTo", roomID, targetY, animated, true, map[string]any{"had_pin": hadPin, "total_h": float32(totalH)})
	}
}

// trySeamlessReturnToLive exits focused mode into the live timeline when
// forward pagination has caught up and the top visible event exists in live.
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
		return false
	}
	var liveSrc chatTimelineSource
	v.host.chatStore().WithRLock(func(st *state.Store) {
		liveSrc, _ = readRoomSourceLocked(st, roomID)
		liveSrc.Raw = slices.Clone(st.Timelines[roomID])
	})

	liveModel := v.buildModel(liveSrc)
	liveTopIdx := liveModel.IndexByEventID(topID)
	if liveTopIdx < 0 {
		return false
	}

	v.mu.Lock()
	v.focusedSession = 0
	v.restored = true
	v.lastStamp = stampFromSource(liveSrc)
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
	if v.host.chatRevSignal() != nil {
		v.host.chatRevSignal().Update(func(n uint64) uint64 { return n + 1 })
	}
	return true
}

// ScrollToBottomAndMarkRead smoothly scrolls to the live bottom (respecting
// ReduceMotion), exits any focused history view, and marks the room read.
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
					liveSrc.Raw = slices.Clone(tl)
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
		if v.host != nil && v.host.chatRevSignal() != nil {
			v.host.chatRevSignal().Update(func(n uint64) uint64 { return n + 1 })
		}
	} else {
		v.ScrollToEnd(animated, true)
	}

	if latest != nil {
		v.markRoomReadUpTo(roomID, latest, true)
	}
}

// focusedContinuesReading reports whether the focused history on screen holds
// roomID's read position or the unread divider, so scrolling it reads on from
// there instead of skipping past unread messages.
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

func (v *chatView) markRoomReadUpTo(roomID id.RoomID, msg *state.Message, atBottom bool) {
	if v.host == nil || v.host.chatStore() == nil || roomID == "" || msg == nil || msg.EventID == "" || v.host.previewFor(roomID) != nil {
		return
	}
	svc := v.host.chatLocalMatrix()
	if svc == nil || !svc.AdvanceReadPosition(context.Background(), roomID, msg, atBottom) {
		return
	}
	sig := v.host.chatRevSignal()
	if sig == nil {
		return
	}
	// The service posts its change notification for a later turn; notify now
	// so this commit clears the unread pill before it paints.
	bump := func() { sig.Update(func(n uint64) uint64 { return n + 1 }) }
	if cx := v.rootScope(nil); cx != nil {
		cx.Untrack(bump)
	} else {
		bump()
	}
}

func (v *chatView) setScrollAnchor(roomID id.RoomID, anchorID id.EventID, offset float32, immediate bool) bool {
	if v.host == nil || roomID == "" || v.host.previewFor(roomID) != nil {
		return false
	}
	if svc := v.host.chatLocalMatrix(); svc != nil {
		return svc.SetScrollAnchor(roomID, anchorID, offset, immediate)
	}
	return false
}

func (v *chatView) clearFocusedTimeline(roomID id.RoomID) bool {
	if v.host == nil || roomID == "" {
		return false
	}
	if svc := v.host.chatLocalMatrix(); svc != nil {
		return svc.ClearFocusedTimeline(roomID)
	}
	return false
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
	if v.host == nil || v.host.chatMatrix() == nil {
		return
	}
	v.host.chatMatrix().FlushReadPositionsAsync()
}

// SnapshotActiveAnchor records the active room's top-visible scroll anchor
// into state and queues it for persistence without blocking on SQLite I/O.
func (v *chatView) SnapshotActiveAnchor() {
	v.mu.Lock()
	rid := v.roomID
	v.mu.Unlock()
	if rid != "" {
		v.snapshotRoomAnchor(rid, true)
	}
}

// TopPosition returns the top-visible row index, its real persistable Matrix
// EventID (empty for pending rows), and sub-row pixel offset.
func (v *chatView) TopPosition() (index int, eventID id.EventID, offset core.Points, ok bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.layout.TopPosition(v.scrollY)
}

// Metrics returns the current (offsetY, contentH, viewportH).
func (v *chatView) Metrics() (offsetY, contentH, viewportH core.Points) {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.scrollY, v.layout.TotalHeight(), v.layout.viewportH
}

// EventIDAtPageY maps a page-space Y coordinate to the nearest selectable
// message EventID at that point in the timeline, along with the timeline-local
// Y and viewport height for edge auto-scrolling.
func (v *chatView) EventIDAtPageY(pageY core.Points) (evID id.EventID, localY, viewportH core.Points, ok bool) {
	box, hasBox := v.boxRef.Bounds()
	if !hasBox || box.Size.Height <= 0 {
		return "", 0, 0, false
	}
	localY = pageY - box.Origin.Y
	viewportH = box.Size.Height
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.model == nil || v.model.Len() == 0 {
		return "", localY, viewportH, true
	}
	clampedY := max(core.Points(0), min(localY, viewportH))
	idx := v.layout.IndexAtY(v.scrollY + clampedY)
	if idx < 0 {
		return "", localY, viewportH, true
	}
	return v.nearestSelectableEventLocked(idx), localY, viewportH, true
}

func (v *chatView) nearestSelectableEventLocked(idx int) id.EventID {
	n := v.model.Len()
	if idx < 0 || idx >= n {
		return ""
	}
	selectable := func(i int) id.EventID {
		if i < 0 || i >= n {
			return ""
		}
		if m := v.model.Rows[i].Msg; m != nil && m.EventID != "" && !m.IsStatus {
			return m.EventID
		}
		return ""
	}
	if ev := selectable(idx); ev != "" {
		return ev
	}
	for d := 1; idx-d >= 0 || idx+d < n; d++ {
		if ev := selectable(idx + d); ev != "" {
			return ev
		}
		if ev := selectable(idx - d); ev != "" {
			return ev
		}
	}
	return ""
}

// HasPin reports whether a programmatic scroll pin or animated jump is active.
func (v *chatView) HasPin() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.mode == chatModePinned || v.mode == chatModeAnimatingJump
}

// HasPendingScrollTo reports whether a programmatic scroll or layout sync is in flight.
func (v *chatView) HasPendingScrollTo() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.mode == chatModePinned || v.mode == chatModeAnimatingJump || v.needsSync
}

// IsFollowingBottom reports whether chatView is following the live timeline bottom.
func (v *chatView) IsFollowingBottom() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.isFollowBottomLocked()
}

// IsRestored reports whether initial room restoration has finished.
func (v *chatView) IsRestored() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.restored
}

// Mode returns the current mutually exclusive scroll state.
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
