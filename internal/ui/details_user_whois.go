// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/matrix/mxerr"
)

func (a *App) adminWhois(ctx context.Context, userID id.UserID) ([]matrix.WhoisSession, bool, error) {
	if a.adminWhoisFn != nil {
		return a.adminWhoisFn(ctx, userID)
	}
	if a.matrix == nil {
		return nil, false, mxerr.ErrClientUnavailable
	}
	return a.matrix.AdminWhois(ctx, userID)
}

// adminSessionsGroup lists the devices of another account on the user's
// homeserver with where and when the server last saw each. Servers answer
// only their administrators, so it stays hidden for everyone else.
func (a *App) adminSessionsGroup(cx *core.Scope, userID id.UserID) core.Node {
	if (a.matrix == nil && a.adminWhoisFn == nil) || userID.Homeserver() != a.ownUserID().Homeserver() {
		return nil
	}
	sessions := core.NewSignal[*[]matrix.WhoisSession](cx, nil)
	go func() {
		list, ok, err := a.adminWhois(context.Background(), userID)
		cx.Post(func() {
			if err == nil && ok {
				sessions.Set(&list)
			}
		})
	}()
	return core.Show{
		When: func() bool { return sessions.Get() != nil },
		Then: func(cx *core.Scope) core.Node {
			list := *sessions.GetUntracked()
			rows := make([]core.Node, 0, max(len(list), 1))
			for _, ws := range list {
				rows = append(rows, a.adwMonoActionRowFunc(cx,
					func() string { return string(ws.DeviceID) },
					func() string { return whoisSessionSubtitle(cx, ws) },
					nil, nil))
			}
			if len(rows) == 0 {
				rows = append(rows, a.adwActionRowFunc(cx, func() string { return locales.DetailsAdminSessionsEmpty(cx) }, nil, nil, nil))
			}
			return withTestID(a.adwPreferencesGroupFunc(cx, func() string { return locales.DetailsAdminSessions(cx) }, nil, rows...), "user-details-admin-sessions")
		},
	}
}

func whoisSessionSubtitle(cx *core.Scope, ws matrix.WhoisSession) string {
	var parts []string
	if ws.IP != "" {
		parts = append(parts, ws.IP)
	}
	if !ws.LastSeen.IsZero() {
		parts = append(parts, locales.DateMonthDayTime(cx, ws.LastSeen.Local()))
	}
	if ws.UserAgent != "" {
		parts = append(parts, ws.UserAgent)
	}
	return strings.Join(parts, " · ")
}
