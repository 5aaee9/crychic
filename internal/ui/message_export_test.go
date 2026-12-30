// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"os"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestMessageExportAccountSwitchDuringCapture(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, _, _, bob, app := newMultiAccountTestApp(t)
		app.Press("text:Alpha Room")
		app.Advance(roomOpenHoldMax)
		a.startMessageSelection(nil, "$m-Alpha Room")
		app.Settle()
		dir := t.TempDir()
		for _, key := range []string{"TMPDIR", "TMP", "TEMP"} {
			t.Setenv(key, dir)
		}
		png := encodeUITestPNG(t, 32, 32)
		switched := false
		app.CaptureSurface = func(*nsgotest.View) ([]byte, error) {
			// Queue the switch behind the capture response, before the UI accepts the export.
			app.PostTest(func() {
				app.Post(func() {
					synctest.Wait()
					switched = a.switchAccount(bob.ID)
				})
			})
			return png, nil
		}
		app.Press("id:message-selection-bar >> label:Generate Image")
		app.Advance(time.Second)
		synctest.Wait()
		app.Settle()
		if !switched {
			t.Fatal("did not switch to Bob during capture")
		}
		if app.Exists("id:message-export-overlay") || a.hasModal("lightbox") {
			t.Error("Alice's export appeared in Bob's session")
		}
		files, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		if len(files) != 0 {
			t.Errorf("unaccepted export left temporary files: %v", files)
		}
	})
}
