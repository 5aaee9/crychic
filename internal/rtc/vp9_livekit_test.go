// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtc

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"testing"
	"time"

	"github.com/pion/rtp"
	"github.com/pion/rtp/codecs"
	"github.com/pion/webrtc/v4/pkg/media"
)

func TestVP9FrameCryptor(t *testing.T) {
	block, err := aes.NewCipher([]byte("0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	js, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	frame := append([]byte{0x82, 0x49, 0x83, 0x42, 0x20, 0x03, 0xf0, 0x03, 0xf0}, make([]byte, 3000)...)
	sealed, err := sealVP9(frame, 7, block)
	if err != nil {
		t.Fatal(err)
	}
	packetizer := rtp.NewPacketizerWithOptions(1200, &codecs.VP9Payloader{}, rtp.NewRandomSequencer(), 90000)
	packets, err := packetizeEncryptedVP9(packetizer, media.Sample{Data: frame, Duration: time.Second / 30}, sealed)
	if err != nil {
		t.Fatal(err)
	}
	var wire []byte
	for _, pkt := range packets {
		var desc codecs.VP9Packet
		data, err := desc.Unmarshal(pkt.Payload)
		if err != nil || desc.P {
			t.Fatalf("keyframe descriptor: %v", err)
		}
		wire = append(wire, data...)
	}
	if !bytes.Equal(wire, sealed) || !bytes.HasSuffix(wire, []byte{12, 7}) {
		t.Fatal("invalid encrypted RTP payload or trailer")
	}
	// JS FrameCryptor uses no additionalData for VP9 and appends IV, IV length, KID.
	end := len(wire) - 14
	plain, err := js.Open(nil, wire[end:end+12], wire[:end], nil)
	if err != nil || !bytes.Equal(plain, frame) {
		t.Fatalf("JS open: %v", err)
	}
	iv := []byte{0, 0, 0, 1, 0, 0, 0, 2, 0, 0, 0, 3}
	vector := append(js.Seal(nil, iv, frame, nil), iv...)
	vector = append(vector, 12, 7)
	plain, err = openVP9(vector, nil, block)
	if err != nil || !bytes.Equal(plain, frame) {
		t.Fatalf("Crychic open: %v", err)
	}
	vector[0] ^= 1
	if _, err = openVP9(vector, nil, block); err == nil {
		t.Fatal("accepted changed first byte")
	}
}
