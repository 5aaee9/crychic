// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"

	"crychic/internal/matrix"
)

func TestUserLimitAction(t *testing.T) {
	a, app := exitReportApp(t)
	err := matrix.UserLimitError{InfoURI: "https://example.org/quota"}
	for _, label := range []string{"Learn more", "Upgrade"} {
		a.showErrorToast(err, "Limit reached")
		app.Advance(0)
		app.Find("text:" + label)
		err.CanUpgrade = true
	}
	a.showToast("Copied")
	app.Advance(0)
	if app.Exists("text:Upgrade") {
		t.Fatal("stale action")
	}
	for _, uri := range []string{"file:///tmp/test", "javascript:alert(1)", "https:opaque", "//example.org", ""} {
		err.InfoURI = uri
		if limitAction(err).InfoURI != "" {
			t.Errorf("accepted %q", uri)
		}
	}
}
