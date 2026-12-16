// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"encoding/binary"
	"os"
	"testing"
)

func TestFinishWAVWritesPCMHeader(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "recording-*.wav")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write(make([]byte, 8)); err != nil {
		t.Fatal(err)
	}
	if err := finishWAV(f, 8); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(f.Name())
	if err != nil {
		t.Fatal(err)
	}
	if got := string(data[0:4]); got != "RIFF" {
		t.Fatalf("container = %q", got)
	}
	if got := string(data[8:12]); got != "WAVE" {
		t.Fatalf("format = %q", got)
	}
	if got := binary.LittleEndian.Uint32(data[24:28]); got != 48000 {
		t.Fatalf("sample rate = %d", got)
	}
	if got := binary.LittleEndian.Uint16(data[22:24]); got != 1 {
		t.Fatalf("channels = %d", got)
	}
	if got := binary.LittleEndian.Uint32(data[40:44]); got != 8 {
		t.Fatalf("data size = %d", got)
	}
}
