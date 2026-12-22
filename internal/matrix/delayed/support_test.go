// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package delayed

import (
	"encoding/json/v2"
	"testing"
	"time"

	"maunium.net/go/mautrix"
)

func TestParseSupport(t *testing.T) {
	t.Parallel()
	flags := func(names ...string) *mautrix.RespVersions {
		v := &mautrix.RespVersions{UnstableFeatures: map[string]bool{}}
		for _, n := range names {
			v.UnstableFeatures[n] = true
		}
		return v
	}
	const (
		stableCap   = `"m.delayed_events":{"max_delay_ms":86400000,"max_scheduled":10}`
		unstableCap = `"org.matrix.msc4140.delayed_events":{"max_delay_ms":3600000,"max_scheduled":2}`
	)
	day := 24 * time.Hour
	tests := []struct {
		name     string
		caps     string
		versions *mautrix.RespVersions
		want     Support
	}{
		{"nothing advertised", `{}`, nil, Support{}},
		{"bare unstable flag is the draft", `{}`, flags("org.matrix.msc4140"), Support{API: Legacy}},
		{"stable flag without capability is off", `{}`, flags("org.matrix.msc4140", "org.matrix.msc4140.stable"), Support{}},
		{"stable capability", `{` + stableCap + `}`, nil, Support{API: Stable, MaxDelay: day, MaxScheduled: 10}},
		{"stable capability wins", `{` + stableCap + `,` + unstableCap + `}`, flags("org.matrix.msc4140"), Support{API: Stable, MaxDelay: day, MaxScheduled: 10}},
		{"unstable capability", `{` + unstableCap + `}`, flags("org.matrix.msc4140"), Support{API: Unstable, MaxDelay: time.Hour, MaxScheduled: 2}},
		{"unstable capability with stable flag", `{` + unstableCap + `}`, flags("org.matrix.msc4140.stable"), Support{API: Stable, MaxDelay: time.Hour, MaxScheduled: 2}},
		{"zero delay turns it off", `{"m.delayed_events":{"max_delay_ms":0,"max_scheduled":10}}`, flags("org.matrix.msc4140"), Support{}},
		{"zero count turns it off", `{"m.delayed_events":{"max_delay_ms":1000,"max_scheduled":0}}`, nil, Support{}},
		{"missing limit turns it off", `{"m.delayed_events":{"max_delay_ms":1000}}`, nil, Support{}},
		{"malformed capability is off", `{"m.delayed_events":{"max_delay_ms":"soon","max_scheduled":1}}`, nil, Support{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var caps map[string]any
			if err := json.Unmarshal([]byte(tt.caps), &caps); err != nil {
				t.Fatal(err)
			}
			if got := ParseSupport(caps, tt.versions); got != tt.want {
				t.Fatalf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestSupportAllowsDelay(t *testing.T) {
	t.Parallel()
	limited := Support{API: Stable, MaxDelay: time.Hour, MaxScheduled: 1}
	legacy := Support{API: Legacy}
	tests := []struct {
		name  string
		s     Support
		delay time.Duration
		want  bool
	}{
		{"unsupported", Support{}, time.Minute, false},
		{"within limit", limited, time.Hour, true},
		{"over limit", limited, time.Hour + time.Millisecond, false},
		{"zero delay", limited, 0, false},
		{"negative delay", limited, -time.Minute, false},
		{"legacy has no known limit", legacy, 30 * 24 * time.Hour, true},
	}
	for _, tt := range tests {
		if got := tt.s.AllowsDelay(tt.delay); got != tt.want {
			t.Errorf("%s: AllowsDelay(%v) = %v, want %v", tt.name, tt.delay, got, tt.want)
		}
	}
}
