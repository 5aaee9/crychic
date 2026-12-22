// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"maps"

	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/id"
)

// messageSelection holds the selected messages and the press or drag that is
// selecting them. The zero value, before the interface starts, selects
// nothing. UI thread only.
type messageSelection struct {
	msgs *core.Signal[map[id.EventID]bool]
	on   *core.Signal[bool]

	anchor id.EventID
	// downAnchor is the message a left press began on, and pendingAnchor the
	// same message once the pointer left it with the button held.
	downAnchor    id.EventID
	pendingAnchor id.EventID

	dragActive bool
	// dragValue is whether the drag selects or deselects the rows it crosses,
	// on top of dragBase, the selection it started from.
	dragValue bool
	dragBase  map[id.EventID]bool

	scrollSpeed core.Points
	// scrollGen invalidates the scheduled ticks of an ended auto-scroll.
	scrollGen uint64
}

func newMessageSelection(cx *core.Scope) messageSelection {
	return messageSelection{
		msgs: core.NewSignalFunc(cx, map[id.EventID]bool(nil), nil),
		on:   core.NewSignal(cx, false),
	}
}

func (s *messageSelection) started() bool { return s.msgs != nil }

func (s *messageSelection) active() bool { return s.on != nil && s.on.Get() }

func (s *messageSelection) activeUntracked() bool { return s.on != nil && s.on.GetUntracked() }

func (s *messageSelection) contains(evID id.EventID) bool {
	return evID != "" && s.msgs != nil && s.msgs.Get()[evID]
}

func (s *messageSelection) count() int {
	if s.msgs == nil {
		return 0
	}
	return len(s.msgs.Get())
}

// messagesUntracked returns the selected messages; callers must not change
// the map.
func (s *messageSelection) messagesUntracked() map[id.EventID]bool {
	if s.msgs == nil {
		return nil
	}
	return s.msgs.GetUntracked()
}

func (s *messageSelection) dragging() bool { return s.dragActive }

func (s *messageSelection) dragAnchor() id.EventID { return s.anchor }

func (s *messageSelection) set(next map[id.EventID]bool) {
	s.msgs.Set(next)
	s.on.Set(len(next) > 0)
}

// clear drops the selection and ends any press, drag and auto-scroll.
func (s *messageSelection) clear() {
	s.anchor = ""
	s.clearPress()
	s.dragActive = false
	s.dragValue = false
	s.dragBase = nil
	s.stopScroll()
	if len(s.messagesUntracked()) > 0 {
		s.set(nil)
	} else if s.activeUntracked() {
		s.on.Set(false)
	}
}

// toggle selects or deselects evID and reports whether any message stays
// selected; the caller clears the selection when none does.
func (s *messageSelection) toggle(evID id.EventID) bool {
	s.dragActive = false
	s.dragBase = nil
	next := maps.Clone(s.messagesUntracked())
	if next[evID] {
		delete(next, evID)
	} else {
		if next == nil {
			next = make(map[id.EventID]bool, 1)
		}
		next[evID] = true
		s.anchor = evID
	}
	if len(next) == 0 {
		return false
	}
	s.set(next)
	return true
}

// start selects evID alone.
func (s *messageSelection) start(evID id.EventID) {
	s.anchor = evID
	s.dragActive = false
	s.dragBase = nil
	s.set(map[id.EventID]bool{evID: true})
}

func (s *messageSelection) press(evID id.EventID) {
	s.downAnchor = evID
	s.pendingAnchor = ""
}

func (s *messageSelection) clearPress() {
	s.downAnchor = ""
	s.pendingAnchor = ""
}

// leavePressed arms a drag once the pointer leaves the message it pressed.
func (s *messageSelection) leavePressed(evID id.EventID) {
	if s.downAnchor == evID {
		s.pendingAnchor = evID
	}
}

// armedAnchor returns the message a drag onto evID would start from, or ""
// when no drag is armed.
func (s *messageSelection) armedAnchor(evID id.EventID) id.EventID {
	if s.dragActive || s.downAnchor != s.pendingAnchor || evID == s.pendingAnchor {
		return ""
	}
	return s.pendingAnchor
}

// startArmedDrag starts the armed drag, which selects the rows it crosses.
func (s *messageSelection) startArmedDrag() {
	s.anchor = s.pendingAnchor
	s.clearPress()
	s.dragActive = true
	s.dragValue = true
	s.dragBase = nil
}

// beginDrag starts a drag on evID in selection mode, which gives the rows it
// crosses the state evID turns to.
func (s *messageSelection) beginDrag(evID id.EventID) {
	base := maps.Clone(s.messagesUntracked())
	s.anchor = evID
	s.dragActive = true
	s.dragValue = !base[evID]
	s.dragBase = base
}

// dragOver applies the drag to the messages between its anchor and the
// pointer.
func (s *messageSelection) dragOver(rangeIDs []id.EventID) {
	next := make(map[id.EventID]bool, len(s.dragBase)+len(rangeIDs))
	maps.Copy(next, s.dragBase)
	for _, eid := range rangeIDs {
		if s.dragValue {
			next[eid] = true
		} else {
			delete(next, eid)
		}
	}
	if maps.Equal(s.messagesUntracked(), next) {
		return
	}
	s.msgs.Set(next)
	if len(next) > 0 {
		s.on.Set(true)
	}
}

// endDrag ends the press, drag and auto-scroll, keeping what is selected.
func (s *messageSelection) endDrag() {
	s.clearPress()
	s.dragActive = false
	s.dragBase = nil
	s.stopScroll()
}

// scrollAt sets the auto-scroll speed. When that starts an auto-scroll, it
// returns the generation its ticks pass to scrollStep.
func (s *messageSelection) scrollAt(speed core.Points) (gen uint64, started bool) {
	started = s.scrollSpeed == 0
	s.scrollSpeed = speed
	if started {
		s.scrollGen++
	}
	return s.scrollGen, started
}

// scrollStep returns how far a tick of auto-scroll gen moves the timeline,
// and false once that auto-scroll ended.
func (s *messageSelection) scrollStep(gen uint64) (core.Points, bool) {
	if s.scrollGen != gen || !s.dragActive || s.scrollSpeed == 0 {
		return 0, false
	}
	return s.scrollSpeed, true
}

func (s *messageSelection) stopScroll() {
	if s.scrollSpeed != 0 {
		s.scrollSpeed = 0
		s.scrollGen++
	}
}
