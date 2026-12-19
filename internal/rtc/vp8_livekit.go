// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtc

import (
	"crypto/cipher"
	"crypto/rand"
	"errors"
)

// LiveKit JS FrameCryptor authenticates the VP8 frame tag and (on keyframes)
// the sync code and dimensions. The SDK handles key rotation, KID and SIF.
func vp8Header(frame []byte) int {
	if len(frame) > 0 && frame[0]&1 == 0 {
		return 10
	}
	return 3
}

var errShortVP8 = errors.New("invalid LiveKit VP8 frame")

func sealVP8(frame []byte, kid uint8, block cipher.Block) ([]byte, error) {
	n := vp8Header(frame)
	if len(frame) <= n {
		return nil, errShortVP8
	}
	g, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	var iv [12]byte
	rand.Read(iv[:])
	out := make([]byte, n, len(frame)+g.Overhead()+len(iv)+2)
	copy(out, frame[:n])
	out = g.Seal(out, iv[:], frame[n:], frame[:n])
	out = append(out, iv[:]...)
	return append(out, byte(len(iv)), kid), nil
}
func openVP8(frame, _ []byte, block cipher.Block) ([]byte, error) {
	g, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	n := vp8Header(frame)
	end := len(frame) - 2 - g.NonceSize()
	if end <= n+g.Overhead() || int(frame[len(frame)-2]) != g.NonceSize() {
		return nil, errShortVP8
	}
	out := make([]byte, n, end-g.Overhead())
	copy(out, frame[:n])
	return g.Open(out, frame[end:len(frame)-2], frame[n:end], frame[:n])
}
