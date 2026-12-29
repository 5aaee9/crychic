// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"maps"
	"time"

	"github.com/nsgo-dev/nsgo/core"
)

// DragSelectController tracks a single sweep over keyed items on the UI thread.
// The caller owns the selection and supplies the ordered range for each hit.
type DragSelectController[K comparable] struct {
	pressedKey K
	pressed    bool
	armed      bool

	anchor   K
	dragging bool
	paintOn  bool
	base     map[K]bool

	scrollSpeed core.Points
	scrollGen   uint64
	cancelTick  func() bool
}

func (c *DragSelectController[K]) Press(key K) {
	if c.dragging {
		return
	}
	c.pressedKey = key
	c.pressed = true
	c.armed = false
}

func (c *DragSelectController[K]) ClearPress() {
	var zero K
	c.pressedKey = zero
	c.pressed = false
	c.armed = false
}

// A synthetic leave (for example, opening a modal) is not a sweep until
// the pointer enters a different item with the button still held.
func (c *DragSelectController[K]) LeavePressed(key K) {
	if c.pressed && c.pressedKey == key {
		c.armed = true
	}
}

func (c *DragSelectController[K]) ArmedAnchor(to K) (K, bool) {
	return c.pressedKey, c.armed && c.pressedKey != to
}

func (c *DragSelectController[K]) reset(anchor K) {
	c.EndDrag()
	c.anchor = anchor
}

func (c *DragSelectController[K]) beginArmedDrag(selected map[K]bool) {
	c.BeginDrag(c.pressedKey, selected)
}

func (c *DragSelectController[K]) BeginDrag(anchor K, selected map[K]bool) {
	c.reset(anchor)
	c.dragging = true
	c.paintOn = !selected[anchor]
	c.base = maps.Clone(selected)
}

func (c *DragSelectController[K]) Dragging() bool { return c.dragging }

func (c *DragSelectController[K]) Anchor() K { return c.anchor }

// Paint rebuilds from the initial selection so reversing direction restores
// every item that leaves the range, including previously selected items.
func (c *DragSelectController[K]) Paint(keys []K) map[K]bool {
	next := make(map[K]bool, len(c.base)+len(keys))
	maps.Copy(next, c.base)
	for _, key := range keys {
		if c.paintOn {
			next[key] = true
		} else {
			delete(next, key)
		}
	}
	return next
}

func (c *DragSelectController[K]) EndDrag() {
	c.ClearPress()
	c.dragging = false
	c.base = nil
	c.stopScroll()
}

// TouchMove rechecks the item under a stationary finger after each nudge.
// itemAt returns the raw local Y even outside the viewport so edge speed can increase.
func (c *DragSelectController[K]) TouchMove(pageY core.Points, lastPageY *core.Points,
	itemAt func(core.Points) (K, core.Points, core.Points, bool), paint func(K),
	updateEdge func(localY, viewportH core.Points, onTick func()),
) {
	if !c.dragging {
		c.stopScroll()
		return
	}
	*lastPageY = pageY
	key, localY, viewportH, ok := itemAt(pageY)
	if !ok {
		return
	}
	paint(key)
	updateEdge(localY, viewportH, func() {
		if !c.dragging {
			return
		}
		if next, _, _, ok := itemAt(*lastPageY); ok {
			paint(next)
		}
	})
}

func dragEdgeSpeed(localY, viewportH, scale core.Points) core.Points {
	if viewportH <= 0 {
		return 0
	}
	const (
		minStep  = 4
		maxStep  = 18
		maxRatio = 1.5 // Allow faster scrolling beyond the viewport.
	)
	margin := 48 * scale
	switch {
	case localY < margin:
		ratio := min((margin-localY)/margin, maxRatio)
		return -(minStep*scale + (maxStep-minStep)*scale*ratio)
	case localY > viewportH-margin:
		ratio := min((localY-(viewportH-margin))/margin, maxRatio)
		return minStep*scale + (maxStep-minStep)*scale*ratio
	default:
		return 0
	}
}

func (c *DragSelectController[K]) UpdateEdgeScroll(localY, viewportH, scale core.Points,
	after func(time.Duration, func()) func() bool, nudge func(core.Points), onTick func(),
) {
	speed := dragEdgeSpeed(localY, viewportH, scale)
	if !c.dragging || speed == 0 {
		c.stopScroll()
		return
	}
	gen, started := c.scrollAt(speed)
	if !started {
		return
	}
	const interval = 16 * time.Millisecond
	var tick func()
	tick = func() {
		step, ok := c.scrollStep(gen)
		if !ok {
			return
		}
		c.cancelTick = nil
		nudge(step)
		if onTick != nil && c.scrollGen == gen {
			onTick()
		}
		if c.scrollGen == gen {
			c.cancelTick = after(interval, tick)
		}
	}
	c.cancelTick = after(interval, tick)
}

func (c *DragSelectController[K]) scrollAt(speed core.Points) (gen uint64, started bool) {
	started = c.scrollSpeed == 0
	c.scrollSpeed = speed
	if started {
		c.scrollGen++
	}
	return c.scrollGen, started
}

func (c *DragSelectController[K]) scrollStep(gen uint64) (core.Points, bool) {
	if c.scrollGen != gen || !c.dragging || c.scrollSpeed == 0 {
		return 0, false
	}
	return c.scrollSpeed, true
}

func (c *DragSelectController[K]) stopScroll() {
	if c.scrollSpeed != 0 {
		c.scrollSpeed = 0
		c.scrollGen++
	}
	if c.cancelTick != nil {
		c.cancelTick()
		c.cancelTick = nil
	}
}
