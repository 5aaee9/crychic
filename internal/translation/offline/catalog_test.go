// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package offline

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"
)

type fakeAttachment struct {
	raw        []byte
	compressed []byte
	compHash   string
	decompHash string
}

func makeFakeAttachment(t *testing.T, content string) fakeAttachment {
	t.Helper()
	raw := []byte(content)
	var buf bytes.Buffer
	zw, err := zstd.NewWriter(&buf)
	if err != nil {
		t.Fatalf("zstd.NewWriter: %v", err)
	}
	if _, err := zw.Write(raw); err != nil {
		t.Fatalf("zstd write: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zstd close: %v", err)
	}
	comp := buf.Bytes()
	ch := sha256.Sum256(comp)
	dh := sha256.Sum256(raw)
	return fakeAttachment{
		raw:        raw,
		compressed: comp,
		compHash:   hex.EncodeToString(ch[:]),
		decompHash: hex.EncodeToString(dh[:]),
	}
}

func makeRSRecord(src, tgt, fileType, name, arch, version, filter, location string, att fakeAttachment) rsRecord {
	var rec rsRecord
	rec.Name = name
	rec.SourceLanguage = src
	rec.TargetLanguage = tgt
	rec.FileType = fileType
	rec.Version = version
	rec.Architecture = arch
	rec.DecompressedHash = att.decompHash
	rec.DecompressedSize = int64(len(att.raw))
	rec.FilterExpression = filter
	rec.Attachment.Hash = att.compHash
	rec.Attachment.Size = int64(len(att.compressed))
	rec.Attachment.Filename = name + ".zst"
	rec.Attachment.Location = location
	rec.Attachment.Mimetype = "application/zstd"
	return rec
}

func TestSelectDesktopPairsFiltersAndRanks(t *testing.T) {
	att := makeFakeAttachment(t, "payload")
	records := []rsRecord{
		// zh-Hans-en: desktop base 3.0 should win over Android base-memory 3.1
		makeRSRecord("zh-Hans", "en", "model", "model.zhen.intgemm.alphas.bin", "base", "3.0", "env.appinfo.OS != 'Android'", "a/m1.zst", att),
		makeRSRecord("zh-Hans", "en", "vocab", "vocab.zhen.spm", "base", "3.0", "env.appinfo.OS != 'Android'", "a/v1.zst", att),
		makeRSRecord("zh-Hans", "en", "model", "model.zhen.intgemm.alphas.bin", "base-memory", "3.1", "env.appinfo.OS == 'Android'", "a/m2.zst", att),
		makeRSRecord("zh-Hans", "en", "vocab", "vocab.zhen.spm", "base-memory", "3.1", "env.appinfo.OS == 'Android'", "a/v2.zst", att),
		// en-zh-Hans: 3.10 should beat 3.2 of same arch
		makeRSRecord("en", "zh-Hans", "model", "model.enzh.intgemm.alphas.bin", "base-memory", "3.2", "", "b/m1.zst", att),
		makeRSRecord("en", "zh-Hans", "srcvocab", "srcvocab.enzh.spm", "base-memory", "3.2", "", "b/s1.zst", att),
		makeRSRecord("en", "zh-Hans", "trgvocab", "trgvocab.enzh.spm", "base-memory", "3.2", "", "b/t1.zst", att),
		makeRSRecord("en", "zh-Hans", "model", "model.enzh.intgemm.alphas.bin", "base-memory", "3.10", "", "b/m2.zst", att),
		makeRSRecord("en", "zh-Hans", "srcvocab", "srcvocab.enzh.spm", "base-memory", "3.10", "", "b/s2.zst", att),
		makeRSRecord("en", "zh-Hans", "trgvocab", "trgvocab.enzh.spm", "base-memory", "3.10", "", "b/t2.zst", att),
		// nightly alpha should be excluded
		makeRSRecord("nn", "en", "model", "model.nnen.intgemm.alphas.bin", "tiny", "3.0a1", "env.channel == 'default' || env.channel == 'nightly'", "c/m.zst", att),
		makeRSRecord("nn", "en", "vocab", "vocab.nnen.spm", "tiny", "3.0a1", "env.channel == 'default' || env.channel == 'nightly'", "c/v.zst", att),
		// unknown architecture should be excluded
		makeRSRecord("de", "en", "model", "model.deen.intgemm.alphas.bin", "transformer-v99", "4.0", "", "d/m.zst", att),
		makeRSRecord("de", "en", "vocab", "vocab.deen.spm", "transformer-v99", "4.0", "", "d/v.zst", att),
		// path traversal name should be excluded
		makeRSRecord("fr", "en", "model", "../evil.intgemm.alphas.bin", "base", "3.0", "", "e/m.zst", att),
		makeRSRecord("fr", "en", "vocab", "vocab.fren.spm", "base", "3.0", "", "e/v.zst", att),
	}

	got := selectDesktopPairs(records)
	if len(got) != 2 {
		t.Fatalf("selected %d pairs, want 2: %+v", len(got), got)
	}
	if got[0].Pair != (PairKey{Source: "en", Target: "zh-Hans"}) || got[0].Version != "3.10" {
		t.Fatalf("got[0] = %+v, want en-zh-Hans 3.10", got[0])
	}
	if got[1].Pair != (PairKey{Source: "zh-Hans", Target: "en"}) || got[1].Architecture != "base" || got[1].Version != "3.0" {
		t.Fatalf("got[1] = %+v, want zh-Hans-en base 3.0", got[1])
	}
}

func TestCatalogRefreshInstallVerifyRemoveAndStrictChineseIsolation(t *testing.T) {
	modelEnZh := makeFakeAttachment(t, "fake-en-zh-hans-model-weights-0123456789")
	srcVocabEnZh := makeFakeAttachment(t, "fake-en-zh-hans-srcvocab")
	trgVocabEnZh := makeFakeAttachment(t, "fake-en-zh-hans-trgvocab")
	modelZhEn := makeFakeAttachment(t, "fake-zh-hans-en-model-weights-abcdefghij")
	vocabZhEn := makeFakeAttachment(t, "fake-zh-hans-en-vocab")

	files := map[string][]byte{
		"files/en-zh-model.zst": modelEnZh.compressed,
		"files/en-zh-src.zst":   srcVocabEnZh.compressed,
		"files/en-zh-trg.zst":   trgVocabEnZh.compressed,
		"files/zh-en-model.zst": modelZhEn.compressed,
		"files/zh-en-vocab.zst": vocabZhEn.compressed,
	}
	records := []rsRecord{
		makeRSRecord("en", "zh-Hans", "model", "model.enzh.intgemm.alphas.bin", "base-memory", "3.0", "", "files/en-zh-model.zst", modelEnZh),
		makeRSRecord("en", "zh-Hans", "srcvocab", "srcvocab.enzh.spm", "base-memory", "3.0", "", "files/en-zh-src.zst", srcVocabEnZh),
		makeRSRecord("en", "zh-Hans", "trgvocab", "trgvocab.enzh.spm", "base-memory", "3.0", "", "files/en-zh-trg.zst", trgVocabEnZh),
		makeRSRecord("zh-Hans", "en", "model", "model.zhen.intgemm.alphas.bin", "base", "3.0", "", "files/zh-en-model.zst", modelZhEn),
		makeRSRecord("zh-Hans", "en", "vocab", "vocab.zhen.spm", "base", "3.0", "", "files/zh-en-vocab.zst", vocabZhEn),
	}

	var recordsHits atomic.Int32
	var fileHits atomic.Int32
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1/":
			_ = json.MarshalEncode(jsontext.NewEncoder(w), map[string]any{
				"capabilities": map[string]any{
					"attachments": map[string]any{"base_url": srv.URL + "/cdn/"},
				},
			})
		case r.URL.Path == "/records":
			recordsHits.Add(1)
			if r.Header.Get("If-None-Match") == `"etag-1"` {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			w.Header().Set("ETag", `"etag-1"`)
			_ = json.MarshalEncode(jsontext.NewEncoder(w), rsRecordsResponse{Data: records})
		case strings.HasPrefix(r.URL.Path, "/cdn/"):
			loc := strings.TrimPrefix(r.URL.Path, "/cdn/")
			payload, ok := files[loc]
			if !ok {
				http.NotFound(w, r)
				return
			}
			fileHits.Add(1)
			_, _ = w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	root := t.TempDir()
	var changes atomic.Int32
	cat := NewCatalog(CatalogConfig{
		Root:          root,
		Client:        srv.Client(),
		RecordsURL:    srv.URL + "/records",
		ServerInfoURL: srv.URL + "/v1/",
		OnChange:      func() { changes.Add(1) },
	})

	ctx := context.Background()
	if err := cat.Refresh(ctx); err != nil {
		t.Fatalf("first Refresh failed: %v", err)
	}
	if err := cat.Refresh(ctx); err != nil {
		t.Fatalf("second Refresh (304) failed: %v", err)
	}
	if recordsHits.Load() != 2 {
		t.Fatalf("recordsHits = %d, want 2", recordsHits.Load())
	}

	// Before install, zh-Hans route needs model; zh-Hant is not in this catalog -> unsupported.
	checkHans, err := cat.CheckRoute("en", "zh-Hans")
	if err != nil || checkHans.Status != RouteModelRequired {
		t.Fatalf("CheckRoute(en, zh-Hans) = %+v, %v; want RouteModelRequired", checkHans, err)
	}

	var progressCalls []InstallProgress
	if err := cat.Install(ctx, "zh-CN", func(p InstallProgress) {
		progressCalls = append(progressCalls, p)
	}); err != nil {
		t.Fatalf("Install(zh-CN) failed: %v", err)
	}
	if changes.Load() != 1 {
		t.Fatalf("onChange calls = %d, want 1", changes.Load())
	}
	if len(progressCalls) == 0 || progressCalls[len(progressCalls)-1].Fraction != 1.0 {
		t.Fatalf("final progress = %+v, want fraction 1.0", progressCalls)
	}

	// Re-installing an up-to-date language makes zero file downloads.
	hitsBefore := fileHits.Load()
	if err := cat.Install(ctx, "zh-Hans", nil); err != nil {
		t.Fatalf("idempotent Install failed: %v", err)
	}
	if fileHits.Load() != hitsBefore {
		t.Fatalf("idempotent Install re-downloaded files: before=%d after=%d", hitsBefore, fileHits.Load())
	}

	// Verify route ready for zh-Hans, and strictly NOT ready for zh-TW / zh-HK / zh-Hant.
	checkHans, err = cat.CheckRoute("en", "zh-Hans")
	if err != nil || checkHans.Status != RouteReady {
		t.Fatalf("CheckRoute(en, zh-Hans) after install = %+v, %v; want RouteReady", checkHans, err)
	}
	for _, trad := range []string{"zh-Hant", "zh-TW", "zh-HK"} {
		checkHant, err := cat.CheckRoute("en", trad)
		if err != nil {
			t.Fatalf("CheckRoute(en, %s) err = %v", trad, err)
		}
		if checkHant.Status == RouteReady {
			t.Fatalf("CheckRoute(en, %s) unexpectedly returned RouteReady when only zh-Hans is installed", trad)
		}
	}

	// Verify full SHA-256 integrity.
	status, err := cat.VerifyPairIntegrity(ctx, PairKey{Source: "en", Target: "zh-Hans"})
	if err != nil || status != ModelReady {
		t.Fatalf("VerifyPairIntegrity = %v, %v; want ModelReady", status, err)
	}

	// New Catalog instance pointing at the same root works completely offline via cached catalog.json + manifests.
	offlineCat := NewCatalog(CatalogConfig{Root: root})
	inv := offlineCat.Inventory()
	if len(inv) != 1 || inv[0].Language != "zh-Hans" || inv[0].Status != ModelReady || inv[0].DiskBytes <= 0 {
		t.Fatalf("offline Inventory = %+v", inv)
	}
	if offlineCat.DiskUsage() != inv[0].DiskBytes {
		t.Fatalf("DiskUsage = %d, want %d", offlineCat.DiskUsage(), inv[0].DiskBytes)
	}

	// Corrupt a file and verify CheckPair / VerifyPairIntegrity detect it, then repair only that direction.
	modelPath := filepath.Join(root, "en-zh-Hans", "model.enzh.intgemm.alphas.bin")
	if err := os.WriteFile(modelPath, []byte("corrupted"), 0o644); err != nil {
		t.Fatalf("corrupt model: %v", err)
	}
	if st, _ := cat.CheckPair(PairKey{Source: "en", Target: "zh-Hans"}); st != ModelDamaged {
		t.Fatalf("CheckPair on corrupted size = %v, want ModelDamaged", st)
	}
	hitsBeforeRepair := fileHits.Load()
	if err := cat.Install(ctx, "zh-Hans", nil); err != nil {
		t.Fatalf("repair Install failed: %v", err)
	}
	// Only en-zh-Hans (3 files) should have been re-downloaded; zh-Hans-en (2 files) was skipped.
	if delta := fileHits.Load() - hitsBeforeRepair; delta != 3 {
		t.Fatalf("repair downloaded %d files, want 3", delta)
	}

	// Remove language pack.
	if err := cat.Remove("zh-Hans"); err != nil {
		t.Fatalf("Remove failed: %v", err)
	}
	if st, _ := cat.CheckPair(PairKey{Source: "en", Target: "zh-Hans"}); st != ModelNotInstalled {
		t.Fatalf("CheckPair after Remove = %v, want ModelNotInstalled", st)
	}
	if changes.Load() != 3 {
		t.Fatalf("onChange calls = %d, want 3 (install + repair + remove)", changes.Load())
	}
}

func TestCatalogInstallRejectsCorruptDownloadAndCleansStaging(t *testing.T) {
	good := makeFakeAttachment(t, "valid-model-data")
	vocab := makeFakeAttachment(t, "valid-vocab-data")

	badRec := makeRSRecord("en", "ja", "model", "model.enja.intgemm.alphas.bin", "base-memory", "3.0", "", "files/m.zst", good)
	badRec.DecompressedHash = strings.Repeat("0", 64) // intentionally wrong decompressed hash
	vocabRec := makeRSRecord("en", "ja", "vocab", "vocab.enja.spm", "base-memory", "3.0", "", "files/v.zst", vocab)

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/records":
			_ = json.MarshalEncode(jsontext.NewEncoder(w), rsRecordsResponse{Data: []rsRecord{badRec, vocabRec}})
		case "/cdn/files/m.zst":
			_, _ = w.Write(good.compressed)
		case "/cdn/files/v.zst":
			_, _ = w.Write(vocab.compressed)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	root := t.TempDir()
	cat := NewCatalog(CatalogConfig{
		Root:              root,
		Client:            srv.Client(),
		RecordsURL:        srv.URL + "/records",
		AttachmentBaseURL: srv.URL + "/cdn/",
	})

	err := cat.Install(context.Background(), "ja", nil)
	if err == nil || !strings.Contains(err.Error(), "decompressed hash mismatch") {
		t.Fatalf("Install err = %v, want decompressed hash mismatch", err)
	}

	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".staging-") || entry.Name() == "en-ja" {
			t.Fatalf("leftover directory after failed install: %s", entry.Name())
		}
	}
}

func TestCatalogInstallRejectsPivotAndUnsupported(t *testing.T) {
	cat := NewCatalog(CatalogConfig{Root: t.TempDir()})
	if err := cat.Install(context.Background(), "en", nil); err == nil {
		t.Fatal("Install(en) succeeded, want error")
	}
	cat.setSnapshot(buildSnapshot(DefaultAttachmentBaseURL, "", time.Time{}, []PairSpec{
		{Pair: PairKey{Source: "en", Target: "ja"}, Version: "3.0", Architecture: "base-memory"},
	}))
	if err := cat.Install(context.Background(), "de", nil); !errors.Is(err, ErrUnsupportedLanguage) {
		t.Fatalf("Install(de) = %v, want ErrUnsupportedLanguage", err)
	}
}

func TestCatalogInstallCancellationCleansStaging(t *testing.T) {
	model := makeFakeAttachment(t, "valid-model-data")
	vocab := makeFakeAttachment(t, "valid-vocab-data")
	recs := []rsRecord{
		makeRSRecord("en", "ja", "model", "model.enja.intgemm.alphas.bin", "base-memory", "3.0", "", "files/m.zst", model),
		makeRSRecord("en", "ja", "vocab", "vocab.enja.spm", "base-memory", "3.0", "", "files/v.zst", vocab),
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/records":
			_ = json.MarshalEncode(jsontext.NewEncoder(w), rsRecordsResponse{Data: recs})
		case "/cdn/files/m.zst":
			cancel()
			<-r.Context().Done()
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	root := t.TempDir()
	cat := NewCatalog(CatalogConfig{
		Root:              root,
		Client:            srv.Client(),
		RecordsURL:        srv.URL + "/records",
		AttachmentBaseURL: srv.URL + "/cdn/",
	})

	err := cat.Install(ctx, "ja", nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Install err = %v, want context.Canceled", err)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".staging-") || entry.Name() == "en-ja" {
			t.Fatalf("leftover dir after canceled install: %s", entry.Name())
		}
	}
}
