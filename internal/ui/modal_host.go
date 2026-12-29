// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
)

type presentedModal struct {
	id      uint64
	key     string
	open    *core.Signal[bool]
	payload *core.Signal[any]
	render  func(cx *core.Scope, open func() bool, payload func() any, dismiss func(), onClosed func()) core.Node
}

// modalHost owns dynamically presented account-scoped modals so each dialog
// mounts only while open (plus its closing transition), disposes its scope and
// local signals automatically on close, and requires no dedicated signal field
// on App.
type modalHost struct {
	cx      *core.Scope
	nextID  uint64
	entries *core.Signal[[]*presentedModal]
}

var modalHostKey = core.NewKey[*modalHost]("crychic.modal-host", nil)

func newModalHost(cx *core.Scope) *modalHost {
	h := &modalHost{
		cx:      cx,
		entries: core.NewSignalFunc(cx, []*presentedModal(nil), slices.Equal[[]*presentedModal]),
	}
	modalHostKey.Provide(cx, h)
	return h
}

func (h *modalHost) Node(cx *core.Scope) core.Node {
	if h == nil {
		return core.Group{}
	}
	return core.Each(
		h.entries.Get,
		func(entry *presentedModal) uint64 { return entry.id },
		func(itemCx *core.Scope, item func() *presentedModal, _ func() int) core.Node {
			entry := core.Untracked(itemCx, item)
			dismiss := func() { entry.open.Set(false) }
			onClosed := func() { h.remove(entry.id) }
			return entry.render(itemCx, entry.open.Get, entry.payload.Get, dismiss, onClosed)
		},
	)
}

func (h *modalHost) findByKey(key string) *presentedModal {
	if h == nil || key == "" {
		return nil
	}
	for _, entry := range h.entries.GetUntracked() {
		if entry.key == key {
			return entry
		}
	}
	return nil
}

func (h *modalHost) hasOpen(key string) bool {
	if h == nil || key == "" {
		return false
	}
	for _, entry := range h.entries.Get() {
		if entry.key == key {
			return entry.open.Get()
		}
	}
	return false
}

func (h *modalHost) dismiss(key string) {
	if entry := h.findByKey(key); entry != nil {
		entry.open.Set(false)
	}
}

func (h *modalHost) remove(id uint64) {
	if h == nil {
		return
	}
	cur := h.entries.GetUntracked()
	idx := slices.IndexFunc(cur, func(e *presentedModal) bool { return e.id == id })
	if idx < 0 {
		return
	}
	// Do not remove if the entry was reopened before onClosed fired.
	if cur[idx].open.GetUntracked() {
		return
	}
	h.entries.Set(slices.Concat(cur[:idx], cur[idx+1:]))
}

func presentModal[T any](a *App, key string, initial T, build func(cx *core.Scope, open func() bool, value func() T, dismiss func(), onClosed func()) core.Node) {
	h := a.modalHost
	if h == nil || h.cx == nil || h.cx.Disposed() {
		return
	}
	cur := h.entries.GetUntracked()
	if idx := slices.IndexFunc(cur, func(e *presentedModal) bool { return key != "" && e.key == key }); idx >= 0 {
		// Reuse an active or exiting entry so reopening during exit reverses
		// adwPopup's closing transition without remounting the dialog body.
		cur[idx].payload.Set(initial)
		cur[idx].open.Set(true)
		return
	}
	h.nextID++
	entry := &presentedModal{
		id:      h.nextID,
		key:     key,
		open:    core.NewSignal(h.cx, true),
		payload: core.NewSignal[any](h.cx, initial),
		render: func(cx *core.Scope, open func() bool, payload func() any, dismiss func(), onClosed func()) core.Node {
			typed := func() T {
				v, _ := payload().(T)
				return v
			}
			return build(cx, open, typed, dismiss, onClosed)
		},
	}
	h.entries.Set(slices.Concat(cur, []*presentedModal{entry}))
}

func presentPopup[T any](a *App, key string, initial T, build func(cx *core.Scope, value func() T, dismiss func()) adwPopupSpec) {
	presentModal(a, key, initial, func(cx *core.Scope, open func() bool, value func() T, dismiss func(), onClosed func()) core.Node {
		spec := build(cx, value, dismiss)
		spec.Open = open
		userOnOpenChange := spec.OnOpenChange
		spec.OnOpenChange = func(next bool, reason base.Reason) {
			if userOnOpenChange != nil {
				userOnOpenChange(next, reason)
				return
			}
			if !next {
				dismiss()
			}
		}
		userOnClosed := spec.OnClosed
		spec.OnClosed = func() {
			if userOnClosed != nil {
				userOnClosed()
			}
			onClosed()
		}
		return a.adwPopup(cx, spec)
	})
}

func presentPopupWithLoading[T any](
	a *App,
	key string,
	initial T,
	build func(cx *core.Scope, open func() bool, value func() T, dismiss func()) (adwPopupSpec, loadingOverlaySpec),
) {
	presentModal(a, key, initial, func(cx *core.Scope, open func() bool, value func() T, dismiss func(), onClosed func()) core.Node {
		spec, loadSpec := build(cx, open, value, dismiss)
		popupOpen := spec.Open
		if popupOpen == nil {
			popupOpen = func() bool {
				return open() && (loadSpec.When == nil || !loadSpec.When())
			}
		}
		popupShown := false
		cx.Effect(func() {
			isOpen := open()
			isPopupOpen := popupOpen()
			cx.Untrack(func() {
				if isPopupOpen {
					popupShown = true
					return
				}
				if !isOpen && !popupShown {
					onClosed()
				}
			})
		})
		spec.Open = popupOpen
		userOnOpenChange := spec.OnOpenChange
		spec.OnOpenChange = func(next bool, reason base.Reason) {
			if userOnOpenChange != nil {
				userOnOpenChange(next, reason)
				return
			}
			if !next {
				dismiss()
			}
		}
		userOnClosed := spec.OnClosed
		spec.OnClosed = func() {
			if userOnClosed != nil {
				userOnClosed()
			}
			onClosed()
		}
		if loadSpec.OnCancel == nil {
			loadSpec.OnCancel = dismiss
		}
		return a.modalWithLoading(cx, a.adwPopup(cx, spec), loadSpec)
	})
}

func (a *App) hasModal(key string) bool {
	return a.modalHost.hasOpen(key)
}

func (a *App) dismissModal(key string) {
	a.modalHost.dismiss(key)
}

// bindLazyModal mounts a dialog controller inside modalHost only while open()
// is true (plus its closing transition), disposing its entire scope (signals,
// effects, timers, highlighters, and fetchers) once onClosed fires.
func bindLazyModal(a *App, cx *core.Scope, key string, open func() bool, build func(cx *core.Scope, onClosed func()) core.Node) {
	cx.Effect(func() {
		if !open() {
			cx.Untrack(func() { a.dismissModal(key) })
			return
		}
		cx.Untrack(func() {
			presentModal(a, key, struct{}{}, func(modalCx *core.Scope, _ func() bool, _ func() struct{}, _ func(), onClosed func()) core.Node {
				return build(modalCx, onClosed)
			})
		})
	})
}

func modalPayload[T any](a *App, key string) (T, bool) {
	var zero T
	entry := a.modalHost.findByKey(key)
	if entry == nil || !entry.open.GetUntracked() {
		return zero, false
	}
	v, ok := entry.payload.GetUntracked().(T)
	return v, ok
}
