// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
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

	if p := BuildMessagePreview(msg, "", true); p.Kind != state.PreviewVoice {
		t.Fatalf("voice preview kind = %v", p.Kind)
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

func TestPlayableAudioFileDecodesOggOnce(t *testing.T) {
	t.Parallel()
	var ogg bytes.Buffer
	enc, err := voicemsg.NewEncoder(&ogg)
	if err != nil {
		t.Fatal(err)
	}
	if err := enc.Write(make([]int16, 48000)); err != nil {
		t.Fatal(err)
	}
	if _, err := enc.Close(); err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{"/voice": ogg.Bytes(), "/song": []byte("ID3 not ogg")}
	var requests atomic.Int32
	mm, _ := newCachedMediaManager(t, 1<<24, func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		_, _ = w.Write(files["/"+filepath.Base(r.URL.Path)])
	})
	ctx := context.Background()
	voice := FileRef{MXC: "mxc://example.org/voice", MIME: "audio/ogg"}
	first, err := mm.PlayableAudioFile(ctx, voice, nil)
	if err != nil {
		t.Fatal(err)
	}
	path := first.Path
	if len(first.Waveform) == 0 {
		t.Fatal("decoding measured no waveform")
	}
	head, err := os.ReadFile(path)
	if err != nil || filepath.Ext(path) != ".wav" || string(head[:4]) != "RIFF" {
		t.Fatalf("playable copy %q is no WAV: %v", path, err)
	}
	if again, err := mm.PlayableAudioFile(ctx, voice, nil); err != nil || again.Path != path || requests.Load() != 1 {
		t.Fatalf("second call = %q, %v after %d requests; want the cached %q", again.Path, err, requests.Load(), path)
	}

	song := FileRef{MXC: "mxc://example.org/song", Name: "song.mp3", MIME: "audio/mpeg"}
	other, err := mm.PlayableAudioFile(ctx, song, nil)
	if err != nil || filepath.Ext(other.Path) != ".mp3" {
		t.Fatalf("other audio = %q, %v; want its own copy", other.Path, err)
	}
}
