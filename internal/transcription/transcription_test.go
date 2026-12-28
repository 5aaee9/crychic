// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package transcription

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"crychic/internal/transcription/tinyasr"
)

func gzipBytes(t *testing.T, raw []byte) ([]byte, string) {
	t.Helper()
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	if _, err := gw.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := gw.Close(); err != nil {
		t.Fatal(err)
	}
	gz := buf.Bytes()
	sum := sha256.Sum256(gz)
	return gz, hex.EncodeToString(sum[:])
}

// installFakeAsset creates a sparse file with asset's unpacked size, which the
// catalog treats as installed.
func installFakeAsset(t *testing.T, cat *Catalog, asset AssetSpec) {
	t.Helper()
	p := cat.AssetPath(asset)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(asset.UnpackedSize); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func builtinPack(t *testing.T, cat *Catalog, id string) PackSpec {
	t.Helper()
	spec, ok := cat.Pack(id)
	if !ok {
		t.Fatalf("pack %q missing from catalog", id)
	}
	return spec
}

func TestBuiltinCatalogMetadata(t *testing.T) {
	t.Parallel()
	cat := NewCatalog(CatalogConfig{Root: t.TempDir()})
	packs := cat.Packs()
	if len(packs) != 38 {
		t.Fatalf("len(Packs) = %d, want 38", len(packs))
	}
	for _, p := range packs {
		if p.ID == "" || p.LocalName == "" || p.RemotePath == "" || p.CompressedSize <= 0 || p.UnpackedSize <= 0 || len(p.CompressedHash) != 64 {
			t.Fatalf("incomplete pack metadata: %+v", p.PackSpec)
		}
		if len(p.Languages) == 0 {
			t.Fatalf("pack %s has no languages", p.ID)
		}
	}

	cases := []struct {
		input     string
		script    string
		wantPack  string
		wantCanon string
	}{
		{"zh", "zh-Hans", "zh", "zh-Hans"},
		{"zh", "zh-Hant", "zh", "zh-Hant"},
		{"zh-TW", "", "zh", "zh-Hant"},
		{"yue", "", "yue", "yue"},
		{"en", "", "en-es-it-pt", "en"},
		{"en-US", "", "en-es-it-pt", "en"},
		{"ja-JP", "", "ja", "ja"},
		{"ko", "", "ko", "ko"},
	}
	for _, tc := range cases {
		pack, canon, _, ok := cat.ResolveLanguage(tc.input, tc.script)
		if !ok || pack.ID != tc.wantPack || canon != tc.wantCanon {
			t.Errorf("ResolveLanguage(%q, %q) = (%q, %q, ok=%v), want (%q, %q, true)",
				tc.input, tc.script, pack.ID, canon, ok, tc.wantPack, tc.wantCanon)
		}
	}
}

func TestCatalogPrefersInstalledPack(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	cat := NewCatalog(CatalogConfig{Root: root})
	for _, asset := range []AssetSpec{builtinPack(t, cat, "en-ru-uk").AssetSpec, VADAsset} {
		installFakeAsset(t, cat, asset)
	}
	pack, canon, installed, ok := cat.ResolveLanguage("en", "")
	if !ok || !installed || pack.ID != "en-ru-uk" || canon != "en" {
		t.Fatalf("ResolveLanguage(en) = (%q, %q, installed=%v, ok=%v), want (en-ru-uk, en, true, true)",
			pack.ID, canon, installed, ok)
	}
}

func TestCatalogInstallVerifyAndRemove(t *testing.T) {
	vadGZ, vadHash := gzipBytes(t, []byte("fake-vad-onnx-data"))
	lidGZ, lidHash := gzipBytes(t, []byte("fake-lid-bin-data"))
	parGZ, parHash := gzipBytes(t, []byte("fake-par-data"))
	zhGZ, zhHash := gzipBytes(t, []byte("fake-zh-tzf-data"))

	origVAD, origLID, origPara := VADAsset, LIDAsset, ParaAsset
	VADAsset.CompressedSize, VADAsset.UnpackedSize, VADAsset.CompressedHash = int64(len(vadGZ)), int64(len("fake-vad-onnx-data")), vadHash
	LIDAsset.CompressedSize, LIDAsset.UnpackedSize, LIDAsset.CompressedHash = int64(len(lidGZ)), int64(len("fake-lid-bin-data")), lidHash
	ParaAsset.CompressedSize, ParaAsset.UnpackedSize, ParaAsset.CompressedHash = int64(len(parGZ)), int64(len("fake-par-data")), parHash
	t.Cleanup(func() {
		VADAsset, LIDAsset, ParaAsset = origVAD, origLID, origPara
	})

	files := map[string][]byte{
		"/" + VADAsset.RemotePath:  vadGZ,
		"/" + LIDAsset.RemotePath:  lidGZ,
		"/" + ParaAsset.RemotePath: parGZ,
		"/models/zh.tzf.gz":        zhGZ,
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

	var changes atomic.Int32
	root := t.TempDir()
	cat := NewCatalog(CatalogConfig{
		Root:    root,
		Client:  srv.Client(),
		BaseURL: srv.URL + "/",
		Packs: []PackSpec{
			{
				AssetSpec: AssetSpec{
					ID:             "zh",
					LocalName:      "zh.tzf",
					RemotePath:     "models/zh.tzf.gz",
					CompressedSize: int64(len(zhGZ)),
					UnpackedSize:   int64(len("fake-zh-tzf-data")),
					CompressedHash: zhHash,
				},
				Languages: []string{"zh-Hans", "zh-Hant"},
			},
		},
		OnChange: func() { changes.Add(1) },
	})

	var lastFrac float64
	if err := cat.InstallPack(t.Context(), "zh", func(p InstallProgress) {
		lastFrac = p.Fraction
	}); err != nil {
		t.Fatalf("InstallPack: %v", err)
	}
	if lastFrac != 1 {
		t.Fatalf("last progress fraction = %v, want 1", lastFrac)
	}
	if !cat.IsPackReady("zh") || !cat.IsLIDReady() || cat.ParaPath() == "" {
		t.Fatal("expected zh, LID, and Para to be installed")
	}
	if changes.Load() != 1 {
		t.Fatalf("OnChange count = %d, want 1", changes.Load())
	}
	got, err := os.ReadFile(cat.AssetPath(cat.packs[0].AssetSpec))
	if err != nil || string(got) != "fake-zh-tzf-data" {
		t.Fatalf("decompressed content = %q, err=%v", string(got), err)
	}
	if st := cat.Packs()[0].Status; st != PackReady {
		t.Fatalf("status after install = %q, want ready", st)
	}

	// A truncated pack file or a missing shared asset marks the pack damaged,
	// and InstallPack repairs only what is broken.
	if err := os.WriteFile(cat.AssetPath(cat.packs[0].AssetSpec), []byte("bad"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(cat.AssetPath(LIDAsset)); err != nil {
		t.Fatal(err)
	}
	info := cat.Packs()[0]
	if info.Status != PackDamaged {
		t.Fatalf("status after corruption = %q, want damaged", info.Status)
	}
	if want := int64(len(zhGZ) + len(lidGZ)); info.DownloadBytes != want {
		t.Fatalf("repair download bytes = %d, want %d", info.DownloadBytes, want)
	}
	if err := cat.InstallPack(t.Context(), "zh", nil); err != nil {
		t.Fatalf("InstallPack repair: %v", err)
	}
	if st := cat.Packs()[0].Status; st != PackReady {
		t.Fatalf("status after repair = %q, want ready", st)
	}

	if err := cat.RemovePack("zh"); err != nil {
		t.Fatalf("RemovePack: %v", err)
	}
	if cat.IsPackReady("zh") || cat.IsAssetInstalled(VADAsset) || cat.IsLIDReady() {
		t.Fatal("expected pack and shared assets to be removed")
	}
	if changes.Load() != 3 {
		t.Fatalf("OnChange count after remove = %d, want 3", changes.Load())
	}

	files["/models/zh.tzf.gz"] = append([]byte(nil), zhGZ...)
	files["/models/zh.tzf.gz"][len(zhGZ)-1] ^= 0xff
	if err := cat.InstallPack(t.Context(), "zh", nil); err == nil {
		t.Fatal("InstallPack accepted corrupted payload")
	}
	if cat.IsAssetInstalled(cat.packs[0].AssetSpec) {
		t.Fatal("corrupted file left at destination path")
	}
}

type fakeFileSession struct {
	lang    string
	pushed  int
	done    bool
	emitted bool
}

func (f *fakeFileSession) SetContext(string, string, string, float32) {}
func (f *fakeFileSession) Push(pcm []float32)                         { f.pushed += len(pcm) }
func (f *fakeFileSession) Finish()                                    { f.done = true }
func (f *fakeFileSession) Language() string                           { return f.lang }
func (f *fakeFileSession) Close()                                     {}
func (f *fakeFileSession) Next() ([]tinyasr.Word, bool, error) {
	if !f.done || f.emitted {
		return nil, false, nil
	}
	f.emitted = true
	return []tinyasr.Word{
		{Text: "Hello,", Start: 0.1, End: 0.4},
		{Text: "world!", Start: 0.5, End: 0.9},
	}, true, nil
}

type fakeASRModel struct {
	closed atomic.Bool
}

func (m *fakeASRModel) SetThreads(int)                 {}
func (m *fakeASRModel) SetParagraphModel(string) error { return nil }
func (m *fakeASRModel) Close()                         { m.closed.Store(true) }
func (m *fakeASRModel) NewFile(lang string, _ uint32) (asrFileBackend, error) {
	return &fakeFileSession{lang: lang}, nil
}
func (m *fakeASRModel) NewSession(lang string, _ uint32, _ bool) (asrSessionBackend, error) {
	return &fakeLiveSession{lang: lang}, nil
}

type fakeLIDModel struct {
	lang   string
	closed atomic.Bool
}

func (m *fakeLIDModel) SetThreads(int) {}
func (m *fakeLIDModel) Close()         { m.closed.Store(true) }
func (m *fakeLIDModel) Detect([]float32, []string) (string, float32, bool, error) {
	if m.lang == "" {
		return "", 0, false, nil
	}
	return m.lang, 0.95, true, nil
}

func TestRuntimeAutoDetectAndIdleUnload(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	cat := NewCatalog(CatalogConfig{Root: root})
	for _, asset := range []AssetSpec{builtinPack(t, cat, "en-es-it-pt").AssetSpec, VADAsset, LIDAsset} {
		installFakeAsset(t, cat, asset)
	}

	var asrModel *fakeASRModel
	var lidModel *fakeLIDModel
	var unloaded atomic.Bool

	rt := NewRuntime(RuntimeConfig{
		IdleTimeout: 30 * time.Millisecond,
		loadASR: func(string, string) (asrModelBackend, error) {
			asrModel = &fakeASRModel{}
			return asrModel, nil
		},
		loadLID: func(string, string) (lidModelBackend, error) {
			lidModel = &fakeLIDModel{lang: "en"}
			return lidModel, nil
		},
		decodeStream: func(_ context.Context, _ string, _ time.Duration, consume func([]float32) error) error {
			return consume(make([]float32, 16000))
		},
		onIdleUnload: func() { unloaded.Store(true) },
	})
	defer rt.Close()

	res, err := rt.TranscribeFile(t.Context(), cat, Request{AudioPath: "/fake.ogg"})
	if err != nil {
		t.Fatalf("TranscribeFile: %v", err)
	}
	if res.Text != "Hello, world!" || res.Language != "en" || !res.Detected || res.PackID != "en-es-it-pt" {
		t.Fatalf("unexpected result: %+v", res)
	}
	if !rt.Loaded() {
		t.Fatal("expected models to stay loaded briefly before idle timeout")
	}

	deadline := time.Now().Add(2 * time.Second)
	for rt.Loaded() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if rt.Loaded() || !asrModel.closed.Load() || !lidModel.closed.Load() || !unloaded.Load() {
		t.Fatalf("idle unload failed: loaded=%v asrClosed=%v lidClosed=%v reclaimed=%v",
			rt.Loaded(), asrModel.closed.Load(), lidModel.closed.Load(), unloaded.Load())
	}

	rt2 := NewRuntime(RuntimeConfig{
		IdleTimeout: time.Minute,
		loadASR: func(string, string) (asrModelBackend, error) {
			return &fakeASRModel{}, nil
		},
		loadLID: func(string, string) (lidModelBackend, error) {
			return &fakeLIDModel{lang: "ja"}, nil
		},
		decodeStream: func(_ context.Context, _ string, _ time.Duration, consume func([]float32) error) error {
			return consume(make([]float32, 16000))
		},
		onIdleUnload: func() {},
	})
	defer rt2.Close()

	_, err = rt2.TranscribeFile(t.Context(), cat, Request{AudioPath: "/fake.ogg"})
	var trErr *Error
	if !errors.As(err, &trErr) || trErr.Kind != ErrorModelRequired || trErr.PackID != "ja" {
		t.Fatalf("got err = %v, want ErrorModelRequired(ja)", err)
	}
}

type memoryCacheStore struct {
	mu      sync.Mutex
	entries map[string]struct {
		roomID  string
		eventID string
		payload []byte
		expires time.Time
	}
}

func newMemoryCacheStore() *memoryCacheStore {
	return &memoryCacheStore{entries: make(map[string]struct {
		roomID  string
		eventID string
		payload []byte
		expires time.Time
	})}
}

func (s *memoryCacheStore) GetTranscription(key string, now time.Time) ([]byte, time.Time, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.entries[key]
	if !ok || !now.Before(e.expires) {
		return nil, time.Time{}, false
	}
	return append([]byte(nil), e.payload...), e.expires, true
}

func (s *memoryCacheStore) PutTranscription(key, roomID, eventID string, payload []byte, expires, _ time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.entries[key] = struct {
		roomID  string
		eventID string
		payload []byte
		expires time.Time
	}{roomID: roomID, eventID: eventID, payload: append([]byte(nil), payload...), expires: expires}
}

func (s *memoryCacheStore) DeleteMessageTranscriptions(roomID, eventID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, e := range s.entries {
		if e.roomID == roomID && e.eventID == eventID {
			delete(s.entries, k)
		}
	}
}

func (s *memoryCacheStore) DeleteRoomTranscriptions(roomID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, e := range s.entries {
		if e.roomID == roomID {
			delete(s.entries, k)
		}
	}
	return nil
}

func (s *memoryCacheStore) ClearTranscriptions() {
	s.mu.Lock()
	defer s.mu.Unlock()
	clear(s.entries)
}

type stubTranscriber struct {
	calls atomic.Int32
	gate  chan struct{}
}

func (s *stubTranscriber) TranscribeFile(ctx context.Context, _ *Catalog, req Request) (Result, error) {
	s.calls.Add(1)
	if s.gate != nil {
		select {
		case <-s.gate:
		case <-ctx.Done():
			return Result{}, ctx.Err()
		}
	}
	res := Result{Text: "hello " + req.Language, Language: req.Language, PackID: "en-es-it-pt"}
	if req.OnUpdate != nil {
		req.OnUpdate(res)
	}
	return res, nil
}

func TestManagerCoalescingAndPersistenceToggle(t *testing.T) {
	t.Parallel()
	cat := NewCatalog(CatalogConfig{Root: t.TempDir()})
	stub := &stubTranscriber{gate: make(chan struct{})}
	store := newMemoryCacheStore()
	mgr := NewManager(cat, stub)
	mgr.SetCacheStore(store)
	defer mgr.Close()

	ref := MessageRef{RoomID: "!r:example.org", EventID: "$e1"}
	req := Request{AudioPath: "/a.ogg", FileKey: "file-1", Language: "en"}

	var wg sync.WaitGroup
	results := make([]Result, 2)
	errs := make([]error, 2)
	for i := range 2 {
		wg.Go(func() {
			results[i], errs[i] = mgr.Transcribe(t.Context(), ref, req)
		})
	}
	time.Sleep(20 * time.Millisecond)
	close(stub.gate)
	wg.Wait()

	if errs[0] != nil || errs[1] != nil {
		t.Fatalf("errs = %v", errs)
	}
	if stub.calls.Load() != 1 {
		t.Fatalf("calls = %d, want 1", stub.calls.Load())
	}
	if results[0].Text != "hello en" || results[1].Text != "hello en" {
		t.Fatalf("results = %+v", results)
	}
	if len(store.entries) != 0 {
		t.Fatalf("store.entries = %d, want 0 when persistEnabled is false", len(store.entries))
	}
	if _, err := mgr.Transcribe(t.Context(), ref, req); err != nil {
		t.Fatal(err)
	}
	if stub.calls.Load() != 1 {
		t.Fatalf("calls after memory hit = %d, want 1", stub.calls.Load())
	}

	mgr.SetCache(true, time.Hour)
	stub.gate = nil
	if _, err := mgr.Transcribe(t.Context(), ref, req); err != nil {
		t.Fatal(err)
	}
	if len(store.entries) != 1 {
		t.Fatalf("store.entries = %d, want 1 when persistEnabled is true", len(store.entries))
	}

	mgr2 := NewManager(cat, stub)
	mgr2.SetCacheStore(store)
	mgr2.SetCache(true, time.Hour)
	defer mgr2.Close()

	got, ok := mgr2.Cached(ref, req)
	if !ok || !strings.Contains(got.Text, "hello en") {
		t.Fatalf("fresh manager Cached = (%+v, %v), want persisted hit", got, ok)
	}

	mgr2.Invalidate(ref)
	if len(store.entries) != 0 {
		t.Fatalf("Invalidate did not remove persisted entry")
	}
}
