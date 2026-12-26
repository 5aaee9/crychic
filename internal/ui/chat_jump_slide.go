// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"math"
	"time"

	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/id"
)

// jumpSlideEaseOutQuint is a fast-out quintic cubic Bézier curve for far jump
// cross-slides.
var jumpSlideEaseOutQuint = core.Curve{X1: 0.23, Y1: 1, X2: 0.32, Y2: 1}

const (
	chatJumpSlideMinDuration = 300 * time.Millisecond
	chatJumpSlideMaxDuration = 1300 * time.Millisecond
)

// chatGhostGroup holds an immutable snapshot of one departing message group
// rendered in the ghost overlay while a far scroll-to-bottom jump slides in.
type chatGhostGroup struct {
	Key       string
	HasAvatar bool
	Head      chatHeadSnapshot
	Rows      []chatRowSnapshot
}

// chatGhostSnapshot captures the viewport rows that were visible just before an
// instant far jump so they can slide out while the destination viewport slides in.
type chatGhostSnapshot struct {
	Seq       uint64
	Active    bool
	Dir       int // +1 scrolling down (to newer), -1 scrolling up (to older)
	TopY      core.Points
	ViewportH core.Points
	Groups    []chatGhostGroup
}

// chatJumpSlide drives dual-layer cross-slide animations for far jumps
// (> chatMaxAnimatedScreens or detached /context switches): the real scroll
// view teleports to the destination while the departing viewport slides out
// and the incoming rows slide into place on the platform's native animation
// thread.
type chatJumpSlide struct {
	cx        *core.Scope
	incomingY *core.AnimatedValue
	ghostY    *core.AnimatedValue
	ghostSig  *core.Signal[chatGhostSnapshot]
	seq       uint64
}

func newChatJumpSlide(cx *core.Scope) *chatJumpSlide {
	s := &chatJumpSlide{
		cx:        cx,
		incomingY: core.NewAnimatedValue(cx, 0),
		ghostY:    core.NewAnimatedValue(cx, 0),
		ghostSig: core.NewSignalFunc(cx, chatGhostSnapshot{}, func(a, b chatGhostSnapshot) bool {
			return a.Active == b.Active && a.Seq == b.Seq
		}),
	}
	// Run StartAnimation from an Effect owned by cx (the long-lived chat pane
	// scope) rather than from the caller's scope (e.g. a "Go to bottom" pill's
	// OnPress scope that disposes immediately when the pill hides). Effect
	// re-runs and scope disposal also stop any prior AnimationRun automatically.
	cx.Effect(func() {
		snap := s.ghostSig.Get()
		cx.Untrack(func() {
			if !snap.Active || snap.ViewportH <= 0 || len(snap.Groups) == 0 {
				s.ghostY.Set(0)
				s.incomingY.Set(0)
				return
			}
			seq := snap.Seq
			scrollLen := float64(snap.ViewportH)
			dur := chatJumpSlideDuration(snap.ViewportH, snap.ViewportH)
			incomingStart, ghostEnd := scrollLen, -scrollLen
			if snap.Dir < 0 {
				incomingStart, ghostEnd = -scrollLen, scrollLen
			}
			s.ghostY.Set(0)
			s.incomingY.Set(incomingStart)
			cfg := core.TimingConfig{
				Duration: dur,
				Easing:   core.BezierEasing(jumpSlideEaseOutQuint),
			}
			cx.StartAnimation(core.Parallel(
				core.Timing(s.ghostY, ghostEnd, cfg),
				core.Timing(s.incomingY, 0, cfg),
			), func(bool) {
				if s.ghostSig.GetUntracked().Seq == seq {
					s.ghostSig.Set(chatGhostSnapshot{})
				}
			})
		})
	})
	return s
}

func chatJumpSlideDuration(scrollLen, viewportH core.Points) time.Duration {
	if viewportH <= 0 {
		return chatJumpSlideMinDuration
	}
	ms := (float64(scrollLen/viewportH) + 1.0) * 200.0
	d := time.Duration(ms) * time.Millisecond
	if d < chatJumpSlideMinDuration {
		return chatJumpSlideMinDuration
	}
	if d > chatJumpSlideMaxDuration {
		return chatJumpSlideMaxDuration
	}
	return d
}

func (s *chatJumpSlide) start(snap chatGhostSnapshot) {
	if s == nil || s.cx == nil || s.cx.Disposed() || !snap.Active || snap.ViewportH <= 0 || len(snap.Groups) == 0 {
		return
	}
	if core.Untracked(s.cx, s.cx.Env().ReduceMotion) {
		return
	}
	s.seq++
	snap.Seq = s.seq
	s.cx.Untrack(func() {
		s.ghostSig.Set(snap)
	})
}

func (s *chatJumpSlide) cancel() {
	if s == nil || s.cx == nil || s.cx.Disposed() {
		return
	}
	s.cx.Untrack(func() {
		if s.ghostSig.GetUntracked().Active {
			s.ghostSig.Set(chatGhostSnapshot{})
		}
	})
}

func (s *chatJumpSlide) active() bool {
	return s != nil && s.ghostSig != nil && s.ghostSig.GetUntracked().Active
}

// captureJumpGhostLocked snapshots the currently visible rows so they can
// slide out as a ghost overlay after an instant jump in direction dir
// (+1 down toward newer messages, -1 up toward older messages).
func (v *chatView) captureJumpGhostLocked(dir int) chatGhostSnapshot {
	if v.jumpSlide == nil || v.bindCx == nil || !v.restored || v.model.Len() == 0 || v.layout.viewportH <= 0 || !v.hasPlatformScroll {
		return chatGhostSnapshot{}
	}
	if dir >= 0 {
		dir = 1
	} else {
		dir = -1
	}
	m := v.model
	n := m.Len()
	first := v.layout.IndexAtY(v.scrollY)
	last := min(n-1, v.layout.IndexAtY(v.scrollY+v.layout.viewportH))
	if first < 0 || last < first {
		return chatGhostSnapshot{}
	}

	var groups []chatWindowGroup
	for i := first; i <= last; i++ {
		row := m.Rows[i]
		if gn := len(groups); gn > 0 && row.Kind == chatRowMessage && groups[gn-1].HeadIdx == row.GroupHead {
			groups[gn-1].RowIndices = append(groups[gn-1].RowIndices, i)
			continue
		}
		groups = append(groups, chatWindowGroup{
			HeadIdx:    row.GroupHead,
			RowIndices: []int{i},
		})
	}

	ghostGroups := make([]chatGhostGroup, len(groups))
	for gi, g := range groups {
		hasAvatar := g.HeadIdx >= 0 && g.HeadIdx < n
		rows := make([]chatRowSnapshot, len(g.RowIndices))
		for ri, idx := range g.RowIndices {
			rows[ri] = v.rowSnapshotLocked(m, m.Rows[idx])
		}
		var head chatHeadSnapshot
		if hasAvatar {
			head = snapshotChatHead(m.Rows[g.HeadIdx])
		}
		key := m.Rows[g.RowIndices[0]].Key
		if hasAvatar {
			key = m.Rows[g.HeadIdx].Key
		}
		ghostGroups[gi] = chatGhostGroup{
			Key:       key,
			HasAvatar: hasAvatar,
			Head:      head,
			Rows:      rows,
		}
	}

	return chatGhostSnapshot{
		Active:    true,
		Dir:       dir,
		TopY:      v.layout.OffsetAt(first) - v.scrollY,
		ViewportH: v.layout.viewportH,
		Groups:    ghostGroups,
	}
}

// captureFarJumpGhostLocked captures a directional ghost snapshot when an
// animated jump was downgraded from native scrolling because the target is
// more than chatMaxAnimatedScreens away.
func (v *chatView) captureFarJumpGhostLocked(target core.Points, wantAnimated, nativeAnim bool) chatGhostSnapshot {
	if !wantAnimated || nativeAnim || v.layout.viewportH <= 0 {
		return chatGhostSnapshot{}
	}
	delta := target - v.scrollY
	if core.Points(math.Abs(float64(delta))) <= v.layout.viewportH*chatMaxAnimatedScreens {
		return chatGhostSnapshot{}
	}
	dir := 1
	if delta < 0 {
		dir = -1
	}
	return v.captureJumpGhostLocked(dir)
}

func chatRowTimestamp(r chatRow) time.Time {
	if r.Msg != nil {
		return r.Msg.Timestamp
	}
	if r.ReadMsg != nil {
		return r.ReadMsg.Timestamp
	}
	if len(r.StatusItems) > 0 && r.StatusItems[0] != nil {
		return r.StatusItems[0].Timestamp
	}
	return time.Time{}
}

// jumpDirectionToRowLocked returns +1 when target lies chronologically after
// the current viewport (slide down) or -1 when it lies before (slide up).
func (v *chatView) jumpDirectionToRowLocked(target chatRow) int {
	targetTS := chatRowTimestamp(target)
	if v.model == nil || v.model.Len() == 0 || targetTS.IsZero() {
		return 1
	}
	first := v.layout.IndexAtY(v.scrollY)
	last := min(v.model.Len()-1, v.layout.IndexAtY(v.scrollY+max(v.layout.viewportH, 1)))
	if first < 0 {
		return 1
	}
	for i := first; i <= last; i++ {
		if curTS := chatRowTimestamp(v.model.Rows[i]); !curTS.IsZero() {
			if targetTS.Before(curTS) {
				return -1
			}
			return 1
		}
	}
	return 1
}

func (v *chatView) finishPinScroll(
	prof *chatTraceMonitor,
	caller string,
	roomID id.RoomID,
	targetY core.Points,
	moved, nativeAnim, ok bool,
	ghostSnap chatGhostSnapshot,
	extra map[string]any,
) {
	if !ghostSnap.Active && moved {
		v.cancelJumpSlide()
	}
	if !nativeAnim {
		v.publishWindow()
	} else {
		v.syncAwayFromBottom()
	}
	if ok {
		v.applyScrollTo(prof, caller, roomID, targetY, nativeAnim, true, extra)
	}
	if ghostSnap.Active {
		v.startJumpSlide(ghostSnap)
	}
}

func (v *chatView) startJumpSlide(snap chatGhostSnapshot) {
	if v == nil || !snap.Active {
		return
	}
	v.mu.Lock()
	s := v.jumpSlide
	v.mu.Unlock()
	if s != nil {
		s.start(snap)
	}
}

func (v *chatView) cancelJumpSlide() {
	if v == nil {
		return
	}
	v.mu.Lock()
	s := v.jumpSlide
	v.mu.Unlock()
	if s != nil {
		s.cancel()
	}
}

// rowsAnimatedStyle translates the incoming rows during a far jump slide
// while keeping core.Scroll itself fixed in the viewport for input events.
func (v *chatView) rowsAnimatedStyle() *core.AnimatedStyle {
	if v == nil || v.jumpSlide == nil {
		return nil
	}
	return &core.AnimatedStyle{TranslateY: v.jumpSlide.incomingY}
}

// chatJumpGhostOverlay renders the departing viewport rows above the timeline
// while a far scroll-to-bottom jump cross-slides into place.
func (a *App) chatJumpGhostOverlay(cx *core.Scope, highlighter textview.Highlighter) core.Node {
	if a.chatView == nil || a.chatView.jumpSlide == nil {
		return nil
	}
	slide := a.chatView.jumpSlide
	return core.Each(
		func() []chatGhostSnapshot {
			snap := slide.ghostSig.Get()
			if !snap.Active {
				return nil
			}
			return []chatGhostSnapshot{snap}
		},
		func(snap chatGhostSnapshot) uint64 { return snap.Seq },
		func(overlayCx *core.Scope, snapFn func() chatGhostSnapshot, _ func() int) core.Node {
			snap := snapFn()
			groupNodes := make([]core.Node, len(snap.Groups))
			for gi, g := range snap.Groups {
				groupNodes[gi] = a.chatGhostMessageGroup(overlayCx, g, gi == 0 && snap.TopY < 0, snap.TopY, highlighter)
			}
			return core.View{
				TestID:        "chat-jump-ghost-overlay",
				PointerEvents: core.PointerEventsNone,
				Style: core.Style{
					Position: core.Absolute,
					Top:      core.Pt(0),
					Left:     core.Pt(0),
					Right:    core.Pt(0),
					Height:   core.Pt(snap.ViewportH),
					Overflow: core.Hidden,
					Animated: &core.AnimatedStyle{TranslateY: slide.ghostY},
				},
				Children: []core.Node{
					core.View{
						StyleFunc: func() core.Style {
							return core.Style{
								Position:   core.Absolute,
								Top:        core.Pt(snap.TopY),
								Left:       core.Pt(0),
								Right:      core.Pt(0),
								Direction:  core.Column,
								FontFamily: a.effectiveChatFontFamily(),
							}
						},
						Children: groupNodes,
					},
				},
			}
		},
	)
}

func (a *App) chatGhostMessageGroup(
	cx *core.Scope,
	g chatGhostGroup,
	pinStickyAvatar bool,
	topY core.Points,
	highlighter textview.Highlighter,
) core.Node {
	_, initPadTop := messageRowHeadSpacing(a.chatMessageGroupGapPt())
	headBodyY := core.NewSignal(cx, initPadTop)
	avatarTop := func() core.Points {
		marginTop, _ := a.messageRowHeadSpacing()
		natural := marginTop + headBodyY.Get() + uiPt(messageAvatarMarginTop)
		if pinStickyAvatar {
			return max(natural, -topY+uiPt(chatAvatarStickyInset))
		}
		return natural
	}
	head := g.Head
	headFn := func() chatHeadSnapshot { return head }
	rowNodes := make([]core.Node, len(g.Rows))
	for i, rowSnap := range g.Rows {
		snap := rowSnap
		rowSlot := &chatRowSlot{
			viewportW: a.chatView.viewportWidth,
			sig:       core.NewSignalFunc(cx, snap, chatRowSnapshotEqual),
		}
		onHeadBodyLayout := func(y core.Points) {
			if snap.Key != head.HeadKey {
				return
			}
			if headBodyY.GetUntracked() != y {
				headBodyY.Set(y)
			}
		}
		rowNodes[i] = core.View{
			Style: core.Style{
				Width:      core.Pct(100),
				FlexShrink: core.NoShrink,
			},
			Children: []core.Node{
				a.messageRow(cx, rowSlot, highlighter, onHeadBodyLayout),
			},
		}
	}
	children := rowNodes
	if g.HasAvatar {
		children = append(children, a.messageGroupAvatarGutter(cx, avatarTop, a.chatTimelinePadLeft, "", headFn))
	}
	return core.View{
		Style: core.Style{
			Width:      core.Pct(100),
			FlexShrink: core.NoShrink,
			Position:   core.Relative,
		},
		Children: children,
	}
}
