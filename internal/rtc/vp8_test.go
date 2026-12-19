// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtc

import (
	"github.com/thesyncim/govpx"
	"testing"
)

func TestVideoColors(t *testing.T) {
	const stride = 65*4 + 8
	f := bgraFrame{make([]byte, stride*49), 65, 49, stride}
	for y := range f.h {
		for x := range f.w {
			f.pixels[y*stride+x*4+2] = 255
		}
	}
	w, h := f.size()
	src := newI420(w, h)
	if err := f.convert(src); err != nil {
		t.Fatal(err)
	}
	enc, err := newVideoEncoder(w, h, 15)
	if err != nil {
		t.Fatal(err)
	}
	defer enc.Close()
	res, err := enc.EncodeInto(make([]byte, 65536), src, 0, 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	dec, err := govpx.NewVP8Decoder(govpx.DecoderOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer dec.Close()
	if err := dec.Decode(res.Data); err != nil {
		t.Fatal(err)
	}
	img, ok := dec.NextFrame()
	if !ok {
		t.Fatal("no video frame")
	}
	pix := rgbaFrame(img).RGBAAt(63, 47)
	if pix.R < 230 || pix.G > 20 || pix.B > 20 {
		t.Fatalf("bad color: %v", pix)
	}
}
