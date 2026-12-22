// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package lru

import (
	"testing"
	"testing/synctest"
	"time"
)

func TestTTLExpiresEntries(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		c := NewTTL[string, int](2, time.Minute)
		c.Put("alice", 1, 0)
		time.Sleep(time.Minute - time.Nanosecond)
		if v, ok := c.Get("alice"); !ok || v != 1 {
			t.Fatalf("Get before expiry = %d, %v", v, ok)
		}
		time.Sleep(time.Nanosecond)
		if _, ok := c.Get("alice"); ok {
			t.Fatal("entry outlived its TTL")
		}
	})
}

func TestAllAllowsRemoval(t *testing.T) {
	t.Parallel()
	c := New[string, int](4)
	for i, k := range []string{"alice", "bob", "carol"} {
		c.Put(k, i, 0)
	}
	for k, v := range c.All() {
		if v != 1 {
			c.Remove(k)
		}
	}
	if items, _, _, _ := c.Stats(); items != 1 {
		t.Fatalf("%d entries left, want 1", items)
	}
	if _, ok := c.Peek("bob"); !ok {
		t.Fatal("bob was removed")
	}
}
