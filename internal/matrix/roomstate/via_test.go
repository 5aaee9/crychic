// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package roomstate

import (
	"crychic/internal/state"
	"slices"
	"testing"

	"maunium.net/go/mautrix/id"
)

func TestVia(t *testing.T) {
	t.Parallel()
	member := func(uid string, pl int) state.Member { return state.Member{UserID: id.UserID(uid), PowerLevel: pl} }
	for _, tc := range []struct {
		name    string
		members []state.Member
		want    []string
	}{
		{"no members", nil, []string{"self.org", "a.org"}},
		{"power then count", []state.Member{
			member("@x:big.org", 0), member("@y:big.org", 0), member("@z:big.org", 0),
			member("@mod:mod.org", 50), member("@w:small.org", 0),
		}, []string{"self.org", "mod.org", "big.org"}},
		{"deduped", []state.Member{member("@me:self.org", 100), member("@b:a.org", 0)}, []string{"self.org", "a.org"}},
		{"skips IPs", []state.Member{member("@x:1.2.3.4", 100), member("@y:[::1]:8448", 0), member("@z:z.org:8448", 0)}, []string{"self.org", "z.org:8448", "a.org"}},
	} {
		if got := Via("@me:self.org", "@alice:a.org", tc.members); !slices.Equal(got, tc.want) {
			t.Errorf("%s: via = %v, want %v", tc.name, got, tc.want)
		}
	}
}
