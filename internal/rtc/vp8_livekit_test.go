// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtc

import (
	"bytes"
	"encoding/hex"
	"github.com/livekit/server-sdk-go/v2/e2ee"
	"testing"
)

func TestVP8LiveKitFrames(t *testing.T) {
	var r keyRing
	r.keys[7] = bytes.Repeat([]byte{1}, 16)
	r.use(7)
	enc, err := e2ee.NewGCMFrameEncryptor(&r, sealVP8)
	if err != nil {
		t.Fatal(err)
	}
	dec := e2ee.NewGCMFrameDecryptor(&r, openVP8, nil)
	// Independent Node AES-GCM samples with 12-byte IV, KID 7 and plaintext "video".
	for _, sample := range []string{"00000000000000000000258d7406a93d2633aa2673e2f9e91255871e15f9330202020202020202020202020c07", "010101258d7406a94fbb3b35c47f878ba304e62df7a4156f0202020202020202020202020c07"} {
		wire, err := hex.DecodeString(sample)
		if err != nil {
			t.Fatal(err)
		}
		plain, err := dec.DecryptFrame(wire)
		if err != nil || !bytes.HasSuffix(plain, []byte("video")) {
			t.Fatal(err)
		}
		for i := range wire {
			if _, err := dec.DecryptFrame(wire[:i]); err == nil {
				t.Fatalf("accepted %d-byte prefix", i)
			}
		}
		for _, kid := range []int{7, 8} {
			r.keys[8] = bytes.Repeat([]byte{2}, 16)
			r.use(kid)
			packet, err := enc.EncryptFrame(plain)
			if err != nil {
				t.Fatal(err)
			}
			got, err := dec.DecryptFrame(packet)
			if err != nil || !bytes.Equal(got, plain) || int(packet[len(packet)-1]) != kid {
				t.Fatal("rotation", err)
			}
			packet[1] ^= 1
			if _, err := dec.DecryptFrame(packet); err == nil {
				t.Fatal("accepted modified header")
			}
		}
	}
}
