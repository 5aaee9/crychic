// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/matrix"
	"crychic/internal/state"
	"crychic/internal/translation"
)

type draftComposerRecorder struct {
	sent []string
}

func (r *draftComposerRecorder) SendText(_ context.Context, _ id.RoomID, text string, _ matrix.Relation, _ bool, _ []*event.BeeperLinkPreview) error {
	r.sent = append(r.sent, text)
	return nil
}

func (r *draftComposerRecorder) SendMedia(context.Context, id.RoomID, *matrix.UploadedMedia, string, bool, matrix.Relation) error {
	return nil
}

func (r *draftComposerRecorder) SendGallery(context.Context, id.RoomID, matrix.Gallery) error {
	return nil
}

func newDraftTranslationTestApp(t *testing.T, roomID id.RoomID, prefs config.TranslationPrefs) (*App, *nsgotest.App, *testMessageTranslator, *draftComposerRecorder) {
	t.Helper()
	store := state.NewStore()
	store.WithLock(func(st *state.Store) {
		st.Account.LoggedIn = true
		st.Account.Verified = true
		st.Account.UserID = "@me:example.org"
		st.Rooms[roomID] = &state.Room{ID: roomID, Name: "Draft Room"}
	})
	full := config.DefaultPreferences()
	full.Translation = prefs
	app := NewApp(config.Dirs{}, config.NewPrefsStore(nil, full), store)
	translator := &testMessageTranslator{calls: make(chan translationCall, 8), results: make(chan string, 8)}
	rec := &draftComposerRecorder{}
	app.translator = translator
	app.composerSendHook = rec
	app.SetInitialRoom(roomID)
	ui := nsgotest.Start(t, app.Root, nsgotest.Size(1000, 700))
	ui.Settle()
	return app, ui, translator, rec
}

func TestComposerDraftTranslationMenuProtectRestoreAndSend(t *testing.T) {
	room := id.RoomID("!draft-trans:example.org")
	app, ui, translator, rec := newDraftTranslationTestApp(t, room, config.TranslationPrefs{Enabled: true})

	draft := "请告诉 @alice:example.org 查看 `fmt.Println()` 和 :party_cat:"
	app.composer.text.Set(draft)
	ui.Settle()

	// No send target set yet: left-click opens the language picker menu.
	ui.Press("id:composer-translate-button")
	ui.Settle()
	ui.Find("text:Target language")
	ui.Press("text:English")
	ui.Settle()

	if got := app.roomTranslationPrefs(room).SendTargetLanguage; got != "en" {
		t.Fatalf("SendTargetLanguage = %q, want en", got)
	}

	var firstMasked string
	select {
	case call := <-translator.calls:
		if call.request.Languages.Target != "en" || call.request.Format != translation.TextPlain {
			t.Fatalf("unexpected draft translation request: %+v", call.request)
		}
		firstMasked = call.request.Segments[0].Text
		for _, token := range []string{"@alice:example.org", "`fmt.Println()`", ":party_cat:"} {
			if strings.Contains(firstMasked, token) {
				t.Fatalf("masked text leaked %q: %q", token, firstMasked)
			}
		}
	case <-time.After(time.Second):
		t.Fatal("missing draft translation request")
	}

	// Return translated sentence keeping placeholder tokens intact.
	translatedMasked := strings.Replace(firstMasked, "请告诉", "Please tell", 1)
	translatedMasked = strings.Replace(translatedMasked, "查看", "to check", 1)
	translatedMasked = strings.Replace(translatedMasked, "和", "and", 1)
	translator.results <- translatedMasked
	settleTranslation(t, ui, "id:composer-translation-banner")

	wantEnglish := "Please tell @alice:example.org to check `fmt.Println()` and :party_cat:"
	if got := app.composer.text.Get(); got != wantEnglish {
		t.Fatalf("composer draft = %q, want %q", got, wantEnglish)
	}

	// Right-click switches target language and translates from the ORIGINAL draft.
	ui.RightClick("id:composer-translate-button")
	ui.Settle()
	ui.Press("text:日本語")
	ui.Settle()

	if got := app.roomTranslationPrefs(room).SendTargetLanguage; got != "ja" {
		t.Fatalf("SendTargetLanguage after right-click = %q, want ja", got)
	}
	select {
	case call := <-translator.calls:
		if call.request.Languages.Target != "ja" {
			t.Fatalf("target = %q, want ja", call.request.Languages.Target)
		}
		if !strings.Contains(call.request.Segments[0].Text, "请告诉") {
			t.Fatalf("re-translation did not start from original draft: %q", call.request.Segments[0].Text)
		}
		translator.results <- strings.Replace(call.request.Segments[0].Text, "请告诉", "伝えて", 1)
	case <-time.After(time.Second):
		t.Fatal("missing re-translation request")
	}
	settleTranslation(t, ui, "id:composer-translate-restore")

	// Restore original restores the exact source draft and hides the banner.
	ui.Press("id:composer-translate-restore")
	ui.Settle()
	if got := app.composer.text.Get(); got != draft {
		t.Fatalf("after restore = %q, want %q", got, draft)
	}
	if ui.Exists("id:composer-translation-banner") {
		t.Fatal("translation banner remained visible after restore")
	}

	// Now target language is already set (ja): left-click translates directly.
	ui.Press("id:composer-translate-button")
	ui.Settle()
	select {
	case call := <-translator.calls:
		translator.results <- strings.Replace(call.request.Segments[0].Text, "请告诉", "伝えて", 1)
	case <-time.After(time.Second):
		t.Fatal("missing direct left-click translation")
	}
	settleTranslation(t, ui, "id:composer-translation-banner")

	// Sending clears the draft and the translation banner.
	ui.Press("label:Send message")
	ui.Settle()
	if len(rec.sent) != 1 || !strings.Contains(rec.sent[0], "@alice:example.org") || !strings.Contains(rec.sent[0], ":party_cat:") {
		t.Fatalf("sent = %+v", rec.sent)
	}
	if ui.Exists("id:composer-translation-banner") {
		t.Fatal("translation banner remained visible after send")
	}
}

func TestComposerDraftTranslationFallbackCancelAndTypingGuard(t *testing.T) {
	room := id.RoomID("!fallback-trans:example.org")
	prefs := config.TranslationPrefs{
		Enabled: true,
		Rooms: map[string]config.RoomTranslationPrefs{
			string(room): {SourceLanguage: "ja"},
		},
	}
	app, ui, translator, _ := newDraftTranslationTestApp(t, room, prefs)

	// With room SourceLanguage set and SendTargetLanguage unset, left-click translates to ja directly.
	app.composer.text.Set("明天见")
	ui.Settle()
	ui.Press("id:composer-translate-button")
	ui.Settle()
	select {
	case call := <-translator.calls:
		if call.request.Languages.Target != "ja" {
			t.Fatalf("fallback target = %q, want ja", call.request.Languages.Target)
		}
	case <-time.After(time.Second):
		t.Fatal("missing fallback translation call")
	}

	// Clicking the button again while translating cancels the in-flight request.
	ui.Press("id:composer-translate-button")
	ui.Settle()
	if app.composer.translating.Get() {
		t.Fatal("expected translating state to cancel on second click")
	}

	// Slash commands must not trigger translation.
	app.composer.text.Set("/join #room:example.org")
	ui.Settle()
	ui.Press("id:composer-translate-button")
	ui.Settle()
	select {
	case call := <-translator.calls:
		t.Fatalf("slash command triggered translation: %+v", call)
	default:
	}

	// Translation error keeps draft untouched and shows no restore banner.
	app.composer.text.Set("保持原样")
	translator.failure = &translation.Error{Kind: translation.ErrorServiceRequired}
	ui.Settle()
	ui.Press("id:composer-translate-button")
	ui.Settle()
	select {
	case <-translator.calls:
		translator.results <- ""
	case <-time.After(time.Second):
		t.Fatal("missing error-case translation call")
	}
	ui.Settle()
	if got := app.composer.text.Get(); got != "保持原样" {
		t.Fatalf("draft changed on translation error: %q", got)
	}
	if ui.Exists("id:composer-translation-banner") {
		t.Fatal("unexpected banner on translation error")
	}
	translator.failure = nil

	// Right-click menu supports overriding and switching back to Follow room language.
	ui.RightClick("id:composer-translate-button")
	ui.Settle()
	ui.Press("text:English")
	ui.Settle()
	select {
	case call := <-translator.calls:
		if call.request.Languages.Target != "en" {
			t.Fatalf("override target = %q, want en", call.request.Languages.Target)
		}
		translator.results <- "Keep intact"
	case <-time.After(time.Second):
		t.Fatal("missing override call")
	}
	settleTranslation(t, ui, "id:composer-translation-banner")

	ui.RightClick("id:composer-translate-button")
	ui.Settle()
	ui.Press("text:Follow room language (日本語)")
	ui.Settle()
	if got := app.roomTranslationPrefs(room).SendTargetLanguage; got != "" {
		t.Fatalf("SendTargetLanguage = %q, want empty when following room source", got)
	}
	select {
	case call := <-translator.calls:
		if call.request.Languages.Target != "ja" {
			t.Fatalf("follow source target = %q, want ja", call.request.Languages.Target)
		}
		translator.results <- "そのまま"
	case <-time.After(time.Second):
		t.Fatal("missing follow-source call")
	}
	settleTranslation(t, ui, "id:composer-translate-dismiss")

	// Dismiss hides the banner while keeping the translated text in the composer.
	ui.Press("id:composer-translate-dismiss")
	ui.Settle()
	if ui.Exists("id:composer-translation-banner") {
		t.Fatal("banner stayed visible after dismiss")
	}
	if got := app.composer.text.Get(); got != "そのまま" {
		t.Fatalf("draft changed after dismiss: %q", got)
	}

	// Disabling translation globally hides the composer translate button.
	p := app.translationPrefs.Get()
	p.Enabled = false
	app.translationPrefs.Set(p)
	ui.Settle()
	if ui.Exists("id:composer-translate-button") {
		t.Fatal("composer translate button remained visible when translation disabled")
	}
}
