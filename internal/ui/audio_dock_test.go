// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"testing"
	"time"

	"crychic/internal/matrix/media"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/config/configtest"
	"crychic/internal/locales"
	"crychic/internal/state"
)

const (
	dockVoiceRoom = id.RoomID("!dockvoice:example.org")
	dockOtherRoom = id.RoomID("!dockother:example.org")
)

// startAudioDockApp opens a room with a 3s voice message from Alice beside
// an empty one, at width by height.
func startAudioDockApp(t *testing.T, width, height core.Points) (*App, *nsgotest.App) {
	t.Helper()
	stubMediaSupport(t)
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[dockVoiceRoom] = &state.Room{ID: dockVoiceRoom, Name: "Voices"}
		s.Rooms[dockOtherRoom] = &state.Room{ID: dockOtherRoom, Name: "Elsewhere"}
		s.UpsertMessageLocked(dockVoiceRoom, &state.Message{
			EventID: "$dockvoice", RoomID: dockVoiceRoom, Sender: "@alice:example.org", SenderName: "Alice",
			Timestamp: time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC),
			MsgType:   string(event.MsgAudio), Body: "Voice message", IsVoice: true,
			MediaMXC: "mxc://example.org/dock", MediaMime: "audio/ogg", MediaDuration: 3 * time.Second,
			MediaWaveform: []int{100, 400, 900, 600, 200},
		})
	})
	oggPath := writeOggOpusFixture(t, t.TempDir(), "dock.ogg", 3*time.Second)
	a := NewApp(config.Dirs{}, configtest.PrefsStore(t, t.TempDir(), config.DefaultPreferences()), st)
	a.SetInitialRoom(dockVoiceRoom)
	a.voiceFileFn = func(context.Context, media.FileRef) (string, error) { return oggPath, nil }
	clk := core.NewManualClock(time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC))
	attachTestAudio(a, clk)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(width, height), nsgotest.Clock(clk), nsgotest.Environment(core.Environment{Audio: true}))
	app.Settle()
	return a, app
}

func playDockVoice(t *testing.T, a *App, app *nsgotest.App) {
	t.Helper()
	app.Press("id:voice-message-play")
	app.WaitFor("label:Pause voice message", 5*time.Second)
	app.WaitUntil(5*time.Second, func() bool {
		return a.voicePlay != nil && a.voicePlay.player != nil && !a.voicePlay.player.State().Buffering
	})
}

func TestAudioDockFollowsPlaybackOutOfTheRoom(t *testing.T) {
	a, app := startAudioDockApp(t, 1100, 720)
	playDockVoice(t, a, app)
	if app.Exists("id:audio-dock") {
		t.Fatal("dock shows while the message's own card is on screen")
	}

	app.Post(func() { a.selectRoom(dockOtherRoom) })
	app.Settle()
	if !app.Exists("id:audio-dock") {
		t.Fatal("dock missing after leaving the playing message's room")
	}
	if got := app.Find("id:audio-dock-title").Text; got != "Alice" {
		t.Fatalf("dock title = %q, want the voice message's sender", got)
	}
	if got := app.Find("id:audio-dock-room").Text; got != "Voices" {
		t.Fatalf("dock room = %q, want Voices", got)
	}
	advanceAudio(app, a.voicePlay.player, time.Second)
	if got := app.Find("id:audio-dock-time").Text; got != "0:01" {
		t.Fatalf("dock time = %q, want 0:01", got)
	}

	// The dock drives the same player as the card.
	app.Press("id:audio-dock-play")
	app.WaitFor("id:audio-dock >> label:Play voice message", 5*time.Second)
	if a.voicePlay.player.State().Playing {
		t.Fatal("dock pause left the player playing")
	}
	if !app.Exists("id:audio-dock") {
		t.Fatal("pausing hid the dock")
	}

	app.Press("id:audio-dock-open")
	app.Settle()
	if got := a.selectedRoom.GetUntracked(); got != dockVoiceRoom {
		t.Fatalf("opening the dock selected %q, want the message's room", got)
	}
	if app.Exists("id:audio-dock") {
		t.Fatal("dock still shows beside the message's card")
	}
	if got := app.Find("id:voice-message-time").Text; got != "0:01" {
		t.Fatalf("card time = %q, want the paused position 0:01", got)
	}

	app.Post(func() { a.selectRoom(dockOtherRoom) })
	app.Settle()
	app.Press("id:audio-dock-stop")
	app.Settle()
	if app.Exists("id:audio-dock") {
		t.Fatal("dock still shows after stopping")
	}
	if a.voicePlay.player != nil || a.voicePlay.state.GetUntracked().key != "" {
		t.Fatal("stopping from the dock left the message playing")
	}
}

func TestAudioDockHidesWhenPlaybackEnds(t *testing.T) {
	a, app := startAudioDockApp(t, 1100, 720)
	playDockVoice(t, a, app)
	app.Post(func() { a.selectRoom(dockOtherRoom) })
	app.Settle()
	if !app.Exists("id:audio-dock") {
		t.Fatal("dock missing after leaving the playing message's room")
	}
	advanceAudio(app, a.voicePlay.player, 3500*time.Millisecond)
	app.WaitUntil(5*time.Second, func() bool { return !app.Exists("id:audio-dock") })
	if !a.voicePlay.state.GetUntracked().ended {
		t.Fatal("playback did not end")
	}

	// Replaying from the card clears the end, so leaving brings the dock back.
	app.Post(func() { a.selectRoom(dockVoiceRoom) })
	app.Settle()
	playDockVoice(t, a, app)
	app.Post(func() { a.selectRoom(dockOtherRoom) })
	app.Settle()
	if !app.Exists("id:audio-dock") {
		t.Fatal("dock missing after replaying an ended message")
	}
}

func TestAudioDockCompactOnPhones(t *testing.T) {
	a, app := startAudioDockApp(t, 390, 800)
	app.Post(func() { a.selectRoom(dockVoiceRoom) })
	app.Settle()
	playDockVoice(t, a, app)
	if app.Exists("id:audio-dock") {
		t.Fatal("dock shows while the message's own card is on screen")
	}

	// Back on the room list the chat stays mounted but out of sight.
	app.Post(func() { a.activePane.Set(paneRooms) })
	app.Settle()
	if !app.Exists("id:audio-dock") {
		t.Fatal("dock missing on the room list")
	}
	if app.Exists("id:audio-dock-scrubber") {
		t.Fatal("compact dock shows the scrubber row")
	}

	app.Post(func() { a.selectRoom(dockOtherRoom) })
	app.Settle()
	if !app.Exists("id:audio-dock") {
		t.Fatal("dock missing in another room's chat")
	}
	app.Press("id:audio-dock-open")
	app.Settle()
	if got := a.selectedRoom.GetUntracked(); got != dockVoiceRoom {
		t.Fatalf("opening the dock selected %q, want the message's room", got)
	}
	if app.Exists("id:audio-dock") {
		t.Fatal("dock still shows beside the message's card")
	}
}

func TestAudioDockTitle(t *testing.T) {
	msgs := locales.In("en")
	voice := &state.Message{IsVoice: true, Sender: "@bob:example.org"}
	if got := audioDockTitle(msgs, voice); got != "@bob:example.org" {
		t.Fatalf("voice title without a name = %q, want the sender ID", got)
	}
	voice.SenderName = "Bob"
	if got := audioDockTitle(msgs, voice); got != "Bob" {
		t.Fatalf("voice title = %q, want Bob", got)
	}
	file := &state.Message{MediaFilename: "song.mp3", Body: "song.mp3", SenderName: "Bob"}
	if got := audioDockTitle(msgs, file); got != attachmentTitle(msgs, file) {
		t.Fatalf("audio title = %q, want the attachment title", got)
	}
	if got := audioDockTitle(msgs, nil); got != "" {
		t.Fatalf("nil title = %q", got)
	}
}

func TestVoicePlayerCardCounting(t *testing.T) {
	cx := core.NewRoot(core.RootOptions{})
	t.Cleanup(cx.Dispose)
	a := &App{rootCx: cx}
	p := a.voicePlayback()
	p.state.Set(voicePlayState{key: "k"})
	rev := p.cardsRev.GetUntracked()
	hideA := p.showCard("k")
	hideB := p.showCard("k")
	if !p.cardShown("k") || p.cardsRev.GetUntracked() != rev+1 {
		t.Fatalf("two cards: shown=%v rev=%d, want one wake", p.cardShown("k"), p.cardsRev.GetUntracked()-rev)
	}
	hideOther := p.showCard("other")
	hideOther()
	if p.cardsRev.GetUntracked() != rev+1 {
		t.Fatal("a card of another message woke the dock")
	}
	hideA()
	if !p.cardShown("k") {
		t.Fatal("hiding one of two cards hid the message")
	}
	hideB()
	if p.cardShown("k") || p.cardsRev.GetUntracked() != rev+2 {
		t.Fatal("hiding the last card did not hide the message")
	}
	if len(p.cards) != 0 {
		t.Fatalf("cards left behind: %v", p.cards)
	}
}
