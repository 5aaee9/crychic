// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package mediacodec

import (
	"mime"
	"strings"
	"sync"

	"github.com/nsgo-dev/nsgo-media/codec"
	"github.com/nsgo-dev/nsgo/core"
)

// FFmpegDecoder names FFmpeg's own decoders, which play the audio codecs
// and every video codec no hardware decoder takes.
const FFmpegDecoder = "ffmpeg"

// playableContainers are the containers the FFmpeg build Crychic ships
// demuxes.
var playableContainers = map[string]bool{
	"video/mp4": true, "video/quicktime": true, "video/webm": true,
	"video/x-matroska": true, "video/ogg": true,
	"audio/mp4": true, "audio/aac": true, "audio/mpeg": true, "audio/ogg": true,
	"audio/opus": true, "audio/webm": true, "audio/wav": true, "audio/x-wav": true,
	"audio/flac": true, "audio/x-flac": true,
}

// audioCodecs are the RFC 6381 audio codec names FFmpeg decodes itself.
var audioCodecs = []string{"opus", "vorbis", "flac", "mp3", "mp4a", "pcm", "alac"}

// videoCodecs maps RFC 6381 video codec name prefixes to nsgo-media's.
var videoCodecs = map[string]string{
	"avc1": codec.H264, "avc3": codec.H264,
	"hev1": codec.HEVC, "hvc1": codec.HEVC,
	"av01": codec.AV1,
	"vp8":  codec.VP8, "vp08": codec.VP8,
	"vp9": codec.VP9, "vp09": codec.VP9,
}

// videoDecoders holds nsgo-media's video decoders by codec, and whether
// FFmpeg loaded at all.
var videoDecoders = sync.OnceValues(func() (map[string][]string, bool) {
	caps, err := codec.Decoders()
	if err != nil {
		return nil, false
	}
	out := map[string][]string{}
	for _, c := range caps {
		out[c.Codec] = append(out[c.Codec], c.Name)
	}
	return out, true
})

// CanPlay reports whether nsgo-media plays video or audio of mimeType,
// codecs included, and MediaMaybe for a type that names no format.
func CanPlay(mimeType string) core.MediaSupport {
	if unnamedMIME(mimeType) {
		return core.MediaMaybe
	}
	decoders, ok := videoDecoders()
	t, params, err := mime.ParseMediaType(mimeType)
	if !ok || err != nil || !playableContainers[t] {
		return core.MediaUnsupported
	}
	codecs := params["codecs"]
	if codecs == "" {
		return core.MediaMaybe
	}
	for c := range strings.SplitSeq(codecs, ",") {
		if _, known := decodersOf(strings.TrimSpace(c), decoders); !known {
			return core.MediaUnsupported
		}
	}
	return core.MediaProbably
}

// PlaybackDecoders returns the names of what decodes video or audio of
// mimeType's codecs, hardware first, or FFmpegDecoder for a type naming
// none.
func PlaybackDecoders(mimeType string) []string {
	decoders, ok := videoDecoders()
	if !ok {
		return nil
	}
	_, params, _ := mime.ParseMediaType(mimeType)
	var out []string
	for c := range strings.SplitSeq(params["codecs"], ",") {
		if names, known := decodersOf(strings.TrimSpace(c), decoders); known {
			out = append(out, names...)
		}
	}
	if len(out) == 0 {
		out = []string{FFmpegDecoder}
	}
	return out
}

// decodersOf returns the decoders of the RFC 6381 codec name c, and
// whether any decodes it.
func decodersOf(c string, video map[string][]string) ([]string, bool) {
	c = strings.ToLower(c)
	prefix, _, _ := strings.Cut(c, ".")
	if name, ok := videoCodecs[prefix]; ok {
		names := video[name]
		return names, len(names) > 0
	}
	for _, a := range audioCodecs {
		if prefix == a || strings.HasPrefix(prefix, a) {
			return []string{FFmpegDecoder}, true
		}
	}
	return nil, false
}
