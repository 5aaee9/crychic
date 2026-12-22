// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package trust

import (
	"crychic/internal/state"
	"encoding/json/v2"
	"testing"

	"maunium.net/go/mautrix/event"
)

var (
	accountDataKeyBackup         = event.Type{Type: "m.key_backup", Class: event.AccountDataEventType}
	accountDataKeyBackupDisabled = event.Type{Type: "m.org.matrix.custom.backup_disabled", Class: event.AccountDataEventType}
)

func TestParseKeyBackup(t *testing.T) {
	t.Parallel()
	tests := []struct {
		raw          string
		stable, flag state.KeyBackupPreference
	}{
		{raw: `{"enabled":true}`, stable: state.KeyBackupOn, flag: state.KeyBackupUnset},
		{raw: `{"enabled":false}`, stable: state.KeyBackupOff, flag: state.KeyBackupUnset},
		{raw: `{"disabled":true}`, stable: state.KeyBackupUnset, flag: state.KeyBackupOff},
		{raw: `{"disabled":false}`, stable: state.KeyBackupUnset, flag: state.KeyBackupOn},
		{raw: `{"enabled":true,"other":1}`, stable: state.KeyBackupOn, flag: state.KeyBackupUnset},
		{raw: ``},
		{raw: `null`},
		{raw: `{}`},
		{raw: `not json`},
		{raw: `[true]`},
		{raw: `{"enabled":null,"disabled":null}`},
		{raw: `{"enabled":"true","disabled":"false"}`},
		{raw: `{"enabled":1,"disabled":0}`},
	}
	for _, tt := range tests {
		if got := parseKeyBackupFlag([]byte(tt.raw), keyBackupEnabledKey, false); got != tt.stable {
			t.Errorf("parseKeyBackup(%q) = %v, want %v", tt.raw, got, tt.stable)
		}
		if got := parseKeyBackupFlag([]byte(tt.raw), keyBackupDisabledKey, true); got != tt.flag {
			t.Errorf("parseKeyBackupDisabled(%q) = %v, want %v", tt.raw, got, tt.flag)
		}
	}
}

func TestKeyBackupPrefsResolve(t *testing.T) {
	t.Parallel()
	const (
		unset = state.KeyBackupUnset
		on    = state.KeyBackupOn
		off   = state.KeyBackupOff
	)
	tests := []struct {
		stable, unstable, want state.KeyBackupPreference
	}{
		{unset, unset, unset},
		{unset, off, off},
		{unset, on, on},
		{on, off, on},
		{off, on, off},
	}
	for _, tt := range tests {
		if got := (keyBackupPrefs{"m.key_backup": tt.stable, "m.org.matrix.custom.backup_disabled": tt.unstable}).resolve(); got != tt.want {
			t.Errorf("resolve(%v, %v) = %v, want %v", tt.stable, tt.unstable, got, tt.want)
		}
	}
}

func TestBuildKeyBackupFlagKeepsOtherFields(t *testing.T) {
	t.Parallel()
	got := buildKeyBackupFlag([]byte(`{"enabled":true,"future":{"n":1}}`), keyBackupEnabledKey, false)
	raw, _ := json.Marshal(got, json.Deterministic(true))
	if string(raw) != `{"enabled":false,"future":{"n":1}}` {
		t.Fatalf("got %s", raw)
	}
	got = buildKeyBackupFlag([]byte(`not json`), keyBackupDisabledKey, true)
	raw, _ = json.Marshal(got)
	if string(raw) != `{"disabled":true}` {
		t.Fatalf("invalid existing content: got %s", raw)
	}
}
