// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"maunium.net/go/mautrix"
	"testing"
)

func TestUserLimitAction(t *testing.T) {
	a, app := exitReportApp(t)
	data := map[string]any{"info_uri": "https://example.org/quota"}
	err := mautrix.HTTPError{RespError: &mautrix.RespError{ErrCode: "M_USER_LIMIT_EXCEEDED", ExtraData: data}}
	for _, label := range []string{"Learn more", "Upgrade"} {
		a.showErrorToast(err, "Limit reached")
		app.Advance(0)
		app.Find("text:" + label)
		data["can_upgrade"] = true
	}
	a.showToast("Copied")
	app.Advance(0)
	if app.Exists("text:Upgrade") {
		t.Fatal("stale action")
	}
	for _, uri := range []string{"file:///tmp/test", "javascript:alert(1)", "https:opaque", "//example.org", ""} {
		data["info_uri"] = uri
		if limitAction(err).InfoURI != "" {
			t.Errorf("accepted %q", uri)
		}
	}
}
