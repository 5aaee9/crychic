// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"encoding/json/v2"
	"slices"
	"testing"
	"time"

	"github.com/tidwall/gjson"
	"maunium.net/go/mautrix/event"

	"crychic/internal/state"
	"crychic/internal/voicemsg"
)

func TestMarkVoiceWritesElementShape(t *testing.T) {
	t.Parallel()
	content := &event.MessageEventContent{MsgType: event.MsgFile, Body: voiceFilename, Info: &event.FileInfo{MimeType: "application/ogg"}}
	markVoice(content, voicemsg.Result{Duration: 2500 * time.Millisecond, Waveform: []int{0, 512, 1024}})
	raw, err := json.Marshal(content)
	if err != nil {
		t.Fatal(err)
	}
	got := gjson.ParseBytes(raw)
	for path, want := range map[string]string{
		"msgtype":       "m.audio",
		"info.mimetype": "audio/ogg",
		"info.duration": "2500",
		"org\\.matrix\\.msc1767\\.audio.duration": "2500",
		"org\\.matrix\\.msc1767\\.audio.waveform": "[0,512,1024]",
		"org\\.matrix\\.msc3245\\.voice":          "{}",
	} {
		if v := got.Get(path).Raw; v != want && got.Get(path).Str != want {
			t.Errorf("%s = %s, want %s", path, v, want)
		}
	}
}

func TestApplyMessageMediaReadsVoice(t *testing.T) {
	t.Parallel()
	// As Element Web sends one: no info.duration, only the audio block's.
	content := gjson.Parse(`{
		"msgtype": "m.audio", "body": "Voice message",
		"url": "mxc://example.org/voice",
		"info": {"mimetype": "audio/ogg", "size": 4000},
		"org.matrix.msc1767.audio": {"duration": 3200, "waveform": [10, -4, 300]},
		"org.matrix.msc3245.voice": {}
	}`)
	msg := &state.Message{MsgType: string(event.MsgAudio)}
	applyMessageMedia(msg, content)
	if !msg.IsVoice || msg.MediaDuration != 3200*time.Millisecond || !slices.Equal(msg.MediaWaveform, []int{10, 0, 300}) {
		t.Fatalf("voice = %v, duration %v, waveform %v", msg.IsVoice, msg.MediaDuration, msg.MediaWaveform)
	}

	if p := BuildMessagePreview(msg, "", true); p.Kind != state.PreviewVoice || p.Text != "" {
		t.Fatalf("voice preview = %+v, want PreviewVoice with empty text", p)
	}

	captioned := &state.Message{MsgType: string(event.MsgAudio), Body: "Meet at three."}
	applyMessageMedia(captioned, gjson.Parse(`{
		"msgtype": "m.audio", "body": "Meet at three.", "filename": "Voice message.ogg",
		"url": "mxc://example.org/voice2",
		"info": {"mimetype": "audio/ogg", "size": 4000},
		"org.matrix.msc1767.audio": {"duration": 2100, "waveform": [10, 200]},
		"org.matrix.msc3245.voice": {}
	}`))
	if p := BuildMessagePreview(captioned, "", true); p.Kind != state.PreviewVoice || p.Text != "Meet at three." {
		t.Fatalf("captioned voice preview = %+v, want PreviewVoice with caption", p)
	}

	plain := &state.Message{MsgType: string(event.MsgAudio)}
	applyMessageMedia(plain, gjson.Parse(`{"msgtype": "m.audio", "url": "mxc://example.org/a", "info": {"duration": 5000}}`))
	if plain.IsVoice || plain.MediaWaveform != nil || plain.MediaDuration != 5*time.Second {
		t.Fatalf("plain audio = %v, %v, %v", plain.IsVoice, plain.MediaWaveform, plain.MediaDuration)
	}
	if p := BuildMessagePreview(plain, "", true); p.Kind != state.PreviewAudio {
		t.Fatalf("audio preview kind = %v", p.Kind)
	}
}
