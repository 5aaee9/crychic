// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/matrix/media"
	"crychic/internal/state"
	"crychic/internal/transcription"
)

type testVoiceTranscriber struct {
	calls   chan transcription.Request
	results chan transcription.Result
	errs    chan error
}

func newTestVoiceTranscriber() *testVoiceTranscriber {
	return &testVoiceTranscriber{
		calls:   make(chan transcription.Request, 4),
		results: make(chan transcription.Result, 4),
		errs:    make(chan error, 4),
	}
}

func (tr *testVoiceTranscriber) TranscribeFile(ctx context.Context, _ *transcription.Catalog, req transcription.Request) (transcription.Result, error) {
	tr.calls <- req
	select {
	case res := <-tr.results:
		return res, nil
	case err := <-tr.errs:
		return transcription.Result{}, err
	case <-ctx.Done():
		return transcription.Result{}, ctx.Err()
	}
}

func newTranscriptionTestApp(t *testing.T, enabled bool) (*App, *nsgotest.App, *testVoiceTranscriber) {
	t.Helper()
	room := id.RoomID("!voice:example.org")
	msg := &state.Message{
		RoomID:        room,
		EventID:       "$voice1",
		Sender:        "@alice:example.org",
		SenderName:    "Alice",
		Body:          "voice.ogg",
		MsgType:       string(event.MsgAudio),
		IsVoice:       true,
		MediaMXC:      "mxc://example.org/voice1",
		MediaMime:     "audio/ogg",
		MediaDuration: 8 * time.Second,
		MediaWaveform: []int{100, 300, 700, 400, 200},
		Timestamp:     time.Now(),
	}
	store := state.NewStore()
	store.WithLock(func(st *state.Store) {
		st.Account.LoggedIn = true
		st.Account.Verified = true
		st.Account.UserID = "@me:example.org"
		st.Rooms[room] = &state.Room{ID: room, Name: "Voice room"}
		st.UpsertMessageLocked(room, msg)
	})
	prefs := config.DefaultPreferences()
	prefs.Transcription.Enabled = enabled
	app := NewApp(config.Dirs{}, config.NewPrefsStore(nil, prefs), store)
	tr := newTestVoiceTranscriber()
	cat := transcription.NewCatalog(transcription.CatalogConfig{Root: t.TempDir()})
	app.SetTranscription(cat, tr)
	app.voiceFileFn = func(context.Context, media.FileRef) (string, error) {
		return "/tmp/fake-voice.ogg", nil
	}
	app.SetInitialRoom(room)
	ui := nsgotest.Start(t, app.Root, nsgotest.Size(1000, 700))
	ui.Settle()
	return app, ui, tr
}

func TestVoiceMessageTranscriptionButtonAndToggle(t *testing.T) {
	_, ui, tr := newTranscriptionTestApp(t, true)
	ui.Find("id:voice-message")
	ui.Find("id:voice-message-transcribe")

	ui.Press("id:voice-message-transcribe")
	ui.Settle()

	select {
	case req := <-tr.calls:
		if req.AudioPath != "/tmp/fake-voice.ogg" {
			t.Fatalf("AudioPath = %q, want /tmp/fake-voice.ogg", req.AudioPath)
		}
	case <-time.After(uiWaitLimit):
		t.Fatal("timed out waiting for transcription call")
	}
	ui.Find("text:Transcribing…")

	tr.results <- transcription.Result{Text: "Meet at three today.", Language: "en", PackID: "en-es-it-pt"}
	waitUntil(t, ui, "text:Meet at three today.", func() bool { return ui.Exists("text:Meet at three today.") })

	// Pressing the button again hides the transcript without re-running.
	ui.Press("id:voice-message-transcribe")
	ui.Settle()
	if ui.Exists("text:Meet at three today.") {
		t.Fatal("transcript stayed visible after hiding")
	}

	// Pressing again restores the transcript from state without a second call.
	ui.Press("id:voice-message-transcribe")
	ui.Settle()
	ui.Find("text:Meet at three today.")
}

func TestVoiceMessageTranscriptionModelRequiredOpensSettings(t *testing.T) {
	app, ui, tr := newTranscriptionTestApp(t, true)
	ui.Press("id:voice-message-transcribe")
	ui.Settle()
	select {
	case <-tr.calls:
	case <-time.After(uiWaitLimit):
		t.Fatal("timed out waiting for transcription call")
	}
	tr.errs <- &transcription.Error{Kind: transcription.ErrorModelRequired, PackID: "zh", Language: "zh-Hans"}
	waitUntil(t, ui, "id:transcription-error-open-settings", func() bool { return ui.Exists("id:transcription-error-open-settings") })

	ui.Press("id:transcription-error-open-settings")
	ui.Settle()
	if !app.settingsOpen.GetUntracked() {
		t.Fatal("expected settings to open")
	}
	ui.Find("id:transcription-models-summary")

	ui.Press("label:Back")
	ui.Settle()
	ui.Find("id:transcription-enable-row")
	ui.Find("id:transcription-models-row")
}

func TestVoiceMessageTranscribeButtonHiddenWhenDisabled(t *testing.T) {
	_, ui, _ := newTranscriptionTestApp(t, false)
	ui.Find("id:voice-message")
	if ui.Exists("id:voice-message-transcribe") {
		t.Fatal("transcribe button should not render on voice card when transcription is disabled")
	}
}

func TestTranscriptionCommonPacksExistInCatalog(t *testing.T) {
	cat := transcription.NewCatalog(transcription.CatalogConfig{Root: t.TempDir()})
	for _, id := range transcriptionCommonPacks {
		if _, ok := cat.Pack(id); !ok {
			t.Errorf("transcriptionCommonPacks contains unknown pack ID %q", id)
		}
	}
}

func TestCaptionedVoiceMessageHidesInlineTranscribeButton(t *testing.T) {
	room := id.RoomID("!voice:example.org")
	msg := &state.Message{
		RoomID:        room,
		EventID:       "$voice-captioned",
		Sender:        "@alice:example.org",
		SenderName:    "Alice",
		Body:          "Meet at three today.",
		MediaFilename: "Voice message.ogg",
		MsgType:       string(event.MsgAudio),
		IsVoice:       true,
		MediaMXC:      "mxc://example.org/voice-captioned",
		MediaMime:     "audio/ogg",
		MediaDuration: 5 * time.Second,
		MediaWaveform: []int{100, 400, 700, 200},
		Timestamp:     time.Now(),
	}
	store := state.NewStore()
	store.WithLock(func(st *state.Store) {
		st.Account.LoggedIn = true
		st.Account.Verified = true
		st.Account.UserID = "@me:example.org"
		st.Rooms[room] = &state.Room{ID: room, Name: "Voice room"}
		st.UpsertMessageLocked(room, msg)
	})
	prefs := config.DefaultPreferences()
	prefs.Transcription.Enabled = true
	app := NewApp(config.Dirs{}, config.NewPrefsStore(nil, prefs), store)
	app.SetTranscription(transcription.NewCatalog(transcription.CatalogConfig{Root: t.TempDir()}), newTestVoiceTranscriber())
	app.SetInitialRoom(room)
	ui := nsgotest.Start(t, app.Root, nsgotest.Size(1000, 700))
	ui.Settle()

	ui.Find("id:voice-message")
	ui.Find("text:Meet at three today.")
	if ui.Exists("id:voice-message-transcribe") {
		t.Fatal("inline transcribe button should stay hidden when voice message already carries a caption")
	}
}

