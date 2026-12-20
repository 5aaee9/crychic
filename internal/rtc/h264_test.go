// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtc

import (
	"os"
	"testing"

	"github.com/pion/rtcp"
)

func TestHardwareVideo(t *testing.T) {
	if os.Getenv("CRYCHIC_TEST_VIDEO_HW") != "1" {
		t.Skip("requires video hardware")
	}
	for _, size := range [][2]int{{960, 540}, {3840, 2160}} {
		w, h := size[0], size[1]
		enc, err := newH264Encoder(t.Context(), w, h, 60, videoKbps(w, h, 60))
		if err != nil {
			t.Fatal(err)
		}
		defer enc.Close()
		dec, err := newH264Decoder(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		defer dec.Close()
		f := bgraFrame{make([]byte, w*h*4), w, h, w * 4}
		for i := 2; i < len(f.pixels); i += 4 {
			f.pixels[i] = 255
		}
		for i := range 5 {
			if i == 3 {
				if err := enc.setBitrate(60, videoKbps(w, h, 60)/2); err != nil {
					t.Fatal(err)
				}
			}
			data, err := enc.encode(f, i%3 == 0)
			if err != nil {
				t.Fatal(err)
			}
			img, err := dec.decode(data)
			if err != nil {
				t.Fatal(err)
			}
			if img == nil || img.Rect.Dx() != w || img.Rect.Dy() != h || img.RGBAAt(10, 10).R < 230 {
				t.Fatalf("%dx%d frame %d failed", w, h, i)
			}
		}
	}
}

func checkHardwareTracks(t *testing.T, k *call) {
	t.Helper()
	if os.Getenv("CRYCHIC_TEST_VIDEO_HW") != "1" {
		return
	}
	k.video.Lock()
	defer k.video.Unlock()
	if len(k.video.feeds) != 2 {
		t.Fatal("missing remote feeds")
	}
	for _, feed := range k.video.feeds {
		if got := feed.track.Codec().MimeType; got != "video/H264" {
			t.Fatalf("unexpected codec %s", got)
		}
	}
}

func TestVideoRateFeedback(t *testing.T) {
	var v videoCapture
	for _, lost := range []uint8{0, 30, 1} {
		v.feedback(&rtcp.ReceiverReport{Reports: []rtcp.ReceptionReport{{FractionLost: lost}}})
	}
	if got := v.nextVideoRate(4000, 4000); got != 3000 {
		t.Fatal(got)
	}
	for _, tc := range [][3]int{{300, 255, 300}, {3000, 8, 3000}, {3000, 0, 3300}, {3900, 0, 4000}} {
		if got := adjustVideoRate(tc[0], 4000, uint32(tc[1])); got != tc[2] {
			t.Fatalf("%v: %d", tc, got)
		}
	}
}
