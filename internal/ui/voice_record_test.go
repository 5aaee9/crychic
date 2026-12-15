// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/matrix"
	"crychic/internal/state"
	"crychic/internal/voicemsg"
)

type voiceSpy struct {
	mu      sync.Mutex
	header  string
	result  voicemsg.Result
	path    string
	sent    []id.RoomID
	replyTo *state.ReplyRef
}

func (s *voiceSpy) UploadVoice(_ context.Context, _ id.RoomID, path string, res voicemsg.Result, _ func(int64, int64)) (*matrix.UploadedMedia, error) {
	head := make([]byte, 4)
	if f, err := os.Open(path); err == nil {
		_, _ = f.Read(head)
		_ = f.Close()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.header, s.result, s.path = string(head), res, path
	return &matrix.UploadedMedia{Content: &event.MessageEventContent{MsgType: event.MsgAudio}}, nil
}

func (s *voiceSpy) SendMedia(_ context.Context, rid id.RoomID, _ *matrix.UploadedMedia, _ string, _ bool, rel matrix.Relation) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sent = append(s.sent, rid)
	s.replyTo = rel.ReplyTo
	return nil
}

func (s *voiceSpy) sentCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.sent)
}

func startVoiceApp(t *testing.T) (*App, *nsgotest.App, *nsgotest.Microphone, *voiceSpy, id.RoomID) {
	t.Helper()
	rid := id.RoomID("!voice:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "VoiceRoom"}
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(t.TempDir(), config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	spy := &voiceSpy{}
	a.voiceSendHook = spy
	mic := &nsgotest.Microphone{}
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1100, 720), nsgotest.MicrophoneInput(mic))
	app.Settle()
	return a, app, mic, spy, rid
}

func startRecording(t *testing.T, app *nsgotest.App, mic *nsgotest.Microphone) {
	t.Helper()
	app.Press("id:composer-voice-record")
	app.WaitFor("id:composer-voice", 5*time.Second)
	app.WaitUntil(5*time.Second, mic.Capturing)
}

func TestVoiceMessageRecordAndSend(t *testing.T) {
	a, app, mic, spy, rid := startVoiceApp(t)
	reply := &state.ReplyRef{EventID: "$parent", Sender: "@alice:example.org"}
	a.composer.replyTo.Set(reply)
	app.Settle()

	startRecording(t, app, mic)
	mic.Emit(make([]int16, 48000*3/2))
	app.WaitUntil(5*time.Second, func() bool { return app.Find("id:composer-voice-time").Text == "0:02" })

	app.Press("id:composer-voice-send")
	app.WaitForGone("id:composer-voice", 10*time.Second)
	if mic.Capturing() {
		t.Fatal("the microphone still records after sending")
	}
	spy.mu.Lock()
	defer spy.mu.Unlock()
	if len(spy.sent) != 1 || spy.sent[0] != rid {
		t.Fatalf("sent to %v, want %s once", spy.sent, rid)
	}
	if spy.header != "OggS" || spy.result.Duration != 1500*time.Millisecond || len(spy.result.Waveform) != 30 {
		t.Fatalf("uploaded %q, %+v", spy.header, spy.result)
	}
	if spy.replyTo != reply || a.composer.replyTo.GetUntracked() != nil {
		t.Fatalf("reply %v, composer still replying: %v", spy.replyTo, a.composer.replyTo.GetUntracked())
	}
	if _, err := os.Stat(spy.path); !os.IsNotExist(err) {
		t.Fatalf("the recording's file is still there: %v", err)
	}
	app.Find("id:composer-voice-record")
}

func TestVoiceMessageDiscard(t *testing.T) {
	a, app, mic, spy, _ := startVoiceApp(t)
	startRecording(t, app, mic)
	mic.Emit(make([]int16, 48000))
	app.Press("id:composer-voice-discard")
	app.WaitForGone("id:composer-voice", 5*time.Second)
	app.WaitUntil(5*time.Second, func() bool { return !mic.Capturing() })
	if spy.sentCount() != 0 || a.composer.recorder != nil {
		t.Fatalf("discarding sent %d messages, recorder %v", spy.sentCount(), a.composer.recorder)
	}
}

func TestVoiceMessageTooShortIsDropped(t *testing.T) {
	_, app, mic, spy, _ := startVoiceApp(t)
	startRecording(t, app, mic)
	mic.Emit(make([]int16, 4800))
	app.Press("id:composer-voice-send")
	app.WaitForGone("id:composer-voice", 5*time.Second)
	if spy.sentCount() != 0 {
		t.Fatal("a recording under a second was sent")
	}
}

func TestVoiceMicHidesWhileDrafting(t *testing.T) {
	a, app, _, _, _ := startVoiceApp(t)
	app.Find("id:composer-voice-record")
	a.composer.text.Set("hello")
	app.Settle()
	if app.Exists("id:composer-voice-record") {
		t.Fatal("the microphone shows over a draft")
	}
}
