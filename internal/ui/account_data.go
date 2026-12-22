// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"

	"github.com/nsgo-dev/nsgo/core"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/matrix/mxerr"
)

// accountDataSourceTarget is the account data list open in developer mode.
type accountDataSourceTarget struct{}

func (a *App) openAccountDataSource() {
	a.accountDataSourceTarget.Set(&accountDataSourceTarget{})
}

func (a *App) getAccountDataSource(ctx context.Context, svc *matrix.Service) (*matrix.AccountDataSource, error) {
	if a.getAccountDataSourceFn != nil {
		return a.getAccountDataSourceFn(ctx)
	}
	if svc == nil {
		return nil, mxerr.ErrClientUnavailable
	}
	return svc.GetAccountDataSource(ctx)
}

func (a *App) accountDataSourceItems(src *matrix.AccountDataSource) []sourceListItem {
	if src == nil {
		return nil
	}
	items := make([]sourceListItem, 0, len(src.Entries))
	for _, entry := range src.Entries {
		eventType, content := entry.Type, entry.Content
		items = append(items, sourceListItem{
			Key:   eventType,
			Title: eventType,
			Open:  func() { a.openSource(eventType, content) },
		})
	}
	return items
}

func (a *App) accountDataSourceDialog(cx *core.Scope) core.Node {
	return sourceListDialog(a, cx, sourceListDialogSpec[accountDataSourceTarget, matrix.AccountDataSource]{
		TestID: "account-data-source-list",
		Target: a.accountDataSourceTarget.Get,
		Title:  func(*accountDataSourceTarget) string { return locales.SettingsDevAccountData(cx) },
		Close:  func() { a.accountDataSourceTarget.Set(nil) },
		Loader: func(*accountDataSourceTarget) func(context.Context) (*matrix.AccountDataSource, error) {
			svc := a.matrix
			return func(ctx context.Context) (*matrix.AccountDataSource, error) {
				return a.getAccountDataSource(ctx, svc)
			}
		},
		Items: func(_ *accountDataSourceTarget, src *matrix.AccountDataSource) []sourceListItem {
			return a.accountDataSourceItems(src)
		},
		Empty: func(*accountDataSourceTarget) string { return locales.SettingsDevAccountDataNone(cx) },
	})
}
