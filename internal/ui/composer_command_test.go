// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"

	"crychic/internal/matrix"
)

func TestComposerCommandWarningKeepsDraft(t *testing.T) {
	a, app, rec, _ := newGalleryComposer(t)
	a.matrix = matrix.NewLocalService(a.store)
	// The local service has no read-position debouncer to flush on teardown.
	t.Cleanup(func() { a.matrix = nil })
	warning := func() bool { return len(app.QueryMounted("id:composer-command-warning")) != 0 }

	a.composer.text.Set("/foobar baz")
	app.Press("label:Send message")
	app.Settle()
	if a.composer.text.Get() != "/foobar baz" || !warning() || len(rec.calls) != 0 {
		t.Fatal("unknown command cleared the draft or sent it")
	}
	app.Press("label:Send message")
	if call := rec.next(t); call.text != "/foobar baz" {
		t.Fatalf("second send: %+v", call)
	}
	app.Settle()
	if a.composer.text.Get() != "" || warning() {
		t.Fatal("sent draft not cleared")
	}

	a.composer.text.Set("/ban")
	app.Press("label:Send message")
	app.Press("label:Send message")
	app.Settle()
	if a.composer.text.Get() != "/ban" || !warning() || len(rec.calls) != 0 {
		t.Fatal("usage error sent on second press")
	}
	a.composer.text.Set("/ban @x:example.org")
	app.Settle()
	if warning() {
		t.Fatal("warning outlived the edit")
	}
}
