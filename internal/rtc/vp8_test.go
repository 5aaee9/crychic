// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtc

import (
	"testing"

	"crychic/internal/mediacodec/pixel"
)

func TestVideoSize(t *testing.T) {
	for _, tc := range []struct{ w, h, limit, wantW, wantH int }{{1920, 1080, 640, 640, 360}, {1080, 1920, 960, 540, 960}, {640, 480, 1280, 640, 480}} {
		w, h := newBGRAFrame(nil, tc.w, tc.h, 0).size(tc.limit)
		if w != tc.wantW || h != tc.wantH {
			t.Errorf("%+v: got %dx%d", tc, w, h)
		}
	}
}

func TestVideoColors(t *testing.T) {
	const stride = 65*4 + 8
	f := newBGRAFrame(make([]byte, stride*49), 65, 49, stride)
	for y := range f.bgra.Height {
		for x := range f.bgra.Width {
			f.bgra.Pix[y*stride+x*4+2] = 255
		}
	}
	w, h := f.size(1280)
	enc, err := newVideoEncoder(videoVP8, w, h, 15, videoKbps(w, h, 15))
	if err != nil {
		t.Fatal(err)
	}
	defer enc.Close()
	if err := enc.SetBitRate(400_000); err != nil {
		t.Fatal(err)
	}
	res, err := enc.encode(f, true)
	if err != nil {
		t.Fatal(err)
	}
	dec, err := newVideoDecoder(videoVP8)
	if err != nil {
		t.Fatal(err)
	}
	defer dec.Close()
	img, err := dec.decode(res)
	if err != nil {
		t.Fatal(err)
	}
	if img == nil {
		t.Fatal("no video frame")
	}
	pix := img.RGBAAt(63, 47)
	if pix.R < 230 || pix.G > 20 || pix.B > 20 {
		t.Fatalf("bad color: %v", pix)
	}
}

func TestVideoNV12Colors(t *testing.T) {
	// Odd-sized NV12 (65x49) filled with red (BT.601 limited: Y=81, U=90, V=240),
	// exercising both NV12 scaling to even dimensions and NV12 encoding/preview.
	nv := pixel.NewNV12(65, 49)
	for i := range nv.Y {
		nv.Y[i] = 81
	}
	for i := 0; i < len(nv.UV); i += 2 {
		nv.UV[i], nv.UV[i+1] = 90, 240
	}
	f := newNV12Frame(nv)
	if err := f.validate(); err != nil {
		t.Fatalf("validate NV12: %v", err)
	}
	if p := f.preview().RGBAAt(32, 24); p.R < 230 || p.G > 20 || p.B > 20 {
		t.Fatalf("bad NV12 preview color: %v", p)
	}
	w, h := f.size(1280)
	enc, err := newVideoEncoder(videoVP8, w, h, 15, videoKbps(w, h, 15))
	if err != nil {
		t.Fatal(err)
	}
	defer enc.Close()
	res, err := enc.encode(f, true)
	if err != nil {
		t.Fatal(err)
	}
	dec, err := newVideoDecoder(videoVP8)
	if err != nil {
		t.Fatal(err)
	}
	defer dec.Close()
	img, err := dec.decode(res)
	if err != nil || img == nil {
		t.Fatalf("decode NV12 VP8: %v, %v", img, err)
	}
	if pix := img.RGBAAt(63, 47); pix.R < 230 || pix.G > 20 || pix.B > 20 {
		t.Fatalf("bad decoded NV12 color: %v", pix)
	}
}
