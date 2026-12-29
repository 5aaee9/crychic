// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"time"

	"github.com/nsgo-dev/nsgo/core"

	"crychic/internal/locales"
	"crychic/internal/matrix"
)

func (a *App) sameMatrix(svc *matrix.Service) func() bool {
	return func() bool { return a != nil && a.matrix == svc }
}

func (a *App) runRootOp(opts scopedOpOptions) bool {
	return a != nil && runScopedOp(a.chatRootScope(), opts)
}

// For both Matrix helpers, OnDone observes either outcome after ErrToast or OnOK.
type matrixOp struct {
	Busy            *core.Signal[bool]
	Timeout         time.Duration
	CancelOnDispose bool
	Finally         func()
	Work            func(ctx context.Context, svc *matrix.Service) error
	ErrToast        func(cx *core.Scope, reason string) string
	OnOK            func()
	OnDone          func(err error)
}

type matrixOpResult[T any] struct {
	Busy            *core.Signal[bool]
	Timeout         time.Duration
	CancelOnDispose bool
	Finally         func()
	Work            func(ctx context.Context, svc *matrix.Service) (T, error)
	ErrToast        func(cx *core.Scope, reason string) string
	OnOK            func(val T)
	OnDone          func(val T, err error)
}

func (a *App) runMatrixOp(cx *core.Scope, opts matrixOp) bool {
	if opts.Work == nil {
		return false
	}
	return runMatrixOpResult(a, cx, matrixOpResult[struct{}]{
		Busy: opts.Busy, Timeout: opts.Timeout,
		CancelOnDispose: opts.CancelOnDispose, Finally: opts.Finally,
		Work: func(ctx context.Context, svc *matrix.Service) (struct{}, error) {
			return struct{}{}, opts.Work(ctx, svc)
		},
		ErrToast: opts.ErrToast,
		OnOK: func(struct{}) {
			if opts.OnOK != nil {
				opts.OnOK()
			}
		},
		OnDone: opDone(opts.OnDone),
	})
}

func runMatrixOpResult[T any](a *App, cx *core.Scope, opts matrixOpResult[T]) bool {
	if a == nil || a.matrix == nil || opts.Work == nil {
		return false
	}
	svc := a.matrix
	return runScopedOpResult(cx, scopedOpResultOptions[T]{
		Busy: opts.Busy, Timeout: opts.Timeout,
		CancelOnDispose: opts.CancelOnDispose, Finally: opts.Finally,
		Guard: a.sameMatrix(svc),
		Work:  func(ctx context.Context) (T, error) { return opts.Work(ctx, svc) },
		OnDone: func(val T, err error) {
			if err != nil {
				if opts.ErrToast != nil {
					a.showErrorToast(err, opts.ErrToast(cx, formatMatrixError(locales.For(cx), err)))
				}
			} else if opts.OnOK != nil {
				opts.OnOK(val)
			}
			if opts.OnDone != nil {
				opts.OnDone(val, err)
			}
		},
	})
}
