// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"time"

	"github.com/nsgo-dev/nsgo/core"
)

// roomEnterDuration is how long a newly opened room's header title and
// timeline take to fade in on split-pane layouts.
const roomEnterDuration = 180 * time.Millisecond

// roomEnterRise is how far below its place the timeline starts.
const roomEnterRise core.Points = 8

// roomEnterMotion fades in the room the chat pane switches to: the header
// title fades in, and the timeline fades in as it rises roomEnterRise into
// place. The composer stays put, so typing can start at once. Single-pane
// layouts slide the whole chat in instead, so they skip it, as does reduced
// motion.
type roomEnterMotion struct {
	motion *core.Motion
}

func (a *App) newRoomEnterMotion(cx *core.Scope) roomEnterMotion {
	m := core.NewMotion(cx, nil)
	prev := core.Untracked(cx, a.selectedRoom.Get)
	var run *core.AnimationRun
	cx.Effect(func() {
		rid := a.selectedRoom.Get()
		cx.Untrack(func() {
			if rid == prev {
				return
			}
			prev = rid
			if run != nil {
				run.Stop()
				run = nil
			}
			if rid == "" || a.isSinglePane() {
				m.Value(core.MotionOpacity).Set(1)
				m.Value(core.MotionTranslateY).Set(0)
				return
			}
			run = m.Play(core.MotionSpec{
				Tracks: []core.MotionTrack{
					{Channel: core.MotionOpacity, Stops: core.Stops(0, 1)},
					{Channel: core.MotionTranslateY, Stops: core.Stops(float64(uiPt(roomEnterRise)), 0)},
				},
				Timing: core.KeyframeTiming{
					Duration: roomEnterDuration,
					Easing:   core.BezierEasing(snappyCurve),
				},
			}, nil)
		})
	})
	return roomEnterMotion{motion: m}
}

// titleStyle is the animated style of the header's title.
func (m roomEnterMotion) titleStyle() *core.AnimatedStyle {
	if m.motion == nil {
		return nil
	}
	return &core.AnimatedStyle{Opacity: m.motion.Value(core.MotionOpacity)}
}

// timelineStyle is the animated style of the timeline's scroll view.
func (m roomEnterMotion) timelineStyle() *core.AnimatedStyle {
	if m.motion == nil {
		return nil
	}
	return m.motion.Style()
}
