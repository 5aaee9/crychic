// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package mediacodec

import (
	"strings"
	"sync"

	"github.com/nsgo-dev/nsgo/core"
)

// goImageMIMETypes are the formats the Go decoders image.go registers
// read, on every platform.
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

// nativeImageMIMETypes holds the formats the platform's own decoders read,
// and whether the platform reports its decoders at all.
var nativeImageMIMETypes = sync.OnceValues(func() (map[string]bool, bool) {
	return imageMIMETypes(core.NativeRuntime().Images)
})

// imageMIMETypes returns the formats the decoders that are on read, and
// whether decoders reports any decoder.
func imageMIMETypes(decoders []core.ImageDecoder) (map[string]bool, bool) {
	if len(decoders) == 0 {
		return nil, false
	}
	read := map[string]bool{}
	for _, d := range decoders {
		if d.Off != "" {
			continue
		}
		for _, t := range d.MIMETypes {
			read[strings.ToLower(t)] = true
		}
	}
	return read, true
}

// CanDecodeImage reports whether this machine decodes pictures of
// mimeType: MediaProbably when Go's decoders or one of the platform's
// read it, MediaUnsupported when the platform reports its decoders and
// neither does, and MediaMaybe where the platform reports none, as on
// Android, so only decoding tells. It may load libraries on its first
// call.
func CanDecodeImage(mimeType string) core.MediaSupport {
	native, reported := nativeImageMIMETypes()
	return imageSupport(strings.ToLower(bareMIME(mimeType)), native, reported)
}

func imageSupport(t string, native map[string]bool, reported bool) core.MediaSupport {
	switch {
	case goImageMIMETypes[t], native[t], native[sameImageFormat[t]]:
		return core.MediaProbably
	case reported:
		return core.MediaUnsupported
	}
	return core.MediaMaybe
}

// CanPlay reports whether the platform's players play video or audio of
// mimeType (core.CanPlayMedia). Audio Crychic decodes to WAV first plays
// wherever WAV does.
func CanPlay(mimeType string) core.MediaSupport {
	if f, ok := LookupFormat(mimeType); ok && f.PlaybackDecode {
		return core.CanPlayMedia("audio/wav")
	}
	return core.CanPlayMedia(mimeType)
}
