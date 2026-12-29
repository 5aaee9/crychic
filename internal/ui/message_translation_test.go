// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/cache"
	"crychic/internal/config"
	"crychic/internal/state"
	"crychic/internal/translation"
	"crychic/internal/translation/providers"
)

type translationCall struct {
	provider string
	message  translation.MessageRef
	request  translation.Request
}

type testMessageTranslator struct {
	calls    chan translationCall
	results  chan string
	failures chan error
	closed   atomic.Bool
	// ignoreCancel makes Translate answer after its context ends, as a
	// provider whose response is already on its way does.
	ignoreCancel bool
}

func newTestMessageTranslator() *testMessageTranslator {
	return &testMessageTranslator{calls: make(chan translationCall, 140), results: make(chan string, 140), failures: make(chan error, 1)}
}

// nextCall waits for the translation goroutine to reach the translator.
func (translator *testMessageTranslator) nextCall(t *testing.T) translationCall {
	t.Helper()
	select {
	case call := <-translator.calls:
		return call
	case <-time.After(uiWaitLimit):
		t.Fatal("no translation request")
		return translationCall{}
	}
}

func (translator *testMessageTranslator) Translate(ctx context.Context, provider string, message translation.MessageRef, request translation.Request, refresh bool) (translation.Result, error) {
	translator.calls <- translationCall{provider: provider, message: message, request: request}
	canceled := ctx.Done()
	if translator.ignoreCancel {
		canceled = nil
	}
	select {
	case text := <-translator.results:
		return translation.Result{Languages: request.Languages, Segments: []translation.TranslatedSegment{{Text: text}}}, nil
	case err := <-translator.failures:
		return translation.Result{}, err
	case <-canceled:
		return translation.Result{}, ctx.Err()
	}
}
func (translator *testMessageTranslator) TranslateText(ctx context.Context, provider string, request translation.Request) (translation.Result, error) {
	return translator.Translate(ctx, provider, translation.MessageRef{}, request, false)
}
func (translator *testMessageTranslator) Close() { translator.closed.Store(true) }

func newTranslationTestApp(t *testing.T) (*App, *nsgotest.App, *testMessageTranslator, *state.Message) {
	t.Helper()
	room := id.RoomID("!translation:example.org")
	message := &state.Message{RoomID: room, EventID: "$translate", Sender: "@alice:example.org", SenderName: "Alice", Body: "Hello world", Timestamp: time.Now()}
	store := state.NewStore()
	store.WithLock(func(st *state.Store) {
		st.Account.LoggedIn = true
		st.Account.Verified = true
		st.Account.UserID = "@me:example.org"
		st.Rooms[room] = &state.Room{ID: room, Name: "Translation room"}
		st.UpsertMessageLocked(room, message)
	})
	prefs := config.DefaultPreferences()
	prefs.Translation.Enabled = true
	prefs.Translation.TargetLanguage = "fr"
	app := NewApp(config.Dirs{}, config.NewPrefsStore(nil, prefs), store)
	translator := newTestMessageTranslator()
	app.translator = translator
	app.SetInitialRoom(room)
	ui := nsgotest.Start(t, app.Root, nsgotest.Size(1000, 700))
	ui.Settle()
	return app, ui, translator, message
}

func settleTranslation(t *testing.T, ui *nsgotest.App, selector string) {
	t.Helper()
	waitUntil(t, ui, selector, func() bool { return ui.Exists(selector) })
}

func TestMessageTranslationSingleMenuToggleAndDraft(t *testing.T) {
	app, ui, translator, message := newTranslationTestApp(t)
	app.composer.text.Set("unsent draft")
	ui.RightClick("text:Hello world")
	ui.Settle()
	ui.Find("text:Translate")
	if ui.Exists("label:Choose translation service") || ui.Exists("text:Copy translation") {
		t.Fatal("unexpected extra translation menu items")
	}
	ui.Press("text:Translate")
	ui.Settle()
	call := translator.nextCall(t)
	if call.provider != providers.GoogleWebID || call.request.Segments[0].Text != message.Body || call.request.Languages.Target != "fr" {
		t.Fatalf("request = %+v", call)
	}
	ui.Find("text:Translating…")
	ui.Find("text:Hello world")
	translator.results <- "Bonjour le monde"
	settleTranslation(t, ui, "text:Bonjour le monde")
	if ui.Exists("text:Hello world") {
		t.Fatal("original text stayed visible in replace mode")
	}
	if ui.Exists("text:Translating…") || ui.Exists("text:Google Web Translate") || ui.Exists("label:Copy translation") {
		t.Fatal("unexpected status, provider name, or copy button in replace mode")
	}
	ui.Find("label:Show original")

	ui.RightClick("text:Bonjour le monde")
	ui.Settle()
	ui.Find("text:Show original")
	if ui.Exists("text:Translate again") || ui.Exists("text:Copy translation") || ui.Exists("label:Choose translation service") {
		t.Fatal("context menu exposed more than one translation item")
	}
	ui.Press("text:Show original")
	ui.Settle()
	if ui.Exists("text:Bonjour le monde") {
		t.Fatal("translation stayed visible")
	}
	ui.Find("text:Hello world")
	if ui.Exists("label:Show translation") || ui.Exists("label:Show original") {
		t.Fatal("inline badge stayed visible after hiding single-message translation with room translation off")
	}

	// Right-click Translate restores the cached translation with no new request.
	ui.RightClick("text:Hello world")
	ui.Settle()
	ui.Press("text:Translate")
	ui.Settle()
	ui.Find("text:Bonjour le monde")
	ui.Find("label:Show original")

	// While room translation is active, toggling to original keeps the dimmed badge for toggling back.
	app.startRoomTranslation(message.RoomID)
	ui.Settle()
	ui.Press("label:Show original")
	ui.Settle()
	ui.Find("text:Hello world")
	ui.Find("label:Show translation")
	ui.Press("label:Show translation")
	ui.Settle()
	ui.Find("text:Bonjour le monde")
	ui.Find("label:Show original")

	// Stopping room translation hides the translation and removes the dimmed badge.
	app.stopRoomTranslation(message.RoomID)
	ui.Settle()
	ui.Find("text:Hello world")
	if ui.Exists("label:Show translation") || ui.Exists("label:Show original") {
		t.Fatal("inline badge stayed visible after stopping room translation")
	}

	// Re-enabling room translation restores from cache with no new request.
	app.startRoomTranslation(message.RoomID)
	ui.Settle()
	ui.Find("text:Bonjour le monde")
	ui.Find("label:Show original")

	// Clicking the active inline badge restores original, and right-click Translate also restores from cache.
	ui.Press("label:Show original")
	ui.Settle()
	ui.Find("text:Hello world")
	ui.RightClick("text:Hello world")
	ui.Settle()
	ui.Press("text:Translate")
	ui.Settle()
	ui.Find("text:Bonjour le monde")
	select {
	case call := <-translator.calls:
		t.Fatalf("re-showing hidden translation triggered unexpected request: %+v", call)
	default:
	}
	if message.Body != "Hello world" || app.composer.text.Get() != "unsent draft" {
		t.Fatal("translation changed the original message or draft")
	}

	// Disabling translation hides the inline badge and restores the original message.
	prefs := app.translationPrefs.Get()
	prefs.Enabled = false
	app.translationPrefs.Set(prefs)
	ui.Settle()
	ui.Find("text:Hello world")
	if ui.Exists("label:Show original") || ui.Exists("label:Show translation") {
		t.Fatal("inline translation badge stayed visible while translation disabled")
	}
}

func TestRoomTranslationStaysClearedAfterProfileChange(t *testing.T) {
	app, ui, translator, message := newTranslationTestApp(t)
	app.startRoomTranslation(message.RoomID)
	ui.Settle()
	translator.nextCall(t)
	translator.results <- "Bonjour"
	settleTranslation(t, ui, "text:Bonjour")

	app.clearTranslationCache()
	ui.Settle()
	app.store.WithDomainLock(state.DomainAccount, func(st *state.Store) { st.Account.DisplayName = "Bob" })
	app.NotifyStateChanged()
	ui.Settle()
	if current := app.translationFor(message).GetUntracked(); current.Version != 0 {
		t.Fatalf("profile change restarted translation: %+v", current)
	}

	edited := *message
	edited.Body = "Updated message"
	app.store.WithRoomLock(message.RoomID, state.DomainTimeline, func(st *state.Store) {
		st.UpsertMessageLocked(message.RoomID, &edited)
	})
	app.NotifyStateChanged()
	ui.Settle()
	if call := translator.nextCall(t); call.request.Segments[0].Text != edited.Body {
		t.Fatalf("translation after edit = %+v", call.request)
	}
}

func TestMessageTranslationEditInvalidatesLateResult(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		app, ui, translator, message := newTranslationTestApp(t)
		translator.ignoreCancel = true
		app.translateMessage(app.rootCx, message, false)
		ui.Settle()
		translator.nextCall(t)
		edited := *message
		edited.Body = "Edited message"
		app.store.WithLock(func(st *state.Store) { st.UpsertMessageLocked(message.RoomID, &edited) })
		app.NotifyStateChanged()
		ui.Settle()
		if current := app.translationFor(message).Get(); current.Body != "" {
			t.Fatalf("edit kept translation state: %+v", current)
		}
		translator.results <- "stale translation"
		synctest.Wait()
		ui.Settle()
		if ui.Exists("text:stale translation") {
			t.Fatal("edited message showed stale translation")
		}
		if current := app.translationFor(message).Get(); current.Body != "" {
			t.Fatalf("late result restored translation state: %+v", current)
		}
	})
}

func TestMessageTranslationFailureRetryAndLanguageSwitch(t *testing.T) {
	app, ui, translator, message := newTranslationTestApp(t)
	app.translateMessage(app.rootCx, message, false)
	translator.nextCall(t)
	translator.failures <- &translation.Error{Kind: translation.ErrorCredentials, Err: errors.New("private credential failure")}
	settleTranslation(t, ui, "text:Configure the translation service")
	if ui.Exists("text:private credential failure") {
		t.Fatal("raw credential error reached UI")
	}
	ui.Press("text:Retry")
	ui.Settle()
	translator.nextCall(t)
	translator.results <- "Bonjour again"
	settleTranslation(t, ui, "text:Bonjour again")
	ui.SetEnvironment(core.Environment{Locale: "zh-Hans"})
	ui.Settle()
	ui.Find("text:Bonjour again")
	ui.RightClick("text:Bonjour again")
	ui.Settle()
	ui.Find("text:显示原文")
}

func TestMessageTranslationWaitsForDragRelease(t *testing.T) {
	app, ui, translator, message := newTranslationTestApp(t)
	app.translateMessage(app.rootCx, message, false)
	translator.nextCall(t)
	app.chatView.motionHeldSig.Set(true)
	ui.Settle()
	translator.results <- "Bonjour after drag"
	waitUntil(t, ui, "translation finished", func() bool { return app.translationFor(message).Get().Text != "" })
	if ui.Exists("text:Bonjour after drag") {
		t.Fatal("translation resized a row during active dragging")
	}
	app.chatView.motionHeldSig.Set(false)
	ui.Settle()
	ui.Find("text:Bonjour after drag")
}

func TestMessageTranslationFollowsInterfaceLanguage(t *testing.T) {
	app, ui, translator, message := newTranslationTestApp(t)
	prefs := app.translationPrefs.Get()
	prefs.TargetLanguage = ""
	app.translationPrefs.Set(prefs)
	ui.SetEnvironment(core.Environment{Locale: "zh-Hans"})
	ui.Settle()
	app.translateMessage(app.rootCx, message, false)
	call := translator.nextCall(t)
	if call.request.Languages.Target != "zh-Hans" {
		t.Fatalf("target = %s", call.request.Languages.Target)
	}
	translator.results <- "こんにちは"
	settleTranslation(t, ui, "text:こんにちは")
	ui.SetEnvironment(core.Environment{Locale: "en"})
	ui.Settle()
	if ui.Exists("text:こんにちは") {
		t.Fatal("old target language stayed visible")
	}
}

func TestTranslationSettingsPersistsDefaults(t *testing.T) {
	app, ui, _, _ := newTranslationTestApp(t)
	app.openSettingsTab("translation")
	ui.Settle()
	ui.Find("text:Enable message translation")
	ui.Press("id:translation-service-row")
	ui.Settle()
	ui.Press("id:translation-default-provider")
	ui.Settle()
	ui.Press("text:Microsoft Edge Translate")
	ui.Settle()
	if app.prefsStore.Get().Translation.DefaultProvider != providers.MicrosoftEdgeID {
		t.Fatal("default provider not persisted")
	}
}

func TestMessageTranslationCompactLayout(t *testing.T) {
	app, ui, translator, message := newTranslationTestApp(t)
	ui.Resize(390, 700)
	app.activePane.Set(paneChat)
	ui.SetEnvironment(core.Environment{Locale: "zh-Hans"})
	ui.Settle()
	app.translateMessage(app.rootCx, message, false)
	translator.nextCall(t)
	translator.results <- "窄窗口译文"
	settleTranslation(t, ui, "text:窄窗口译文")
	if ui.Exists("text:Google 网页翻译") {
		t.Fatal("compact layout showed provider name")
	}
}

func TestMessageTranslationKeepsReadingAnchor(t *testing.T) {
	app, ui, translator, message := newTranslationTestApp(t)
	now := message.Timestamp
	app.store.WithLock(func(st *state.Store) {
		for index := 0; index < 80; index++ {
			st.UpsertMessageLocked(message.RoomID, &state.Message{RoomID: message.RoomID, EventID: id.EventID(fmt.Sprintf("$anchor%d", index)), Sender: message.Sender, SenderName: "Alice", Body: fmt.Sprintf("Reading %d", index), Timestamp: now.Add(time.Duration(index+1) * time.Second)})
		}
	})
	app.NotifyStateChanged()
	ui.Settle()
	app.chatView.ScrollToIndexAt(40, 0, 0, false, false)
	ui.Settle()
	_, before, offset, ok := app.chatView.TopPosition()
	if !ok {
		t.Fatal("reading anchor missing")
	}
	var reading *state.Message
	app.store.WithRLock(func(st *state.Store) {
		for _, candidate := range st.Timelines[message.RoomID] {
			if candidate.EventID == before {
				copy := *candidate
				reading = &copy
				break
			}
		}
	})
	if reading == nil {
		t.Fatal("reading message missing")
	}
	message = reading
	app.translateMessage(app.rootCx, message, false)
	translator.nextCall(t)
	translator.results <- "Translated content at the reading anchor"
	waitUntil(t, ui, "translation applied", func() bool { return app.translationFor(message).Get().Text != "" })
	_, after, afterOffset, ok := app.chatView.TopPosition()
	if !ok || before != after || math.Abs(float64(offset-afterOffset)) > 1 {
		t.Fatalf("anchor changed from %s %.1f to %s %.1f", before, offset, after, afterOffset)
	}
}

func TestMessageTranslationUsesConfiguredService(t *testing.T) {
	app, ui, _, message := newTranslationTestApp(t)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		var body struct {
			Text string `json:"text"`
		}
		if err := json.UnmarshalRead(request.Body, &body); err != nil {
			t.Error(err)
		}
		if body.Text != message.Body || request.URL.Path != "/translate" {
			t.Error("unexpected translation request")
		}
		json.MarshalEncode(jsontext.NewEncoder(writer), map[string]any{"code": 200, "data": "Bonjour from configured service", "source_lang": "EN", "target_lang": "FR"})
	}))
	defer server.Close()
	prefs := app.translationPrefs.Get()
	prefs.DefaultProvider = "local-test"
	prefs.Providers = []config.TranslationProviderPrefs{{ID: "local-test", Kind: providers.DeepLXID, Enabled: true, Endpoint: server.URL}}
	app.translator.Close()
	app.configureTranslator(prefs)
	app.translationPrefs.Set(prefs)
	ui.RightClick("text:Hello world")
	ui.Settle()
	ui.Press("text:Translate")
	settleTranslation(t, ui, "text:Bonjour from configured service")
}

func TestMessageTranslationClearsOnLogout(t *testing.T) {
	app, ui, translator, message := newTranslationTestApp(t)
	app.translateMessage(app.rootCx, message, false)
	translator.nextCall(t)
	translator.results <- "Bonjour before logout"
	settleTranslation(t, ui, "text:Bonjour before logout")
	app.store.WithLock(func(st *state.Store) { st.Account.LoggedIn = false })
	app.NotifyStateChanged()
	ui.Settle()
	if !translator.closed.Load() || app.translationFor(message).Get().Body != "" {
		t.Fatal("logout retained translation service or message text")
	}
}

func TestMessageTranslationPersistentSQLiteCacheAndClearButton(t *testing.T) {
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		hits.Add(1)
		json.MarshalEncode(jsontext.NewEncoder(writer), map[string]any{"code": 200, "data": "Bonjour persiste", "source_lang": "EN", "target_lang": "FR"})
	}))
	defer server.Close()

	dbPath := filepath.Join(t.TempDir(), "cache.db")
	cache1, err := cache.Open(dbPath, 8*1024*1024)
	if err != nil {
		t.Fatal(err)
	}

	room := id.RoomID("!persist:example.org")
	message := &state.Message{RoomID: room, EventID: "$persist1", Sender: "@alice:example.org", SenderName: "Alice", Body: "Hello persistent", Timestamp: time.Now()}
	store := state.NewStore()
	store.WithLock(func(st *state.Store) {
		st.Account.LoggedIn = true
		st.Account.Verified = true
		st.Account.UserID = "@me:example.org"
		st.Rooms[room] = &state.Room{ID: room, Name: "Persist"}
		st.UpsertMessageLocked(room, message)
	})
	prefs := config.DefaultPreferences()
	prefs.Translation.Enabled = true
	prefs.Translation.TargetLanguage = "fr"
	prefs.Translation.DefaultProvider = "local-deeplx"
	prefs.Translation.Providers = []config.TranslationProviderPrefs{{ID: "local-deeplx", Kind: providers.DeepLXID, Enabled: true, Endpoint: server.URL}}

	// Session 1: translates via HTTP and persists to SQLite.
	app1 := NewApp(config.Dirs{}, config.NewPrefsStore(nil, prefs), store)
	app1.SetTranslationCache(cache1)
	app1.SetInitialRoom(room)
	ui1 := nsgotest.Start(t, app1.Root, nsgotest.Size(1000, 700))
	ui1.Settle()
	app1.translateMessage(app1.rootCx, message, false)
	settleTranslation(t, ui1, "text:Bonjour persiste")
	if hits.Load() != 1 {
		t.Fatalf("hits after session 1 = %d, want 1", hits.Load())
	}
	if err := cache1.Close(); err != nil {
		t.Fatal(err)
	}

	// Session 2: reopened SQLite cache serves translation without calling HTTP server.
	cache2, err := cache.Open(dbPath, 8*1024*1024)
	if err != nil {
		t.Fatal(err)
	}
	defer cache2.Close()
	app2 := NewApp(config.Dirs{}, config.NewPrefsStore(nil, prefs), store)
	app2.SetTranslationCache(cache2)
	app2.SetInitialRoom(room)
	ui2 := nsgotest.Start(t, app2.Root, nsgotest.Size(1000, 700))
	ui2.Settle()
	app2.translateMessage(app2.rootCx, message, false)
	settleTranslation(t, ui2, "text:Bonjour persiste")
	if hits.Load() != 1 {
		t.Fatalf("hits after restart = %d, want 1 (should hit disk cache)", hits.Load())
	}

	// Clicking Clear in Storage settings clears both UI and SQLite cache.
	app2.openSettingsTab("storage")
	ui2.Settle()
	ui2.Press("id:translation-clear-cache")
	ui2.Settle()
	app2.settingsOpen.Set(false)
	ui2.Settle()
	app2.translateMessage(app2.rootCx, message, false)
	settleTranslation(t, ui2, "text:Bonjour persiste")
	if hits.Load() != 2 {
		t.Fatalf("hits after clearing cache = %d, want 2", hits.Load())
	}
}

func TestMessageTranslationRichTextInPlaceReplacementAndCopy(t *testing.T) {
	room := id.RoomID("!rich-trans:example.org")
	message := &state.Message{
		RoomID:        room,
		EventID:       "$rich1",
		Sender:        "@alice:example.org",
		SenderName:    "Alice",
		Body:          "Hello world and fmt.Println() Bob",
		FormattedBody: `<p>Hello <b>world</b> and <code>fmt.Println()</code> <a href="https://matrix.to/#/@bob:example.org">Bob</a></p>`,
		Timestamp:     time.Now(),
	}
	store := state.NewStore()
	store.WithLock(func(st *state.Store) {
		st.Account.LoggedIn = true
		st.Account.Verified = true
		st.Account.UserID = "@me:example.org"
		st.Rooms[room] = &state.Room{ID: room, Name: "Rich Room"}
		st.Members[room] = []state.Member{{UserID: "@bob:example.org", DisplayName: "Bob"}}
		st.UpsertMessageLocked(room, message)
	})
	prefs := config.DefaultPreferences()
	prefs.Translation.Enabled = true
	prefs.Translation.TargetLanguage = "fr"
	app := NewApp(config.Dirs{}, config.NewPrefsStore(nil, prefs), store)
	translator := newTestMessageTranslator()
	app.translator = translator
	app.SetInitialRoom(room)
	ui := nsgotest.Start(t, app.Root, nsgotest.Size(1000, 700))
	ui.Settle()

	app.translateMessage(app.rootCx, message, false)
	call := translator.nextCall(t)
	if call.request.Format != translation.TextHTML || call.request.Segments[0].Text != message.FormattedBody {
		t.Fatalf("rich request = %+v, want TextHTML with FormattedBody", call.request)
	}
	translator.results <- `<p>Bonjour <b>monde</b> et <code>fmt.Println()</code> <a href="https://matrix.to/#/@bob:example.org">Bob</a></p>`
	settleTranslation(t, ui, "text:Bonjour ")
	ui.Find("text:monde")
	ui.Find("text:fmt.Println()")
	ui.Find("label:Mention Bob")
	if ui.Exists("text:<b>") || ui.Exists("text:Hello ") {
		t.Fatal("raw HTML tags or original text remained visible")
	}

	// Copy text without selection copies the displayed translated plain text.
	ui.RightClick("text:monde")
	ui.Settle()
	ui.Press("text:Copy Text")
	ui.Settle()
	if got, want := ui.Clipboard, "Bonjour monde et fmt.Println() Bob"; got != want {
		t.Fatalf("clipboard = %q, want %q", got, want)
	}

	// Clicking inline badge restores original rich text and hides badge while room translation is off.
	ui.Press("label:Show original")
	ui.Settle()
	ui.Find("text:Hello ")
	ui.Find("text:world")
	if ui.Exists("label:Show translation") || ui.Exists("label:Show original") {
		t.Fatal("inline badge stayed visible after restoring original with room translation off")
	}

	edited := *message
	edited.FormattedBody = "<p>Updated <b>world</b></p>"
	app.store.WithLock(func(st *state.Store) { st.UpsertMessageLocked(room, &edited) })
	app.NotifyStateChanged()
	ui.Settle()
	if current := app.translationFor(message).Get(); current.Body != "" || current.FormattedBody != "" {
		t.Fatalf("FormattedBody edit did not invalidate translation: %+v", current)
	}
}

func TestMessageTranslationEmoteInPlaceReplacement(t *testing.T) {
	room := id.RoomID("!emote-trans:example.org")
	message := &state.Message{
		RoomID:        room,
		EventID:       "$emote1",
		MsgType:       string(event.MsgEmote),
		Sender:        "@alice:example.org",
		SenderName:    "Alice",
		Body:          "waves happily",
		FormattedBody: "<em>waves</em> happily",
		Timestamp:     time.Now(),
	}
	store := state.NewStore()
	store.WithLock(func(st *state.Store) {
		st.Account.LoggedIn = true
		st.Account.Verified = true
		st.Account.UserID = "@me:example.org"
		st.Rooms[room] = &state.Room{ID: room, Name: "Emote Room"}
		st.UpsertMessageLocked(room, message)
	})
	prefs := config.DefaultPreferences()
	prefs.Translation.Enabled = true
	prefs.Translation.TargetLanguage = "fr"
	app := NewApp(config.Dirs{}, config.NewPrefsStore(nil, prefs), store)
	translator := newTestMessageTranslator()
	app.translator = translator
	app.SetInitialRoom(room)
	ui := nsgotest.Start(t, app.Root, nsgotest.Size(1000, 700))
	ui.Settle()

	app.translateMessage(app.rootCx, message, false)
	call := translator.nextCall(t)
	if call.request.Format != translation.TextHTML {
		t.Fatalf("emote format = %q, want html", call.request.Format)
	}
	translator.results <- "<em>salue</em> joyeusement"
	settleTranslation(t, ui, "text:salue")
	ui.Find("text: joyeusement")
	ui.Find("text:Alice")
	ui.Find("label:Show original")
}

func TestMessageTranslationBilingualModeAndSettingsSwitch(t *testing.T) {
	app, ui, translator, message := newTranslationTestApp(t)
	app.openSettingsTab("translation")
	ui.Settle()
	ui.Press("id:translation-display-mode")
	ui.Settle()
	ui.Press("text:Below original")
	ui.Settle()
	if got := app.prefsStore.Get().Translation.DisplayMode; got != config.TranslationDisplayBilingual {
		t.Fatalf("display mode = %q, want %q", got, config.TranslationDisplayBilingual)
	}
	if translator.closed.Load() {
		t.Fatal("switching display mode closed the translator")
	}
	app.settingsOpen.Set(false)
	ui.Settle()

	app.translateMessage(app.rootCx, message, false)
	translator.nextCall(t)
	translator.results <- "Bonjour ensemble"
	settleTranslation(t, ui, "text:Bonjour ensemble")
	ui.Find("text:Hello world")
	ui.RightClick("text:Hello world")
	ui.Settle()
	ui.Find("text:Hide translation")
}

func TestMessageTranslationBilingualRawMarkdownAndSharedCache(t *testing.T) {
	room := id.RoomID("!bilingual-rich:example.org")
	message := &state.Message{
		RoomID:        room,
		EventID:       "$rich-bi-1",
		Sender:        "@alice:example.org",
		SenderName:    "Alice",
		Body:          "Hello world fmt.Println() docs Bob :blobcat:",
		FormattedBody: `<p>Hello <b>world</b> <code>fmt.Println()</code> <a href="https://example.com">docs</a> <a href="https://matrix.to/#/@bob:example.org">Bob</a> <img data-mx-emoticon src="mxc://example.org/emo1" alt=":blobcat:" title=":blobcat:"></p>`,
		Timestamp:     time.Now(),
	}
	store := state.NewStore()
	store.WithLock(func(st *state.Store) {
		st.Account.LoggedIn = true
		st.Account.Verified = true
		st.Account.UserID = "@me:example.org"
		st.Rooms[room] = &state.Room{ID: room, Name: "Bilingual Rich"}
		st.Members[room] = []state.Member{{UserID: "@bob:example.org", DisplayName: "Bob"}}
		st.UpsertMessageLocked(room, message)
	})
	prefs := config.DefaultPreferences()
	prefs.Translation.Enabled = true
	prefs.Translation.DisplayMode = config.TranslationDisplayBilingual
	prefs.Translation.TargetLanguage = "fr"
	app := NewApp(config.Dirs{}, config.NewPrefsStore(nil, prefs), store)
	translator := newTestMessageTranslator()
	app.translator = translator
	app.SetInitialRoom(room)
	ui := nsgotest.Start(t, app.Root, nsgotest.Size(1000, 700))
	ui.Settle()

	app.translateMessage(app.rootCx, message, false)
	call := translator.nextCall(t)
	if call.request.Format != translation.TextHTML || call.request.Segments[0].Text != message.FormattedBody {
		t.Fatalf("bilingual rich request = %+v, want TextHTML with FormattedBody", call.request)
	}
	translator.results <- `<p>Bonjour <b>monde</b> <code>fmt.Println()</code> <a href="https://example.com">docs</a> <a href="https://matrix.to/#/@bob:example.org">Bob</a> <img data-mx-emoticon src="mxc://example.org/emo1" alt=":blobcat:" title=":blobcat:"></p>`

	wantMD := "Bonjour **monde** `fmt.Println()` [docs](https://example.com) Bob :blobcat:"
	settleTranslation(t, ui, "text:"+wantMD)
	// Original remains rich text with interactive mention pill.
	ui.Find("text:Hello ")
	ui.Find("text:world")
	ui.Find("label:Mention Bob")

	// Switching to replace mode reuses the cached HTML translation without re-requesting.
	app.saveTranslationDisplayMode(config.TranslationDisplayReplace)
	ui.Settle()
	ui.Find("text:Bonjour ")
	ui.Find("text:monde")
	ui.Find("label:Show original")
	if ui.Exists("text:"+wantMD) || ui.Exists("text:Hello ") {
		t.Fatal("bilingual raw markdown or original stayed visible after switching to replace mode")
	}

	// Switching back to bilingual mode restores original rich text + raw markdown below.
	app.saveTranslationDisplayMode(config.TranslationDisplayBilingual)
	ui.Settle()
	ui.Find("text:" + wantMD)
	ui.Find("text:Hello ")
	ui.Find("label:Mention Bob")
	select {
	case extra := <-translator.calls:
		t.Fatalf("switching display modes triggered unexpected translation request: %+v", extra)
	default:
	}
}

func TestTranslatableMessageSkipsStickerAndFilenameOnlyMedia(t *testing.T) {
	base := state.Message{RoomID: "!room:example.org", EventID: "$message", Body: "hello"}
	if !translatableMessage(&state.Message{RoomID: base.RoomID, EventID: base.EventID, Body: "hello"}) {
		t.Fatal("rejected ordinary text message")
	}
	for _, message := range []state.Message{
		{RoomID: base.RoomID, EventID: base.EventID, Body: ":wave:", IsSticker: true},
		{RoomID: base.RoomID, EventID: base.EventID, Body: "photo.png", MediaMXC: "mxc://example.org/media", MediaFilename: "photo.png"},
	} {
		if translatableMessage(&message) {
			t.Errorf("accepted skipped message: %+v", message)
		}
	}
	captioned := state.Message{RoomID: base.RoomID, EventID: base.EventID, Body: "look at this", MediaMXC: "mxc://example.org/media", MediaFilename: "photo.png"}
	if !translatableMessage(&captioned) {
		t.Errorf("rejected captioned media: %+v", captioned)
	}
}

func TestTranslatedMarkdownShortForms(t *testing.T) {
	htmlSrc := `<p>Hi <a href="https://matrix.to/#/@bob:example.org"></a> in <a href="https://matrix.to/#/#room:example.org">#room</a> <img data-mx-emoticon src="mxc://example.org/e1" title=":wave:"> <img src="https://example.org/pic.png" alt="pic"></p>`
	got := translatedMarkdown(htmlSrc, translation.TextHTML)
	want := "Hi @bob:example.org in #room :wave: ![pic](https://example.org/pic.png)"
	if got != want {
		t.Fatalf("translatedMarkdown = %q, want %q", got, want)
	}
}
