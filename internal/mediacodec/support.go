// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package mediacodec

import (
	"strings"
	"sync"

	"github.com/nsgo-dev/nsgo/core"
)

// GoDecoder names the Go decoders image.go registers, which read
// goImageMIMETypes on every platform.
const GoDecoder = "go"

var goImageMIMETypes = map[string]bool{
	"image/apng": true,
	"image/bmp":  true,
	"image/gif":  true,
	"image/jpeg": true,
	"image/png":  true,
	"image/webp": true,
}

// sameImageFormat pairs media types that name one format: HEIC is HEIF
// holding HEVC, and glycin lists only image/heif for both.
var sameImageFormat = map[string]string{
	"image/heic": "image/heif",
	"image/heif": "image/heic",
}

// nativeImageDecoders holds the names of the platform's decoders that read
// each format, and whether the platform reports its decoders at all.
var nativeImageDecoders = sync.OnceValues(func() (map[string][]string, bool) {
	return imageDecoderNames(core.NativeRuntime().Images)
})

// imageDecoderNames returns, for each format, the names of the decoders
// that are on and read it, in decoders' order, and whether decoders
// reports any decoder.
func imageDecoderNames(decoders []core.ImageDecoder) (map[string][]string, bool) {
	if len(decoders) == 0 {
		return nil, false
	}
	names := map[string][]string{}
	for _, d := range decoders {
		if d.Off != "" {
			continue
		}
		for _, t := range d.MIMETypes {
			t = strings.ToLower(t)
			names[t] = append(names[t], d.Name)
		}
	}
	return names, true
}

// ImageDecoders returns the names of the decoders on this machine that
// read pictures of mimeType, the platform's in the order it tries them and
// then GoDecoder, and whether the platform reports its decoders. It may
// load libraries on its first call.
func ImageDecoders(mimeType string) ([]string, bool) {
	native, reported := nativeImageDecoders()
	return imageDecodersOf(strings.ToLower(bareMIME(mimeType)), native), reported
}

func imageDecodersOf(t string, native map[string][]string) []string {
	names := native[t]
	if len(names) == 0 {
		names = native[sameImageFormat[t]]
	}
	if goImageMIMETypes[t] {
		names = append(names[:len(names):len(names)], GoDecoder)
	}
	return names
}

// CanDecodeImage reports whether this machine decodes pictures of
// mimeType: MediaProbably when a decoder reads it, MediaUnsupported when
// the platform reports its decoders and none does, and MediaMaybe for a
// type that names no format or where the platform reports no decoders, as
// on Android, so only decoding tells.
func CanDecodeImage(mimeType string) core.MediaSupport {
	if unnamedMIME(mimeType) {
		return core.MediaMaybe
	}
	names, reported := ImageDecoders(mimeType)
	return imageSupport(names, reported)
}

// unnamedMIME reports whether mimeType names no format: empty, or bytes
// nothing named, so only reading them tells what they are.
func unnamedMIME(mimeType string) bool {
	t := bareMIME(mimeType)
	return t == "" || strings.EqualFold(t, octetStream)
}

func imageSupport(names []string, reported bool) core.MediaSupport {
	switch {
	case len(names) > 0:
		return core.MediaProbably
	case reported:
		return core.MediaUnsupported
	}
	return core.MediaMaybe
}

// CanPlay reports whether the platform's players play video or audio of
// mimeType, codecs included (core.CanPlayMedia), and MediaMaybe for a type
// that names no format. Audio Crychic decodes to WAV first plays wherever
// WAV does.
func CanPlay(mimeType string) core.MediaSupport {
	if unnamedMIME(mimeType) {
		return core.MediaMaybe
	}
	if f, ok := LookupFormat(mimeType); ok && f.PlaybackDecode {
		return core.CanPlayMedia("audio/wav")
	}
	return core.CanPlayMedia(mimeType)
}

// PlaybackDecoders returns the names of what decodes video or audio of
// mimeType, codecs included, in the order the platform tries them
// (core.MediaDecoders), or GoDecoder for audio Crychic decodes itself.
func PlaybackDecoders(mimeType string) []string {
	if f, ok := LookupFormat(mimeType); ok && f.PlaybackDecode {
		return []string{GoDecoder}
	}
	return core.MediaDecoders(mimeType)
}
