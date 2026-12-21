// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"testing"

	"github.com/rs/zerolog"

	"crychic/internal/applog"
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

func TestShouldOfferExitReport(t *testing.T) {
	crash := []applog.Crash{{Text: []byte("panic: boom")}}
	logs := []string{"crychic-20261222T000000.000Z-000000.log"}
	tests := []struct {
		name   string
		report applog.ExitReport
		mobile bool
		want   bool
	}{
		{"desktop empty", applog.ExitReport{}, false, false},
		{"desktop logs only", applog.ExitReport{Logs: logs}, false, true},
		{"desktop crash only", applog.ExitReport{Crashes: crash}, false, true},
		{"desktop crash and logs", applog.ExitReport{Crashes: crash, Logs: logs}, false, true},
		{"mobile empty", applog.ExitReport{}, true, false},
		{"mobile logs only ignored", applog.ExitReport{Logs: logs}, true, false},
		{"mobile crash only", applog.ExitReport{Crashes: crash}, true, true},
		{"mobile crash with logs", applog.ExitReport{Crashes: crash, Logs: logs}, true, true},
	}
	for _, tt := range tests {
		if got := shouldOfferExitReport(tt.report, tt.mobile); got != tt.want {
			t.Errorf("%s: shouldOfferExitReport(%+v, %v) = %v, want %v", tt.name, tt.report, tt.mobile, got, tt.want)
		}
	}
}
