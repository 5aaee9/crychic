// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/nsgo-dev/nsgo/nsgotest"

	"crychic/internal/config"
	"crychic/internal/transcription"
)

// fakeTranscriptionAsset serves payload gzipped at spec's remote path and
// returns spec with matching sizes and hash.
func fakeTranscriptionAsset(t *testing.T, files map[string][]byte, spec transcription.AssetSpec, payload string) transcription.AssetSpec {
	t.Helper()
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	if _, err := gw.Write([]byte(payload)); err != nil {
		t.Fatal(err)
	}
	if err := gw.Close(); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(buf.Bytes())
	files["/"+spec.RemotePath] = buf.Bytes()
	spec.CompressedSize = int64(buf.Len())
	spec.UnpackedSize = int64(len(payload))
	spec.CompressedHash = hex.EncodeToString(sum[:])
	return spec
}

func newTranscriptionSettingsTestApp(t *testing.T) (*App, *nsgotest.App, *transcription.Catalog) {
	t.Helper()
	files := map[string][]byte{}
	origVAD, origLID, origPara := transcription.VADAsset, transcription.LIDAsset, transcription.ParaAsset
	t.Cleanup(func() {
		transcription.VADAsset, transcription.LIDAsset, transcription.ParaAsset = origVAD, origLID, origPara
	})
	transcription.VADAsset = fakeTranscriptionAsset(t, files, origVAD, "fake-vad")
	transcription.LIDAsset = fakeTranscriptionAsset(t, files, origLID, "fake-lid")
	transcription.ParaAsset = fakeTranscriptionAsset(t, files, origPara, "fake-para")
	pack := func(id, payload string, langs ...string) transcription.PackSpec {
		spec := transcription.AssetSpec{ID: id, LocalName: id + ".tzf", RemotePath: "models/" + id + ".tzf.gz"}
		return transcription.PackSpec{AssetSpec: fakeTranscriptionAsset(t, files, spec, payload), Languages: langs}
	}
	packs := []transcription.PackSpec{
		pack("tk", "fake-tk-model", "tk"),
		pack("zh", "fake-zh-model", "zh-Hans", "zh-Hant"),
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, ok := files[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(data)
	}))
	t.Cleanup(srv.Close)

	cat := transcription.NewCatalog(transcription.CatalogConfig{
		Root:    t.TempDir(),
		Client:  srv.Client(),
		BaseURL: srv.URL + "/",
		Packs:   packs,
	})
	prefs := config.DefaultPreferences()
	prefs.Transcription.Enabled = true
	app := NewApp(config.Dirs{}, config.NewPrefsStore(nil, prefs), loggedInStoreForI18nTest())
	app.SetTranscription(cat, newTestVoiceTranscriber())
	ui := nsgotest.Start(t, app.Root, nsgotest.Size(1000, 760))
	app.openSettingsTab("transcription")
	ui.Settle()
	return app, ui, cat
}

func TestTranscriptionSettingsModelsInstallSearchRepairAndRemove(t *testing.T) {
	_, ui, cat := newTranscriptionSettingsTestApp(t)

	ui.Find("id:transcription-models-row >> text:No speech models installed")
	ui.Press("id:transcription-models-row")
	ui.Settle()

	// The subpage shows source info, the common pack, and a toggle for the rest.
	ui.Find("id:transcription-model-info-toggle")
	ui.Find("id:transcription-models-summary")
	ui.Find("id:transcription-model-download-zh")
	if ui.Exists("id:transcription-model-row-tk") {
		t.Fatal("extra pack tk should be hidden before expanding all packs")
	}
	ui.Press("id:transcription-models-toggle-all")
	ui.Settle()
	ui.Type("id:transcription-models-search", "turkmen")
	ui.Settle()
	ui.Find("id:transcription-model-row-tk")
	if ui.Exists("id:transcription-model-row-zh") {
		t.Fatal("search did not hide non-matching pack zh")
	}
	ui.Press("id:transcription-models-toggle-all")
	ui.Settle()

	ui.Press("id:transcription-model-download-zh")
	settleTranslation(t, ui, "id:transcription-model-remove-zh")

	// A truncated pack shows as damaged when the page opens again, and Repair
	// downloads it again.
	zh, _ := cat.Pack("zh")
	if err := os.WriteFile(cat.AssetPath(zh.AssetSpec), []byte("bad"), 0o644); err != nil {
		t.Fatal(err)
	}
	ui.Press("label:Back")
	ui.Settle()
	ui.Press("id:transcription-models-row")
	ui.Settle()
	ui.Find("id:transcription-model-row-zh >> text:Model files damaged")
	ui.Press("id:transcription-model-repair-zh")
	settleTranslation(t, ui, "id:transcription-model-remove-zh")
	if st := cat.Packs()[1].Status; st != transcription.PackReady {
		t.Fatalf("zh status after repair = %q, want ready", st)
	}

	// Back on the main page, installed languages are listed first.
	ui.Press("label:Back")
	ui.Settle()
	ui.Find("id:transcription-models-row >> text:1 pack installed")
	downloaded, other := transcriptionLanguageChoices(cat)
	if len(downloaded) != 2 || downloaded[0] != "zh-Hans" || downloaded[1] != "zh-Hant" {
		t.Fatalf("downloaded languages = %v, want [zh-Hans zh-Hant]", downloaded)
	}
	if len(other) != 1 || other[0] != "tk" {
		t.Fatalf("other languages = %v, want [tk]", other)
	}
	ui.Press("id:transcription-language")
	ui.Settle()
	ui.Find("text:Not downloaded")
	ui.Press("text:Türkmençe")
	ui.Settle()
	ui.Find("id:transcription-language >> text:Türkmençe")

	ui.Press("id:transcription-models-row")
	ui.Settle()
	ui.Press("id:transcription-model-remove-zh")
	settleTranslation(t, ui, "id:transcription-model-download-zh")
	ui.Find("id:transcription-models-summary >> text:No speech models installed")
}

func TestTranscriptionLanguageChoicesCoverEveryPack(t *testing.T) {
	cat := transcription.NewCatalog(transcription.CatalogConfig{Root: t.TempDir()})
	downloaded, other := transcriptionLanguageChoices(cat)
	if len(downloaded) != 0 {
		t.Fatalf("downloaded languages = %v, want none", downloaded)
	}
	labels := make(map[string]bool, len(other))
	for _, code := range other {
		labels[transcriptionLanguageLabel(code)] = true
	}
	for _, info := range cat.Packs() {
		covered := false
		for _, code := range info.Languages {
			covered = covered || labels[transcriptionLanguageLabel(code)]
		}
		if !covered {
			t.Errorf("pack %s has no selectable language", info.ID)
		}
	}
}

func TestTranscriptionAttachOnSendSettingToggle(t *testing.T) {
	app, ui, _ := newTranscriptionSettingsTestApp(t)
	ui.Find("id:transcription-attach-on-send-row")
	if !app.transcriptionPrefs.GetUntracked().AttachOnSend {
		t.Fatal("expected AttachOnSend default true")
	}
	ui.Press("id:transcription-attach-on-send-row >> role:switch")
	ui.Settle()
	if app.transcriptionPrefs.GetUntracked().AttachOnSend {
		t.Fatal("expected AttachOnSend to toggle false")
	}
}
