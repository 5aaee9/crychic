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

func TestPlaybackDecodersNamesGoForAudioItDecodes(t *testing.T) {
	t.Parallel()
	if got := PlaybackDecoders(`audio/ogg; codecs="opus"`); !slices.Equal(got, []string{GoDecoder}) {
		t.Errorf("PlaybackDecoders(Ogg Opus) = %v, want %s", got, GoDecoder)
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
