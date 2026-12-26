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

var errShortVPX = errors.New("invalid LiveKit VPx frame")

func sealVP8(frame []byte, kid uint8, block cipher.Block) ([]byte, error) {
	return sealVPX(frame, kid, block, vp8Header(frame))
}
func sealVP9(frame []byte, kid uint8, block cipher.Block) ([]byte, error) {
	return sealVPX(frame, kid, block, 0)
}
func sealVPX(frame []byte, kid uint8, block cipher.Block, n int) ([]byte, error) {
	if len(frame) <= n {
		return nil, errShortVPX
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
	return openVPX(frame, block, vp8Header(frame))
}
func openVP9(frame, _ []byte, block cipher.Block) ([]byte, error) { return openVPX(frame, block, 0) }
func openVPX(frame []byte, block cipher.Block, n int) ([]byte, error) {
	g, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}

	end := len(frame) - 2 - g.NonceSize()
	if end <= n+g.Overhead() || int(frame[len(frame)-2]) != g.NonceSize() {
		return nil, errShortVPX
	}
	out := make([]byte, n, end-g.Overhead())
	copy(out, frame[:n])
	return g.Open(out, frame[end:len(frame)-2], frame[n:end], frame[:n])
}
