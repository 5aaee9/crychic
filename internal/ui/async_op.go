// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"time"

	"github.com/nsgo-dev/nsgo/core"
)

// Child follows the running handler by default. Requests belong to their
// explicit parent even when the initiating button or menu disappears.
func newOpScope(parent *core.Scope) *core.Scope {
	var owner *core.Scope
	if parent != nil && !parent.Disposed() {
		parent.Run(func() { owner = parent.Child() })
	}
	return owner
}

// scopedOp owns one replaceable attempt on the UI goroutine. Only Work runs
// in the background; a cancelled attempt may already have posted its result.
type scopedOp struct {
	cx     *core.Scope
	cancel context.CancelFunc
	gen    uint64
}

func newScopedOp(cx *core.Scope) *scopedOp {
	op := &scopedOp{cx: cx}
	if cx != nil && !cx.Disposed() {
		cx.Run(func() { cx.Cleanup(op.Cancel) })
	}
	return op
}

func (op *scopedOp) Cancel() {
	if op == nil {
		return
	}
	op.gen++
	if op.cancel != nil {
		op.cancel()
		op.cancel = nil
	}
}

func (op *scopedOp) Active() bool { return op != nil && op.cancel != nil }

func (op *scopedOp) Start(timeout time.Duration, work func(ctx context.Context) error, onDone func(err error)) {
	startScopedOp(op, timeout, opWork(work), opDone(onDone))
}

func startScopedOp[T any](op *scopedOp, timeout time.Duration, work func(ctx context.Context) (T, error), onDone func(val T, err error)) {
	if op == nil || work == nil {
		return
	}
	op.Cancel()
	gen := op.gen
	op.cancel = beginScopedOp(op.cx, scopedOpResultOptions[T]{
		Timeout:         timeout,
		CancelOnDispose: true,
		Work:            work,
		Guard:           func() bool { return gen == op.gen },
		OnDone: func(val T, err error) {
			op.cancel = nil
			if onDone != nil {
				onDone(val, err)
			}
		},
	})
}

type scopedOpOptions struct {
	Busy            *core.Signal[bool]
	Timeout         time.Duration
	CancelOnDispose bool
	Guard           func() bool
	Finally         func()
	Work            func(ctx context.Context) error
	OnDone          func(err error)
}

type scopedOpResultOptions[T any] struct {
	Busy            *core.Signal[bool]
	Timeout         time.Duration
	CancelOnDispose bool
	Guard           func() bool
	Finally         func()
	Work            func(ctx context.Context) (T, error)
	OnDone          func(val T, err error)
}

func opWork(work func(context.Context) error) func(context.Context) (struct{}, error) {
	if work == nil {
		return nil
	}
	return func(ctx context.Context) (struct{}, error) { return struct{}{}, work(ctx) }
}

func opDone(onDone func(error)) func(struct{}, error) {
	if onDone == nil {
		return nil
	}
	return func(_ struct{}, err error) { onDone(err) }
}

func runScopedOp(cx *core.Scope, opts scopedOpOptions) bool {
	return runScopedOpResult(cx, scopedOpResultOptions[struct{}]{
		Busy:            opts.Busy,
		Timeout:         opts.Timeout,
		CancelOnDispose: opts.CancelOnDispose,
		Guard:           opts.Guard,
		Finally:         opts.Finally,
		Work:            opWork(opts.Work),
		OnDone:          opDone(opts.OnDone),
	})
}

func runScopedOpResult[T any](cx *core.Scope, opts scopedOpResultOptions[T]) bool {
	return beginScopedOp(cx, opts) != nil
}

// By default a mutation outlives its view. All UI callbacks belong to cx;
// Finally releases pending operations even when Guard rejects a stale result.
func beginScopedOp[T any](cx *core.Scope, opts scopedOpResultOptions[T]) context.CancelFunc {
	if cx == nil || cx.Disposed() || opts.Work == nil {
		return nil
	}
	if opts.Busy != nil {
		if opts.Busy.GetUntracked() {
			return nil
		}
		opts.Busy.Set(true)
	}
	ctx := context.Background()
	if opts.CancelOnDispose {
		cx.Run(func() { ctx = cx.Context() })
	}
	var cancel context.CancelFunc
	if opts.Timeout > 0 {
		ctx, cancel = context.WithTimeout(ctx, opts.Timeout)
	} else {
		ctx, cancel = context.WithCancel(ctx)
	}
	go func() {
		defer cancel()
		val, err := opts.Work(ctx)
		cx.Post(func() {
			if opts.Busy != nil {
				opts.Busy.Set(false)
			}
			if opts.Finally != nil {
				opts.Finally()
			}
			// Post drops disposed scopes on entry, but Finally can close the view.
			if cx.Disposed() || (opts.Guard != nil && !opts.Guard()) {
				return
			}
			if opts.OnDone != nil {
				opts.OnDone(val, err)
			}
		})
	}()
	return cancel
}
