// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package mediacodec

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
)

func TestImageDecoders(t *testing.T) {
	t.Parallel()
	native, reported := imageDecoderNames([]core.ImageDecoder{
		{Name: "glycin", MIMETypes: []string{"image/heif", "Image/AVIF", "image/png"}},
		{Name: "off", MIMETypes: []string{"image/tiff"}, Off: "disabled"},
	})
	if !reported {
		t.Fatal("decoders not reported")
	}
	for _, test := range []struct {
		mime string
		want []string
	}{
		{"image/png", []string{"glycin", GoDecoder}},
		{"image/avif", []string{"glycin"}},
		{"image/heic", []string{"glycin"}},
		{"image/tiff", nil},
	} {
		if got := imageDecodersOf(test.mime, native); !slices.Equal(got, test.want) {
			t.Errorf("imageDecodersOf(%s) = %v, want %v", test.mime, got, test.want)
		}
	}
	if got := native["image/png"]; !slices.Equal(got, []string{"glycin"}) {
		t.Errorf("imageDecodersOf changed the native list to %v", got)
	}
	if _, reported := imageDecoderNames(nil); reported {
		t.Error("no decoders reported as reported")
	}
}

func TestUnnamedTypesAreMaybe(t *testing.T) {
	t.Parallel()
	for _, mime := range []string{"", " ", "application/octet-stream", "Application/Octet-Stream; x=y"} {
		if got := CanDecodeImage(mime); got != core.MediaMaybe {
			t.Errorf("CanDecodeImage(%q) = %v, want maybe", mime, got)
		}
		if got := CanPlay(mime); got != core.MediaMaybe {
			t.Errorf("CanPlay(%q) = %v, want maybe", mime, got)
		}
	}
}

func TestPlaybackFollowsFFmpeg(t *testing.T) {
	t.Parallel()
	if _, ok := videoDecoders(); !ok {
		t.Skip("FFmpeg does not load here")
	}
	if got := PlaybackDecoders(`audio/ogg; codecs="opus"`); !slices.Equal(got, []string{FFmpegDecoder}) {
		t.Errorf("PlaybackDecoders(Ogg Opus) = %v, want %s", got, FFmpegDecoder)
	}
	for mime, want := range map[string]core.MediaSupport{
		`audio/ogg; codecs="opus"`:       core.MediaProbably,
		`video/webm; codecs="vp9, opus"`: core.MediaProbably,
		"video/mp4":                      core.MediaMaybe,
		`video/mp4; codecs="xyz1"`:       core.MediaUnsupported,
		"video/x-msvideo":                core.MediaUnsupported,
	} {
		if got := CanPlay(mime); got != want {
			t.Errorf("CanPlay(%q) = %v, want %v", mime, got, want)
		}
	}
}

func TestImageSupport(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		names    []string
		reported bool
		want     core.MediaSupport
	}{
		{[]string{GoDecoder}, false, core.MediaProbably},
		{nil, true, core.MediaUnsupported},
		{nil, false, core.MediaMaybe},
	} {
		if got := imageSupport(test.names, test.reported); got != test.want {
			t.Errorf("imageSupport(%v, %v) = %v, want %v", test.names, test.reported, got, test.want)
		}
	}
}
