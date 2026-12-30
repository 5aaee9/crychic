// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtc

import (
	"os"
	"testing"

	"github.com/pion/rtcp"
	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4"
)

// matchesDecodedDimension reports whether a decoded frame's width or height
// matches the encoded dimension, allowing small hardware encoder alignment
// padding (for example AMD VCN4 av1_vaapi padding 360p to 362p, or 16px
// macroblock alignment).
func matchesDecodedDimension(got, want int) bool {
	return got >= want && got <= want+16
}

func TestHardwareVideo(t *testing.T) {
	if os.Getenv("CRYCHIC_TEST_VIDEO_HW") != "1" {
		t.Skip("requires video hardware")
	}
	for _, codec := range []videoCodec{videoH264, videoAV1, videoHEVC, videoVP9} {
		t.Run(videoFormats[codec].codec, func(t *testing.T) {
			for _, size := range [][2]int{{960, 540}, {3840, 2160}} {
				w, h := size[0], size[1]
				enc, err := newVideoEncoder(codec, w, h, 60, videoKbps(w, h, 60))
				if err != nil {
					if codec != videoH264 && w == 960 {
						t.Skip(err)
					}
					t.Fatal(err)
				}
				defer enc.Close()
				dec, err := newVideoDecoder(codec)
				if err != nil {
					t.Fatal(err)
				}
				defer dec.Close()
				f := newBGRAFrame(make([]byte, w*h*4), w, h, w*4)
				for i := 2; i < len(f.bgra.Pix); i += 4 {
					f.bgra.Pix[i] = 255
				}
				for i := range 5 {
					if i == 3 {
						if err := enc.SetBitRate(videoKbps(w, h, 60) * 1000 / 2); err != nil {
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
					if img == nil || !matchesDecodedDimension(img.Rect.Dx(), w) || !matchesDecodedDimension(img.Rect.Dy(), h) || img.RGBAAt(10, 10).R < 230 {
						t.Fatalf("%dx%d frame %d failed (got %v)", w, h, i, img)
					}
				}
			}
		})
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
		got := feed.track.Codec().MimeType
		if (k.mesh != nil || !k.encrypted) && os.Getenv("CRYCHIC_TEST_AV1") == "1" && got != webrtc.MimeTypeAV1 {
			t.Fatalf("expected AV1, got %s", got)
		}
		if codec, ok := parseVideoCodec(got); !ok || codec == videoVP8 || codec == videoAV1 && k.encrypted && k.mesh == nil {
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

func TestMeshCodecIntersection(t *testing.T) {
	var v videoCapture
	offer := func(cs ...videoCodec) []webrtc.RTPCodecParameters {
		var ps []webrtc.RTPCodecParameters
		for _, c := range cs {
			ps = append(ps, webrtc.RTPCodecParameters{RTPCodecCapability: videoFormats[c].capability})
		}
		return ps
	}
	for _, tc := range []struct {
		peer []webrtc.RTPCodecParameters
		want videoCodec
	}{
		{offer(videoVP8, videoH264, videoAV1), videoAV1},
		{offer(videoVP8, videoH264, videoHEVC), videoHEVC},
		{offer(videoAV1, videoHEVC, videoVP8), videoHEVC},
		{offer(videoH264, videoVP9, videoVP8), videoH264},
		{offer(videoVP9, videoVP8), videoVP9},
		{offer(videoH264, videoVP8), videoVP8},
		{offer(videoAV1, videoH264, videoVP8), videoVP8},
	} {
		current := videoCodec(v.minimum.Load())
		v.fallback(meshCodec(current, tc.peer))
		if got := videoCodec(v.minimum.Load()); got != tc.want {
			t.Fatalf("got %v want %v", got, tc.want)
		}
	}
}

func TestVideoPacketLossRecovery(t *testing.T) {
	if os.Getenv("CRYCHIC_TEST_VIDEO_HW") != "1" {
		t.Skip("requires video hardware")
	}
	for _, codec := range []videoCodec{videoAV1, videoH264, videoHEVC, videoVP9} {
		t.Run(videoFormats[codec].codec, func(t *testing.T) {
			const w, h = 960, 540
			enc, err := newVideoEncoder(codec, w, h, 30, 3000)
			if err != nil {
				t.Skip(err)
			}
			defer enc.Close()
			dec, err := newVideoDecoder(codec)
			if err != nil {
				t.Fatal(err)
			}
			defer dec.Close()
			f := newBGRAFrame(make([]byte, w*h*4), w, h, w*4)
			for i := 2; i < len(f.bgra.Pix); i += 4 {
				f.bgra.Pix[i] = 255
			}
			p := rtp.NewPacketizerWithOptions(256, videoPayloader(codec), rtp.NewFixedSequencer(65530), 90000, rtp.WithTimestamp(0))
			sb := videoSamples(codec)
			var feedback videoCapture
			lost := false
			for i := range 25 {
				if i == 2 {
					for x := 0; x < len(f.bgra.Pix); x += 4 {
						f.bgra.Pix[x] = byte(x / 16)
						f.bgra.Pix[x+2] = byte(x / 128)
					}
				}
				if i == 3 {
					for x := 0; x < len(f.bgra.Pix); x += 4 {
						f.bgra.Pix[x] = 255
						f.bgra.Pix[x+2] = 0
					}
				}
				data, err := enc.encode(f, i == 0 || i == 2 || feedback.force.Swap(false))
				if err != nil {
					t.Fatal(err)
				}
				packets := p.Packetize(data, 3000)
				if i == 2 && len(packets) < 3 {
					t.Fatal("expected a fragmented keyframe")
				}
				for j, pkt := range packets {
					if i == 2 && j == len(packets)/2 {
						continue
					}
					sb.Push(pkt)
				}
				for sample := sb.Pop(); sample != nil; sample = sb.Pop() {
					if sample.PrevDroppedPackets > 0 {
						lost = true
						feedback.feedback(&rtcp.PictureLossIndication{})
						continue
					}
					if sample.PacketTimestamp >= 2*3000 && !lost {
						continue
					}
					img, err := dec.decode(sample.Data)
					if lost && err == nil && img != nil && img.RGBAAt(10, 10).B > 220 {
						t.Logf("recovered at frame %d", i)
						return
					}
				}
			}
			t.Fatalf("did not recover after loss, detected=%t", lost)
		})
	}
}

func TestVideoKeyframe(t *testing.T) {
	for _, tc := range []struct {
		name      string
		codec     videoCodec
		data      []byte
		reduced   bool
		wantKey   bool
		wantParam bool
		wantRed   bool
	}{
		{"vp9 key", videoVP9, []byte{0x82}, false, true, false, false},
		{"vp9 inter", videoVP9, []byte{0x86}, false, false, false, false},
		{"vp9 existing", videoVP9, []byte{0x88}, false, false, false, false},
		{"vp8 key", videoVP8, []byte{0x00}, false, true, false, false},
		{"vp8 inter", videoVP8, []byte{0x01}, false, false, false, false},
		{"h264 sps pps", videoH264, []byte{0, 0, 0, 1, 0x67, 0x42, 0, 0, 1, 0x68, 0xce}, false, false, true, false},
		{"h264 sps idr", videoH264, []byte{0, 0, 0, 1, 0x67, 0x42, 0, 0, 0, 1, 0x65, 0x88}, false, true, false, false},
		{"h264 non-idr", videoH264, []byte{0, 0, 0, 1, 0x41, 0x9a}, false, false, false, false},
		{"h264 sps non-idr", videoH264, []byte{0, 0, 0, 1, 0x67, 0x42, 0, 0, 1, 0x41, 0x9a}, false, false, false, false},
		{"hevc vps sps", videoHEVC, []byte{0, 0, 0, 1, 0x40, 0x01, 0, 0, 1, 0x42, 0x01}, false, false, true, false},
		{"hevc idr", videoHEVC, []byte{0, 0, 0, 1, 0x26, 0x01, 0xaf}, false, true, false, false},
		{"hevc cra", videoHEVC, []byte{0, 0, 0, 1, 0x2a, 0x01, 0xaf}, false, true, false, false},
		{"hevc trail", videoHEVC, []byte{0, 0, 0, 1, 0x02, 0x01, 0xaf}, false, false, false, false},
		{"av1 seq only", videoAV1, []byte{0x0a, 0x01, 0x00}, false, false, true, false},
		{"av1 seq reduced still", videoAV1, []byte{0x0a, 0x01, 0x08}, false, false, true, true},
		{"av1 shown keyframe", videoAV1, []byte{0x32, 0x01, 0x10}, false, true, false, false},
		{"av1 hidden keyframe", videoAV1, []byte{0x32, 0x01, 0x00}, false, false, false, false},
		{"av1 interframe", videoAV1, []byte{0x32, 0x01, 0x30}, false, false, false, false},
		{"av1 show existing", videoAV1, []byte{0x32, 0x01, 0x80}, false, false, false, false},
		{"av1 reduced still frame", videoAV1, []byte{0x32, 0x01, 0x30}, true, true, false, true},
		{"av1 truncated", videoAV1, []byte{0x32, 0x05, 0x10}, false, false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			red := tc.reduced
			key, param := videoKeyframe(tc.codec, tc.data, &red)
			if key != tc.wantKey || param != tc.wantParam || red != tc.wantRed {
				t.Fatalf("got (key=%t, param=%t, reduced=%t), want (%t, %t, %t)", key, param, red, tc.wantKey, tc.wantParam, tc.wantRed)
			}
		})
	}
}
