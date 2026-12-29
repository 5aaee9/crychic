// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"bytes"
	"log"
	"log/slog"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"crychic/internal/config"
	"crychic/internal/state"
)

func TestCatchBoundaryRetry(t *testing.T) {
	var logs bytes.Buffer
	logger, writer := slog.Default(), log.Writer()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() {
		slog.SetDefault(logger)
		log.SetOutput(writer)
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), state.NewStore())
	broken := true
	app := nsgotest.Start(t, func(*core.Scope) core.Node {
		return a.catchBoundary("test", nil, func(*core.Scope) core.Node {
			if broken {
				panic("broken child")
			}
			return core.Text{Content: "Recovered"}
		})
	}, nsgotest.Size(320, 120))
	if !app.Exists("text:Unavailable") || !app.Exists("label:Retry") || app.Exists("text:Recovered") {
		t.Fatal("expected fallback in place of the failed child")
	}
	if got := logs.String(); !strings.Contains(got, "level=ERROR") || !strings.Contains(got, "broken child") {
		t.Fatalf("missing render error in log: %s", got)
	}
	broken = false
	app.Press("label:Retry")
	app.Settle()
	if !app.Exists("text:Recovered") || app.Exists("label:Retry") {
		t.Fatal("retry did not replace the fallback with the recovered child")
	}
}

func TestCatchBoundaryRecycledRow(t *testing.T) {
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), state.NewStore())
	var row *core.Signal[string]
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		row = core.NewSignal(cx, "first")
		return a.catchBoundary("row", func() any { return row.Get() }, func(*core.Scope) core.Node {
			return core.Func(func(*core.Scope) core.Node {
				if row.Get() == "first" {
					panic("bad row")
				}
				return core.Text{Content: row.Get()}
			})
		})
	}, nsgotest.Size(320, 120))
	if !app.Exists("label:Retry") {
		t.Fatal("missing fallback for the first row")
	}
	row.Set("second")
	app.Settle()
	if !app.Exists("text:second") || app.Exists("label:Retry") {
		t.Fatal("recycled cell retained the failed row's fallback")
	}
}
