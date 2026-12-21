// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"testing"

	"maunium.net/go/mautrix/event"

	"crychic/internal/state"
)

func TestDecodedMIME(t *testing.T) {
	t.Parallel()
	enc := &event.EncryptedFileInfo{}
	animated := true
	for _, test := range []struct {
		name string
		m    state.Message
		want string
	}{
		{"unencrypted picture takes the homeserver's thumbnail", state.Message{MsgType: string(event.MsgImage), MediaMXC: "mxc://a/b", MediaMime: "image/heic"}, ""},
		{"encrypted picture shows its thumbnail", state.Message{MsgType: string(event.MsgImage), MediaMXC: "mxc://a/b", MediaFile: enc, MediaMime: "image/heic", MediaThumbMXC: "mxc://a/t", MediaThumbFile: enc, MediaThumbMime: "image/jpeg"}, "image/jpeg"},
		{"encrypted picture without a thumbnail shows itself", state.Message{MsgType: string(event.MsgImage), MediaMXC: "mxc://a/b", MediaFile: enc, MediaMime: "image/heic"}, "image/heic"},
		{"animation plays from its upload", state.Message{MsgType: string(event.MsgImage), MediaMXC: "mxc://a/b", MediaMime: "image/gif", MediaAnimated: &animated}, "image/gif"},
		{"sticker shows its upload", state.Message{MsgType: string(event.MsgImage), IsSticker: true, MediaMXC: "mxc://a/b", MediaMime: "image/webp"}, "image/webp"},
	} {
		if got := MessageMediaRef(&test.m, 720).DecodedMIME(); got != test.want {
			t.Errorf("%s: DecodedMIME() = %q, want %q", test.name, got, test.want)
		}
	}
}
