// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestKeyedValuesFollowTheirOwnKey(t *testing.T) {
	var m *keyedValues[string, int]
	runs := map[string]int{}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		m = newKeyedValues[string, int](cx)
		m.Set("a", 1)
		m.Set("b", 1)
		for _, key := range []string{"a", "b"} {
			cx.Effect(func() {
				m.Get(key)
				runs[key]++
			})
		}
		return core.View{}
	})
	app.Settle()
	inc := func(n int) int { return n + 1 }
	dec := func(n int) int { return n - 1 }

	app.Post(func() { m.Update("a", inc) })
	app.Settle()
	if m.Get("a") != 2 || runs["a"] != 2 || runs["b"] != 1 {
		t.Fatalf("a = %d, runs = %v, want only a's reader to run again", m.Get("a"), runs)
	}

	app.Post(func() { m.Update("a", dec); m.Update("a", dec) })
	app.Settle()
	if got := m.Keys(); m.Get("a") != 0 || len(got) != 1 || got[0] != "b" {
		t.Fatalf("a = %d, keys = %v, want a dropped at zero", m.Get("a"), got)
	}
}
