// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package mediacodec

import "strings"

// Decoder names what turns a format into pixels or sound.
type Decoder string

const (
	// DecoderNative is the platform's own decoder: ImageIO on Apple
	// platforms, glycin on Linux and WIC on Windows for pictures;
	// AVFoundation, GStreamer, Media Foundation and MediaMetadataRetriever
	// for video and audio. On Linux glycin and GStreamer are optional, so
	// a format only they read fails where they are missing.
	DecoderNative Decoder = "native"
	// DecoderGo is a decoder compiled into Crychic, which reads the format
	// on every platform.
	DecoderGo Decoder = "go"
	// DecoderVector is the UI's SVG renderer.
	DecoderVector Decoder = "vector"
)

// Format is one media format Crychic knows: how it shows and which
// decoders read it, in the order Crychic tries them.
type Format struct {
	MIME string
	// Decoders lists the decoders that read the format, tried in order.
	Decoders []Decoder
	// Animatable is set for a format that may hold an animation, which
	// plays from its bytes on the native player.
	Animatable bool
	// Vector is set for a format the UI draws as vectors.
	Vector bool
	// PlaybackDecode is set for audio Crychic decodes to WAV before
	// playing, because few platform players read it.
	PlaybackDecode bool
}

// Formats lists the media formats Crychic handles specially. A picture
// not listed still goes to the native decoder, then Go's; other video and
// audio go to the native player as they are.
var Formats = []Format{
	{MIME: "image/jpeg", Decoders: []Decoder{DecoderNative, DecoderGo}},
	{MIME: "image/png", Decoders: []Decoder{DecoderNative, DecoderGo}},
	{MIME: "image/apng", Decoders: []Decoder{DecoderNative, DecoderGo}, Animatable: true},
	{MIME: "image/gif", Decoders: []Decoder{DecoderNative, DecoderGo}, Animatable: true},
	{MIME: "image/webp", Decoders: []Decoder{DecoderNative, DecoderGo}, Animatable: true},
	{MIME: "image/bmp", Decoders: []Decoder{DecoderNative, DecoderGo}},
	{MIME: "image/avif", Decoders: []Decoder{DecoderNative}},
	{MIME: "image/heic", Decoders: []Decoder{DecoderNative}},
	{MIME: "image/heif", Decoders: []Decoder{DecoderNative}},
	{MIME: "image/tiff", Decoders: []Decoder{DecoderNative}},
	{MIME: SVGMIME, Decoders: []Decoder{DecoderVector}, Vector: true},
	{MIME: "audio/ogg", Decoders: []Decoder{DecoderGo}, PlaybackDecode: true},
}

// LookupFormat returns the entry of Formats for mimeType, ignoring case
// and parameters.
func LookupFormat(mimeType string) (Format, bool) {
	t := strings.ToLower(bareMIME(mimeType))
	for _, f := range Formats {
		if f.MIME == t {
			return f, true
		}
	}
	return Format{}, false
}

// IsAnimatableMIME reports whether mimeType names a format that may hold
// an animation.
func IsAnimatableMIME(mimeType string) bool {
	f, ok := LookupFormat(mimeType)
	return ok && f.Animatable
}

// IsVectorMIME reports whether mimeType names a format the UI draws as
// vectors.
func IsVectorMIME(mimeType string) bool {
	f, ok := LookupFormat(mimeType)
	return ok && f.Vector
}

// AudioPlaybackMIME returns the audio format header, a file's first bytes,
// shows for playback: audio/ogg for an Ogg stream, or "" when it is none
// of the audio formats Formats lists.
func AudioPlaybackMIME(header []byte) string {
	if len(header) >= 4 && string(header[:4]) == "OggS" {
		return "audio/ogg"
	}
	return ""
}

// NeedsPlaybackDecode reports whether the audio whose first bytes are
// header must be decoded to WAV before the platform's player reads it.
func NeedsPlaybackDecode(header []byte) bool {
	f, ok := LookupFormat(AudioPlaybackMIME(header))
	return ok && f.PlaybackDecode
}
