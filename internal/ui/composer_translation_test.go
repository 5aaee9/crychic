// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"strings"
	"testing"

	"crychic/internal/matrix/media"

	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/matrix"
	"crychic/internal/mxrich"
	"crychic/internal/state"
	"crychic/internal/translation"
)

type draftComposerRecorder struct {
	sent chan string
}

func (r *draftComposerRecorder) SendText(_ context.Context, _ id.RoomID, draft mxrich.Draft, _ matrix.Relation, _ bool, _ []*event.BeeperLinkPreview) error {
	r.sent <- draft.MarkdownText()
	return nil
}

func (r *draftComposerRecorder) SendMedia(context.Context, id.RoomID, *media.UploadedMedia, mxrich.Draft, bool, matrix.Relation) error {
	return nil
}

func (*draftComposerRecorder) SendSticker(context.Context, id.RoomID, state.CustomEmoji, *matrix.ImageSourcePackRef, matrix.Relation) error {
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
	translator := newTestMessageTranslator()
	rec := &draftComposerRecorder{sent: make(chan string, 8)}
	app.translator = translator
	app.composerSendHook = rec
	app.SetInitialRoom(roomID)
	ui := nsgotest.Start(t, app.Root, nsgotest.Size(1000, 700))
	ui.Settle()
	return app, ui, translator, rec
}

// settleDraftTranslation waits for the running draft translation. The banner
// alone does not tell, since the previous translation's banner stays up.
func settleDraftTranslation(t *testing.T, ui *nsgotest.App, app *App) {
	t.Helper()
	waitUntil(t, ui, "draft translation", func() bool {
		return !app.composer.translating.Get() && ui.Exists("id:composer-translation-banner")
	})
}

func TestComposerDraftTranslationMenuProtectRestoreAndSend(t *testing.T) {
	room := id.RoomID("!draft-trans:example.org")
	app, ui, translator, rec := newDraftTranslationTestApp(t, room, config.TranslationPrefs{Enabled: true})

	draft := "请告诉 @alice:example.org 查看 `fmt.Println()` 和 :party_cat:"
	app.composer.setText(draft)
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

	call := translator.nextCall(t)
	if call.request.Languages.Target != "en" || call.request.Format != translation.TextPlain {
		t.Fatalf("unexpected draft translation request: %+v", call.request)
	}
	firstMasked := call.request.Segments[0].Text
	for _, token := range []string{"@alice:example.org", "`fmt.Println()`", ":party_cat:"} {
		if strings.Contains(firstMasked, token) {
			t.Fatalf("masked text leaked %q: %q", token, firstMasked)
		}
	}

	// Return translated sentence keeping placeholder tokens intact.
	translatedMasked := strings.Replace(firstMasked, "请告诉", "Please tell", 1)
	translatedMasked = strings.Replace(translatedMasked, "查看", "to check", 1)
	translatedMasked = strings.Replace(translatedMasked, "和", "and", 1)
	translator.results <- translatedMasked
	settleDraftTranslation(t, ui, app)

	wantEnglish := "Please tell @alice:example.org to check `fmt.Println()` and :party_cat:"
	if got := app.composer.markdown(); got != wantEnglish {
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
	call = translator.nextCall(t)
	if call.request.Languages.Target != "ja" {
		t.Fatalf("target = %q, want ja", call.request.Languages.Target)
	}
	if !strings.Contains(call.request.Segments[0].Text, "请告诉") {
		t.Fatalf("re-translation did not start from original draft: %q", call.request.Segments[0].Text)
	}
	translator.results <- strings.Replace(call.request.Segments[0].Text, "请告诉", "伝えて", 1)
	settleDraftTranslation(t, ui, app)

	// Restore original restores the exact source draft and hides the banner.
	ui.Press("id:composer-translate-restore")
	ui.Settle()
	if got := app.composer.markdown(); got != draft {
		t.Fatalf("after restore = %q, want %q", got, draft)
	}
	if ui.Exists("id:composer-translation-banner") {
		t.Fatal("translation banner remained visible after restore")
	}

	// Now target language is already set (ja): left-click translates directly.
	ui.Press("id:composer-translate-button")
	ui.Settle()
	call = translator.nextCall(t)
	translator.results <- strings.Replace(call.request.Segments[0].Text, "请告诉", "伝えて", 1)
	settleDraftTranslation(t, ui, app)

	// Sending clears the draft and the translation banner.
	ui.Press("label:Send message")
	waitUntil(t, ui, "draft sent", func() bool { return len(rec.sent) > 0 })
	if sent := <-rec.sent; !strings.Contains(sent, "@alice:example.org") || !strings.Contains(sent, ":party_cat:") {
		t.Fatalf("sent = %q", sent)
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
	app.composer.setText("明天见")
	ui.Settle()
	ui.Press("id:composer-translate-button")
	ui.Settle()
	call := translator.nextCall(t)
	if call.request.Languages.Target != "ja" {
		t.Fatalf("fallback target = %q, want ja", call.request.Languages.Target)
	}

	// Clicking the button again while translating cancels the in-flight request.
	ui.Press("id:composer-translate-button")
	ui.Settle()
	if app.composer.translating.Get() {
		t.Fatal("expected translating state to cancel on second click")
	}

	// Slash commands must not trigger translation.
	app.composer.setText("/join #room:example.org")
	ui.Settle()
	ui.Press("id:composer-translate-button")
	ui.Settle()
	if app.composer.translating.Get() {
		t.Fatal("slash command triggered translation")
	}

	// Translation error keeps draft untouched and shows no restore banner.
	app.composer.setText("保持原样")
	ui.Settle()
	ui.Press("id:composer-translate-button")
	ui.Settle()
	translator.nextCall(t)
	translator.failures <- &translation.Error{Kind: translation.ErrorServiceRequired}
	waitUntil(t, ui, "translation error handled", func() bool { return !app.composer.translating.Get() })
	if got := app.composer.markdown(); got != "保持原样" {
		t.Fatalf("draft changed on translation error: %q", got)
	}
	if ui.Exists("id:composer-translation-banner") {
		t.Fatal("unexpected banner on translation error")
	}

	// Right-click menu supports overriding and switching back to Follow room language.
	ui.RightClick("id:composer-translate-button")
	ui.Settle()
	ui.Press("text:English")
	ui.Settle()
	call = translator.nextCall(t)
	if call.request.Languages.Target != "en" {
		t.Fatalf("override target = %q, want en", call.request.Languages.Target)
	}
	translator.results <- "Keep intact"
	settleDraftTranslation(t, ui, app)

	ui.RightClick("id:composer-translate-button")
	ui.Settle()
	ui.Press("text:Follow room language (日本語)")
	ui.Settle()
	if got := app.roomTranslationPrefs(room).SendTargetLanguage; got != "" {
		t.Fatalf("SendTargetLanguage = %q, want empty when following room source", got)
	}
	call = translator.nextCall(t)
	if call.request.Languages.Target != "ja" {
		t.Fatalf("follow source target = %q, want ja", call.request.Languages.Target)
	}
	translator.results <- "そのまま"
	settleDraftTranslation(t, ui, app)

	// Dismiss hides the banner while keeping the translated text in the composer.
	ui.Press("id:composer-translate-dismiss")
	ui.Settle()
	if ui.Exists("id:composer-translation-banner") {
		t.Fatal("banner stayed visible after dismiss")
	}
	if got := app.composer.markdown(); got != "そのまま" {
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

func TestComposerDraftTranslationPreservesRichASTAtomsAndLiteralPunctuation(t *testing.T) {
	room := id.RoomID("!rich-trans:example.org")
	prefs := config.TranslationPrefs{
		Enabled: true,
		Rooms: map[string]config.RoomTranslationPrefs{
			string(room): {SendTargetLanguage: "en"},
		},
	}
	app, ui, translator, _ := newDraftTranslationTestApp(t, room, prefs)

	// Build a RichDraft with literal *punctuation*, a mention pill, and a
	// resolved customEmote atom (with explicit mxc:// URI).
	const richHTML = `<p>请告诉 <a href="https://matrix.to/#/@alice:example.org">Alice</a> *不要* 忘记 <img data-mx-emoticon height="32" src="mxc://example.org/party" alt="Party" title="party"/></p>`
	doc, err := mxrich.DecodeMatrix(mxrich.MessageSchema(), "fallback", richHTML)
	if err != nil {
		t.Fatalf("DecodeMatrix: %v", err)
	}
	app.composer.setDraft(mxrich.RichDraft(doc))
	ui.Settle()

	ui.Press("id:composer-translate-button")
	ui.Settle()
	call := translator.nextCall(t)
	if len(call.request.Segments) != 1 {
		t.Fatalf("expected 1 sentence segment, got %+v", call.request.Segments)
	}
	masked := call.request.Segments[0].Text
	if strings.Contains(masked, `\*`) || strings.Contains(masked, "Alice") || strings.Contains(masked, "party") {
		t.Fatalf("masked segment leaked escapes or atoms: %q", masked)
	}
	translated := strings.Replace(masked, "请告诉", "Please tell", 1)
	translated = strings.Replace(translated, "*不要* 忘记", "*do not* forget", 1)
	translator.results <- translated
	settleDraftTranslation(t, ui, app)

	gotDraft := app.composer.draft.Get()
	if !gotDraft.IsRich() {
		t.Fatal("translated RichDraft downgraded to MarkdownDraft")
	}
	enc := gotDraft.EncodeMatrix(mxrich.EncodeOptions{})
	if strings.Contains(enc.Body, `\*`) || strings.Contains(enc.FormattedBody, "<em>") {
		t.Fatalf("literal asterisks mangled after rich translation: %+v", enc)
	}
	for _, want := range []string{
		"Please tell",
		"*do not* forget",
		`href="https://matrix.to/#/@alice:example.org">Alice</a>`,
		`src="mxc://example.org/party"`,
	} {
		if !strings.Contains(enc.FormattedBody, want) {
			t.Fatalf("translated rich HTML missing %q:\n%s", want, enc.FormattedBody)
		}
	}
}
