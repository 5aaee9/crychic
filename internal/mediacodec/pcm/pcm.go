// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package pcm holds Crychic's one copy of each audio sample conversion.
// Live audio is mono float32 from -1 to 1 at the rate Opus runs at, 48 kHz;
// stored audio is 16-bit signed little-endian PCM in a WAV file.
package pcm

import "encoding/binary"

// WAVHeaderSize is the length of the header WAVHeader returns.
const WAVHeaderSize = 44

// WAVHeader returns the RIFF header of a mono 16-bit PCM WAV file holding
// samples samples at rate Hz.
func WAVHeader(rate, samples int) []byte {
	data := uint32(samples * 2)
	h := make([]byte, 0, WAVHeaderSize)
	h = append(h, "RIFF"...)
	h = binary.LittleEndian.AppendUint32(h, 36+data)
	h = append(h, "WAVEfmt "...)
	h = binary.LittleEndian.AppendUint32(h, 16)
	h = binary.LittleEndian.AppendUint16(h, 1) // PCM
	h = binary.LittleEndian.AppendUint16(h, 1) // mono
	h = binary.LittleEndian.AppendUint32(h, uint32(rate))
	h = binary.LittleEndian.AppendUint32(h, uint32(rate*2))
	h = binary.LittleEndian.AppendUint16(h, 2)
	h = binary.LittleEndian.AppendUint16(h, 16)
	h = append(h, "data"...)
	h = binary.LittleEndian.AppendUint32(h, data)
	return h
}

// Int16 converts a float sample to 16-bit, clamping it to -1 to 1.
func Int16(v float32) int16 {
	return int16(max(-1, min(1, v)) * 32767)
}

// Float32 converts a 16-bit sample to a float from -1 to 1.
func Float32(s int16) float32 {
	return float32(s) / 32768
}
