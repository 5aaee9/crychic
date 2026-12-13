// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"testing"

	"github.com/rs/zerolog"
)

func TestStartLogLevel(t *testing.T) {
	tests := []struct {
		name       string
		diagnostic bool
		want       zerolog.Level
		wantErr    bool
	}{
		{"", false, zerolog.InfoLevel, false},
		{" Warn ", false, zerolog.WarnLevel, false},
		{"bogus", false, zerolog.InfoLevel, true},
		{"warn", true, zerolog.DebugLevel, false},
		{"trace", true, zerolog.TraceLevel, false},
	}
	for _, tt := range tests {
		got, err := startLogLevel(tt.name, tt.diagnostic)
		if got != tt.want || (err != nil) != tt.wantErr {
			t.Errorf("startLogLevel(%q, %v) = %v, %v; want %v, err %v", tt.name, tt.diagnostic, got, err, tt.want, tt.wantErr)
		}
	}
}
