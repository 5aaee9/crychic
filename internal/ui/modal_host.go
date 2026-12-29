// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"

	"crychic/internal/locales"
)

type presentedModal struct {
	id      uint64
	key     string
	open    *core.Signal[bool]
	payload *core.Signal[any]
	render  func(cx *core.Scope, open func() bool, payload func() any, dismiss func(), onClosed func()) core.Node
}

// modalHost keeps each dialog mounted until its closing transition finishes.
type modalHost struct {
	cx      *core.Scope
	nextID  uint64
	entries *core.Signal[[]*presentedModal]
}

var modalHostKey = core.NewKey[*modalHost]("crychic.modal-host", nil)

func newModalHost(cx *core.Scope) *modalHost {
	return &modalHost{
		cx:      cx,
		entries: core.NewSignalFunc(cx, []*presentedModal(nil), slices.Equal[[]*presentedModal]),
	}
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
	presentModalOn(a.modalHost, key, initial, build)
}

func presentModalOn[T any](h *modalHost, key string, initial T, build func(cx *core.Scope, open func() bool, value func() T, dismiss func(), onClosed func()) core.Node) {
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
	return a.modalHost.hasOpen(key) || a.rootModalHost.hasOpen(key)
}

func (a *App) dismissModal(key string) {
	a.modalHost.dismiss(key)
	a.rootModalHost.dismiss(key)
}

func bindLazyModal(a *App, cx *core.Scope, key string, open func() bool, build func(cx *core.Scope, onClosed func()) core.Node) {
	bindLazyModalOn(a.modalHost, cx, key, open, build)
}

func bindLazyRootModal(a *App, cx *core.Scope, key string, open func() bool, build func(cx *core.Scope, onClosed func()) core.Node) {
	bindLazyModalOn(a.rootModalHost, cx, key, open, build)
}

// The dialog owns its open signal. Keep its scope alive through exit until
// onClosed fires, so a reversal can reuse the same controller.
func bindLazyModalOn(h *modalHost, cx *core.Scope, key string, open func() bool, build func(cx *core.Scope, onClosed func()) core.Node) {
	cx.Effect(func() {
		if !open() {
			cx.Untrack(func() { h.dismiss(key) })
			return
		}
		cx.Untrack(func() {
			presentModalOn(h, key, struct{}{}, func(modalCx *core.Scope, _ func() bool, _ func() struct{}, _ func(), onClosed func()) core.Node {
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

// actionPopupCtl exposes the shared lifecycle state owned by presentActionPopup
// so confirmation and async-form dialogs do not duplicate busy/error signals,
// busy-guarded dismissal, or goroutine-to-UI posting.
type actionPopupCtl[T any] struct {
	Cx      *core.Scope
	Target  func() T
	Busy    *core.Signal[bool]
	ErrText *core.Signal[string]
	Dismiss func()
	Submit  func()
	Run     func(timeout time.Duration, work func(ctx context.Context) error, onDone func(err error))
}

type actionPopupSpec struct {
	Title           func() string
	Width           core.Points
	Padding         core.Edges
	Gap             core.Points
	Body            []core.Node
	OwnError        bool
	AllowCloseBusy  bool
	CancelLabel     func() string
	CancelTestID    string
	DisableCancel   bool
	ConfirmLabel    func() string
	ConfirmStyle    adwButtonKind
	ConfirmTestID   string
	ConfirmDisabled func() bool
	ConfirmBusy     func() bool
	Timeout         time.Duration
	Prepare         func() (work func(ctx context.Context) error, onSuccess func())
	OnError         func(err error) bool
	OnDismiss       func()
	Footer          []core.Node
}

// presentActionPopup mounts a standard confirmation or async-action dialog on
// modalHost, owning busy/errText signals, busy-guarded dismissal, padded body +
// inlineError chrome, async execution with cx.Post/Disposed safety, and the
// Cancel + Confirm footer buttons.
func presentActionPopup[T any](
	a *App,
	key string,
	initial T,
	build func(ctl *actionPopupCtl[T]) actionPopupSpec,
) {
	presentPopup(a, key, initial, func(cx *core.Scope, target func() T, dismiss func()) adwPopupSpec {
		busy := core.NewSignal(cx, false)
		errText := core.NewSignal(cx, "")
		var reqSeq uint64
		var spec actionPopupSpec

		first := true
		cx.Effect(func() {
			_ = target()
			if first {
				first = false
				return
			}
			cx.Untrack(func() { errText.Set("") })
		})

		busyFn := func() bool {
			if spec.ConfirmBusy != nil {
				return spec.ConfirmBusy()
			}
			return busy.Get()
		}

		closeDialog := func() {
			if !spec.AllowCloseBusy && busyFn() {
				return
			}
			reqSeq++
			if spec.OnDismiss != nil {
				spec.OnDismiss()
			}
			dismiss()
		}

		runAsync := func(timeout time.Duration, work func(ctx context.Context) error, onDone func(err error)) {
			if busy.Get() {
				return
			}
			reqSeq++
			seq := reqSeq
			busy.Set(true)
			errText.Set("")
			go func() {
				ctx := context.Background()
				var cancel context.CancelFunc
				if timeout > 0 {
					ctx, cancel = context.WithTimeout(ctx, timeout)
					defer cancel()
				}
				err := work(ctx)
				cx.Post(func() {
					if cx.Disposed() || seq != reqSeq {
						return
					}
					busy.Set(false)
					onDone(err)
				})
			}()
		}

		var submit func()
		ctl := &actionPopupCtl[T]{
			Cx:      cx,
			Target:  target,
			Busy:    busy,
			ErrText: errText,
			Dismiss: closeDialog,
			Submit:  func() { submit() },
			Run:     runAsync,
		}
		spec = build(ctl)

		submit = func() {
			if busyFn() || spec.Prepare == nil {
				return
			}
			errText.Set("")
			work, onSuccess := spec.Prepare()
			if work == nil {
				return
			}
			runAsync(spec.Timeout, work, func(err error) {
				if err != nil {
					if spec.OnError != nil && spec.OnError(err) {
						return
					}
					errText.Set(a.inlineMatrixError(locales.For(cx), err))
					return
				}
				dismiss()
				if onSuccess != nil {
					onSuccess()
				}
			})
		}

		width := spec.Width
		if width == 0 {
			width = uiPt(400)
		}
		pad := spec.Padding
		if pad == (core.Edges{}) {
			pad = core.All(uiPt(16))
		}
		gap := spec.Gap
		if gap == 0 {
			gap = uiPt(10)
		}
		bodyChildren := make([]core.Node, 0, len(spec.Body)+1)
		bodyChildren = append(bodyChildren, spec.Body...)
		if !spec.OwnError {
			bodyChildren = append(bodyChildren, a.inlineError(errText))
		}

		footer := spec.Footer
		if footer == nil {
			cancelLabel := spec.CancelLabel
			if cancelLabel == nil {
				cancelLabel = func() string { return locales.CommonCancel(cx) }
			}
			var cancelBtn core.Node
			if spec.DisableCancel {
				cancelBtn = a.adwCompactButtonDisabled(cx, cancelLabel, adwButtonRegular, busyFn, closeDialog)
			} else {
				cancelBtn = a.adwCompactButton(cx, cancelLabel, adwButtonRegular, closeDialog)
			}
			if spec.CancelTestID != "" {
				cancelBtn = withTestID(cancelBtn, spec.CancelTestID)
			}
			confirmBtn := a.adwCompactButtonBusy(cx, spec.ConfirmLabel, spec.ConfirmStyle, spec.ConfirmDisabled, busyFn, submit)
			if spec.ConfirmTestID != "" {
				confirmBtn = withTestID(confirmBtn, spec.ConfirmTestID)
			}
			footer = []core.Node{cancelBtn, confirmBtn}
		}

		return adwPopupSpec{
			OnOpenChange: func(open bool, _ base.Reason) {
				if !open {
					closeDialog()
				}
			},
			TitleFunc: spec.Title,
			Width:     width,
			Body: []core.Node{
				core.View{
					Style:    core.Style{Direction: core.Column, Padding: pad, Gap: gap},
					Children: bodyChildren,
				},
			},
			Footer: footer,
		}
	})
}
