// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/secretstore/secretstoretest"
	"crychic/internal/state"
	"crychic/internal/theme"
)

func TestSchemeImportAfterAttachmentUnmount(t *testing.T) {
	for _, tc := range []struct {
		name          string
		switchAccount bool
		fetchErr      error
	}{
		{name: "attachment redacted"},
		{name: "success after switch", switchAccount: true},
		{name: "failure after switch", switchAccount: true, fetchErr: context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a, _, alice, bob, app := newMultiAccountTestAppWith(t, &secretstoretest.Memory{}, nsgotest.Environment(core.Environment{Dark: true}))
				const mxc = "mxc://example.org/harbor"
				msg := state.Message{
					EventID: "$theme", RoomID: "!alpha:example.org", Sender: "@bob:example.org", SenderName: "Bob",
					MsgType: string(event.MsgFile), Body: "harbor.crychic_theme.yaml", MediaMXC: mxc, Timestamp: time.Now(),
				}
				alice.Store.WithLock(func(st *state.Store) { st.UpsertMessageLocked(msg.RoomID, &msg) })
				a.NotifyStateChanged()
				mocha := theme.Builtin.Lookup("catppuccin-mocha", true).Ramp
				data, err := theme.FormatFile("Harbor", nil, &mocha)
				if err != nil {
					t.Fatal(err)
				}
				release := make(chan struct{})
				a.fetchSchemeBytesFn = func(context.Context, id.ContentURIString, *event.EncryptedFileInfo, int64) ([]byte, error) {
					select {
					case <-release:
					case <-t.Context().Done():
					}
					if tc.fetchErr != nil {
						return nil, tc.fetchErr
					}
					return data, nil
				}
				a.selectRoom(msg.RoomID)
				app.Advance(roomOpenHoldMax)
				const button = "label:Import Scheme"
				app.Press(button)
				synctest.Wait()
				if !a.isSchemeImporting(mxc) {
					t.Fatal("import did not start")
				}
				if tc.switchAccount {
					if !a.switchAccount(bob.ID) {
						t.Fatal("switch to Bob failed")
					}
				} else {
					redacted := msg
					redacted.MarkRedacted(msg.Sender, msg.SenderName, "")
					alice.Store.WithLock(func(st *state.Store) { st.UpsertMessageLocked(msg.RoomID, &redacted) })
					a.NotifyStateChanged()
				}
				app.Settle()
				app.Advance(time.Second)
				if len(app.QueryMounted(button)) != 0 {
					t.Fatal("scheme attachment still mounted")
				}
				scheme, toast := a.prefsStore.Get().DarkScheme, a.toastText.GetUntracked()
				close(release)
				synctest.Wait()
				app.Settle()
				if a.isSchemeImporting(mxc) {
					t.Error("import stayed busy after the attachment unmounted")
				}
				if tc.switchAccount {
					if got := a.prefsStore.Get().DarkScheme; got != scheme {
						t.Errorf("Alice's import switched Bob's dark scheme from %q to %q", scheme, got)
					}
					if got := a.toastText.GetUntracked(); got != toast {
						t.Errorf("Bob saw a toast from Alice's import: %q", got)
					}
				}
			})
		})
	}
}
