// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/event"

	"crychic/internal/state"
)

// stubMediaSupport makes this machine unable to read the listed picture
// and playback types, and unsure of every other, so tests do not depend on
// the host's decoders and players.
func stubMediaSupport(t *testing.T, unsupported ...string) {
	t.Helper()
	savedDecode, savedPlay := canDecodeImage, canPlay
	t.Cleanup(func() { canDecodeImage, canPlay = savedDecode, savedPlay })
	answer := func(mime string) core.MediaSupport {
		for _, u := range unsupported {
			if mime == u {
				return core.MediaUnsupported
			}
		}
		return core.MediaMaybe
	}
	canDecodeImage, canPlay = answer, answer
}

func TestUnshowableMediaIsAFileCard(t *testing.T) {
	stubMediaSupport(t, "image/heic", "video/webm", "audio/ogg")
	enc := &event.EncryptedFileInfo{}
	heic := &state.Message{MsgType: string(event.MsgImage), MediaMXC: "mxc://a/heic", MediaFile: enc, MediaMime: "image/heic"}
	heicThumb := &state.Message{MsgType: string(event.MsgImage), MediaMXC: "mxc://a/heic", MediaFile: enc, MediaMime: "image/heic",
		MediaThumbMXC: "mxc://a/t", MediaThumbFile: enc, MediaThumbMime: "image/jpeg"}
	served := &state.Message{MsgType: string(event.MsgImage), MediaMXC: "mxc://a/heic", MediaMime: "image/heic"}
	webm := &state.Message{MsgType: string(event.MsgVideo), MediaMXC: "mxc://a/webm", MediaMime: "video/webm"}
	mp4 := &state.Message{MsgType: string(event.MsgVideo), MediaMXC: "mxc://a/mp4", MediaMime: "video/mp4"}
	voice := &state.Message{MsgType: string(event.MsgAudio), IsVoice: true, MediaMXC: "mxc://a/ogg", MediaMime: "audio/ogg"}

	for _, test := range []struct {
		name                 string
		m                    *state.Message
		image, video, attach bool
	}{
		{"encrypted HEIC with no thumbnail", heic, false, false, true},
		{"encrypted HEIC with a JPEG thumbnail", heicThumb, true, false, false},
		{"unencrypted HEIC the homeserver thumbnails", served, true, false, false},
		{"WebM video", webm, false, false, true},
		{"MP4 video", mp4, false, true, false},
	} {
		if got := isImageMessage(test.m); got != test.image {
			t.Errorf("%s: isImageMessage = %v, want %v", test.name, got, test.image)
		}
		if got := isVideoMessage(test.m); got != test.video {
			t.Errorf("%s: isVideoMessage = %v, want %v", test.name, got, test.video)
		}
		if got := isAttachmentMessage(test.m); got != test.attach {
			t.Errorf("%s: isAttachmentMessage = %v, want %v", test.name, got, test.attach)
		}
	}
	if isVoiceMessage(voice) || !isAttachmentMessage(voice) {
		t.Error("an unplayable voice message is not a file card")
	}
	audio := &state.Message{MsgType: string(event.MsgAudio), MediaMXC: "mxc://a/ogg", MediaMime: "audio/ogg"}
	if isAudioFileMessage(audio) || !isAttachmentMessage(audio) {
		t.Error("an unplayable audio message is not a file card")
	}
	mp3 := &state.Message{MsgType: string(event.MsgAudio), MediaMXC: "mxc://a/mp3", MediaMime: "audio/mpeg"}
	if !isAudioFileMessage(mp3) || !isInlineAudioMessage(mp3) {
		t.Error("a playable non-voice audio message should render inline")
	}
	if galleryVisual(state.MediaItem{Type: event.MsgImage, MXC: "mxc://a/heic", File: enc, MIME: "image/heic"}) {
		t.Error("an undecodable gallery picture shows as a picture")
	}
}
