// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"slices"
	"testing"

	"crychic/internal/matrix"
)

func TestDeveloperShowsAccountData(t *testing.T) {
	a, app := newServerSettingsTestApp(t, func(context.Context, string) (matrix.ServerInfo, error) {
		return matrix.ServerInfo{}, nil
	})
	a.getAccountDataSourceFn = func(context.Context) (*matrix.AccountDataSource, error) {
		return &matrix.AccountDataSource{Entries: []matrix.AccountDataEntry{
			{Type: "im.ponies.emote_rooms", Content: "{\n  \"rooms\": {}\n}"},
			{Type: "m.direct", Content: "{\n  \"@bob:example.org\": []\n}"},
		}}, nil
	}
	a.openSettingsTab("development")
	app.Settle()
	requireTexts(t, app, "Account Data", "Inspect the data stored on this account.")

	app.Press("id:settings-dev-account-data")
	waitUntil(t, app, "account data listed", func() bool { return slices.Contains(app.Texts(), "im.ponies.emote_rooms") })
	requireTexts(t, app, "m.direct")

	app.Press(`id:account-data-source-list >> text:"im.ponies.emote_rooms"`)
	app.Settle()
	if d, _ := modalPayload[*sourceDoc](a, "source-doc"); d == nil || d.Title != "im.ponies.emote_rooms" || d.Body != "{\n  \"rooms\": {}\n}" {
		t.Fatalf("source dialog = %+v", d)
	}
	requireTexts(t, app, "{\n  \"rooms\": {}\n}")
	a.dismissModal("source-doc")
	a.dismissModal("account-data-source")
	app.Settle()

	a.getAccountDataSourceFn = func(context.Context) (*matrix.AccountDataSource, error) {
		return &matrix.AccountDataSource{}, nil
	}
	app.Press("id:settings-dev-account-data")
	waitUntil(t, app, "empty account data", func() bool { return slices.Contains(app.Texts(), "No Account Data") })
}
