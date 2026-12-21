// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package mediacodec

import "strings"

// Format is one media format Crychic handles specially. Whether this
// machine reads it is CanDecodeImage's and CanPlay's to say.
type Format struct {
	MIME string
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
	{MIME: "image/apng", Animatable: true},
	{MIME: "image/gif", Animatable: true},
	{MIME: "image/webp", Animatable: true},
	{MIME: SVGMIME, Vector: true},
	{MIME: "audio/ogg", PlaybackDecode: true},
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
