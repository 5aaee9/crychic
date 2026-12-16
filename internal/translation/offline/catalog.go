// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package offline

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/klauspost/compress/zstd"
)

const (
	// DefaultRecordsURL is Mozilla's Firefox Remote Settings v2 collection for translation models.
	DefaultRecordsURL = "https://firefox.settings.services.mozilla.com/v1/buckets/main/collections/translations-models-v2/records"
	// DefaultServerInfoURL reports the current Mozilla attachment CDN base URL.
	DefaultServerInfoURL = "https://firefox.settings.services.mozilla.com/v1/"
	// DefaultAttachmentBaseURL is the fallback Mozilla CDN root for model attachments.
	DefaultAttachmentBaseURL = "https://firefox-settings-attachments.cdn.mozilla.net/"

	catalogCacheFile = "catalog.json"
	pairManifestFile = ".manifest.json"
)

var (
	ErrUnsupportedLanguage = errors.New("offline: language not supported by model catalog")
	ErrInstallInProgress   = errors.New("offline: language model operation already in progress")
	ErrInvalidCatalog      = errors.New("offline: invalid model catalog")
)

// ModelStatus describes the local installation state of a model pair or language pack.
type ModelStatus string

const (
	ModelNotInstalled ModelStatus = "not_installed"
	ModelReady        ModelStatus = "ready"
	ModelDamaged      ModelStatus = "damaged"
)

// RouteStatus describes whether a normalized language pair can run offline now.
type RouteStatus string

const (
	RouteReady         RouteStatus = "ready"
	RouteModelRequired RouteStatus = "model_required"
	RouteUnsupported   RouteStatus = "unsupported"
)

// RouteCheck is the result of checking local model readiness for a language pair.
type RouteCheck struct {
	Status       RouteStatus
	Pairs        []PairKey
	MissingPairs []PairKey
	DamagedPairs []PairKey
}

// FileSpec describes one downloadable file inside a Mozilla model pair.
type FileSpec struct {
	Name             string `json:"name"`
	FileType         string `json:"file_type"`
	Location         string `json:"location"`
	CompressedHash   string `json:"compressed_hash"`
	CompressedSize   int64  `json:"compressed_size"`
	DecompressedHash string `json:"decompressed_hash"`
	DecompressedSize int64  `json:"decompressed_size"`
}

// PairSpec describes the selected desktop-stable model bundle for one direction.
type PairSpec struct {
	Pair         PairKey    `json:"pair"`
	Version      string     `json:"version"`
	Architecture string     `json:"architecture"`
	Files        []FileSpec `json:"files"`
}

// DownloadBytes returns the total compressed transfer size in bytes.
func (p PairSpec) DownloadBytes() int64 {
	var total int64
	for _, f := range p.Files {
		total += f.CompressedSize
	}
	return total
}

// UnpackedBytes returns the total decompressed size in bytes.
func (p PairSpec) UnpackedBytes() int64 {
	var total int64
	for _, f := range p.Files {
		total += f.DecompressedSize
	}
	return total
}

// LanguageInfo summarizes one language's bidirectional pack status and sizes.
type LanguageInfo struct {
	Language      string
	Directions    []PairKey
	Status        ModelStatus
	DiskBytes     int64
	DownloadBytes int64
	UnpackedBytes int64
}

// InstallProgress reports streaming download progress during Catalog.Install.
type InstallProgress struct {
	Language        string
	DownloadedBytes int64
	TotalBytes      int64
	Fraction        float64
}

// CatalogConfig configures a local offline model Catalog.
type CatalogConfig struct {
	Root              string
	Client            *http.Client
	RecordsURL        string
	ServerInfoURL     string
	AttachmentBaseURL string
	OnChange          func()
}

type catalogSnapshot struct {
	AttachmentBaseURL string               `json:"attachment_base_url"`
	ETag              string               `json:"etag,omitempty"`
	UpdatedAt         time.Time            `json:"updated_at"`
	Pairs             []PairSpec           `json:"pairs"`
	pairMap           map[PairKey]PairSpec `json:"-"`
}

type pairManifest struct {
	Pair         PairKey        `json:"pair"`
	Version      string         `json:"version"`
	Architecture string         `json:"architecture"`
	Files        []manifestFile `json:"files"`
}

type manifestFile struct {
	Name     string `json:"name"`
	FileType string `json:"file_type"`
	Size     int64  `json:"size"`
	SHA256   string `json:"sha256"`
}

// Catalog manages Mozilla translations-models-v2 metadata and local model files.
// Downloads happen only via Install; status and route checks never touch the network.
type Catalog struct {
	root              string
	client            *http.Client
	recordsURL        string
	serverInfoURL     string
	attachmentBaseURL string
	onChange          func()

	mu       sync.RWMutex
	snapshot *catalogSnapshot

	opMu   sync.Mutex
	active map[string]struct{}
}

// NewCatalog creates a Catalog rooted at cfg.Root.
func NewCatalog(cfg CatalogConfig) *Catalog {
	client := cfg.Client
	if client == nil {
		client = http.DefaultClient
	}
	recordsURL := cfg.RecordsURL
	if recordsURL == "" {
		recordsURL = DefaultRecordsURL
	}
	serverInfoURL := cfg.ServerInfoURL
	if serverInfoURL == "" && cfg.AttachmentBaseURL == "" {
		serverInfoURL = DefaultServerInfoURL
	}
	attachmentBase := cfg.AttachmentBaseURL
	if attachmentBase == "" {
		attachmentBase = DefaultAttachmentBaseURL
	}
	if !strings.HasSuffix(attachmentBase, "/") {
		attachmentBase += "/"
	}
	return &Catalog{
		root:              cfg.Root,
		client:            client,
		recordsURL:        recordsURL,
		serverInfoURL:     serverInfoURL,
		attachmentBaseURL: attachmentBase,
		onChange:          cfg.OnChange,
		active:            make(map[string]struct{}),
	}
}

// Root returns the directory holding downloaded model subdirectories.
func (c *Catalog) Root() string { return c.root }

// Refresh fetches the latest translations-models-v2 metadata from Mozilla
// Remote Settings using ETag revalidation and caches it locally.
func (c *Catalog) Refresh(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if c.root == "" {
		return errors.New("offline: catalog root is empty")
	}

	_ = c.loadCached()
	cached := c.currentSnapshot()

	baseURL := c.attachmentBaseURL
	if cached != nil && cached.AttachmentBaseURL != "" {
		baseURL = cached.AttachmentBaseURL
	}
	if discovered, err := c.fetchAttachmentBaseURL(ctx); err == nil && discovered != "" {
		baseURL = discovered
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.recordsURL, nil)
	if err != nil {
		return err
	}
	if cached != nil && cached.ETag != "" {
		req.Header.Set("If-None-Match", cached.ETag)
	}
	resp, err := c.doRequest(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotModified && cached != nil {
		if baseURL != cached.AttachmentBaseURL {
			updated := *cached
			updated.AttachmentBaseURL = baseURL
			updated.UpdatedAt = time.Now().UTC()
			if err := c.saveSnapshot(&updated); err != nil {
				return err
			}
			c.setSnapshot(&updated)
		}
		return nil
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("offline: fetch catalog: HTTP %d", resp.StatusCode)
	}

	var payload rsRecordsResponse
	if err := json.UnmarshalRead(io.LimitReader(resp.Body, 32<<20), &payload); err != nil {
		return fmt.Errorf("offline: decode catalog: %w", err)
	}
	pairs := selectDesktopPairs(payload.Data)
	if len(pairs) == 0 {
		return ErrInvalidCatalog
	}

	snap := buildSnapshot(baseURL, strings.TrimSpace(resp.Header.Get("ETag")), time.Now().UTC(), pairs)
	if err := c.saveSnapshot(snap); err != nil {
		return err
	}
	c.setSnapshot(snap)
	return nil
}

// AvailableLanguages returns sorted non-English languages from the cached catalog.
func (c *Catalog) AvailableLanguages() []string {
	_ = c.loadCached()
	snap := c.currentSnapshot()
	if snap == nil {
		return nil
	}
	set := make(map[string]struct{})
	for _, spec := range snap.Pairs {
		if spec.Pair.Source != PivotLanguage {
			set[spec.Pair.Source] = struct{}{}
		}
		if spec.Pair.Target != PivotLanguage {
			set[spec.Pair.Target] = struct{}{}
		}
	}
	langs := make([]string, 0, len(set))
	for lang := range set {
		langs = append(langs, lang)
	}
	slices.Sort(langs)
	return langs
}

// CheckPair inspects one pair directory on disk without making network calls.
func (c *Catalog) CheckPair(pair PairKey) (ModelStatus, int64) {
	if c.root == "" {
		return ModelNotInstalled, 0
	}
	dir := filepath.Join(c.root, pair.DirName())
	info, err := os.Stat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return ModelNotInstalled, 0
	}
	if err != nil || !info.IsDir() {
		return ModelDamaged, 0
	}

	manifest, ok := readManifest(filepath.Join(dir, pairManifestFile))
	if !ok || !manifestHasRequiredFiles(manifest.Files) {
		return ModelDamaged, dirFileBytes(dir)
	}

	var total int64
	damaged := false
	for _, mf := range manifest.Files {
		if !isSafeFilename(mf.Name) {
			damaged = true
			continue
		}
		st, err := os.Lstat(filepath.Join(dir, mf.Name))
		if err != nil || !st.Mode().IsRegular() || st.Size() != mf.Size {
			damaged = true
			if err == nil && st.Mode().IsRegular() {
				total += st.Size()
			}
			continue
		}
		total += st.Size()
	}
	if damaged {
		return ModelDamaged, total
	}
	return ModelReady, total
}

// VerifyPairIntegrity verifies every file in the pair's manifest by SHA-256.
func (c *Catalog) VerifyPairIntegrity(ctx context.Context, pair PairKey) (ModelStatus, error) {
	if err := ctx.Err(); err != nil {
		return ModelDamaged, err
	}
	status, _ := c.CheckPair(pair)
	if status != ModelReady {
		return status, nil
	}
	dir := filepath.Join(c.root, pair.DirName())
	manifest, ok := readManifest(filepath.Join(dir, pairManifestFile))
	if !ok {
		return ModelDamaged, nil
	}
	for _, mf := range manifest.Files {
		ok, err := verifyFileSHA256(ctx, filepath.Join(dir, mf.Name), mf.Size, mf.SHA256)
		if err != nil {
			return ModelDamaged, err
		}
		if !ok {
			return ModelDamaged, nil
		}
	}
	return ModelReady, nil
}

// CheckRoute reports whether the local models needed for src -> tgt are ready.
// It never performs network I/O.
func (c *Catalog) CheckRoute(src, tgt string) (RouteCheck, error) {
	normSrc, err := NormalizeLanguage(src)
	if err != nil {
		return RouteCheck{Status: RouteUnsupported}, err
	}
	normTgt, err := NormalizeLanguage(tgt)
	if err != nil {
		return RouteCheck{Status: RouteUnsupported}, err
	}
	if normSrc == normTgt {
		return RouteCheck{Status: RouteReady}, nil
	}

	pairs := RequiredPairs(normSrc, normTgt)
	check := RouteCheck{Pairs: pairs}
	for _, pair := range pairs {
		status, _ := c.CheckPair(pair)
		switch status {
		case ModelReady:
		case ModelDamaged:
			check.DamagedPairs = append(check.DamagedPairs, pair)
		default:
			check.MissingPairs = append(check.MissingPairs, pair)
		}
	}
	if len(check.MissingPairs) == 0 && len(check.DamagedPairs) == 0 {
		check.Status = RouteReady
		return check, nil
	}

	_ = c.loadCached()
	if snap := c.currentSnapshot(); snap != nil {
		for _, pair := range pairs {
			if _, ok := snap.pairMap[pair]; !ok {
				check.Status = RouteUnsupported
				return check, nil
			}
		}
	}
	check.Status = RouteModelRequired
	return check, nil
}

// Inventory returns installation status and sizes for every language known from
// the cached catalog or present on disk. It never performs network I/O.
func (c *Catalog) Inventory() []LanguageInfo {
	_ = c.loadCached()
	snap := c.currentSnapshot()

	langDirs := make(map[string][]PairKey)
	if snap != nil {
		for _, spec := range snap.Pairs {
			lang := packLanguage(spec.Pair)
			if lang == "" {
				continue
			}
			langDirs[lang] = append(langDirs[lang], spec.Pair)
		}
	}
	for _, pair := range c.discoverLocalPairs() {
		lang := packLanguage(pair)
		if lang == "" {
			continue
		}
		if !slices.Contains(langDirs[lang], pair) {
			langDirs[lang] = append(langDirs[lang], pair)
		}
	}

	langs := make([]string, 0, len(langDirs))
	for lang := range langDirs {
		langs = append(langs, lang)
	}
	slices.Sort(langs)

	infos := make([]LanguageInfo, 0, len(langs))
	for _, lang := range langs {
		dirs := langDirs[lang]
		slices.SortFunc(dirs, func(a, b PairKey) int {
			return strings.Compare(a.String(), b.String())
		})
		info := LanguageInfo{
			Language:   lang,
			Directions: dirs,
		}
		readyCount := 0
		notInstalledCount := 0
		for _, pair := range dirs {
			status, diskBytes := c.CheckPair(pair)
			info.DiskBytes += diskBytes
			switch status {
			case ModelReady:
				readyCount++
			case ModelNotInstalled:
				notInstalledCount++
			}
			if snap != nil {
				if spec, ok := snap.pairMap[pair]; ok {
					info.DownloadBytes += spec.DownloadBytes()
					info.UnpackedBytes += spec.UnpackedBytes()
				}
			}
		}
		switch {
		case len(dirs) > 0 && readyCount == len(dirs):
			info.Status = ModelReady
		case notInstalledCount == len(dirs):
			info.Status = ModelNotInstalled
		default:
			info.Status = ModelDamaged
		}
		infos = append(infos, info)
	}
	return infos
}

// DiskUsage returns the total bytes currently stored for downloaded models.
func (c *Catalog) DiskUsage() int64 {
	var total int64
	for _, info := range c.Inventory() {
		total += info.DiskBytes
	}
	return total
}

// Install explicitly downloads, verifies, and atomically installs all model
// directions for lang (e.g. en->lang and lang->en).
func (c *Catalog) Install(ctx context.Context, lang string, onProgress func(InstallProgress)) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	norm, err := NormalizeLanguage(lang)
	if err != nil {
		return err
	}
	if norm == PivotLanguage {
		return fmt.Errorf("offline: %s is built-in and requires no download", PivotLanguage)
	}
	if c.root == "" {
		return errors.New("offline: catalog root is empty")
	}

	if !c.beginOp(norm) {
		return ErrInstallInProgress
	}
	defer c.endOp(norm)

	_ = c.loadCached()
	if c.currentSnapshot() == nil {
		if err := c.Refresh(ctx); err != nil {
			return err
		}
	}
	snap := c.currentSnapshot()
	if snap == nil {
		return ErrInvalidCatalog
	}

	var specs []PairSpec
	for _, pair := range LanguageDirections(norm) {
		if spec, ok := snap.pairMap[pair]; ok {
			specs = append(specs, spec)
		}
	}
	if len(specs) == 0 {
		return ErrUnsupportedLanguage
	}

	var pending []PairSpec
	var totalBytes int64
	for _, spec := range specs {
		upToDate, err := c.pairMatchesSpec(ctx, spec)
		if err != nil {
			return err
		}
		if upToDate {
			continue
		}
		pending = append(pending, spec)
		totalBytes += spec.DownloadBytes()
	}
	if len(pending) == 0 {
		if onProgress != nil {
			onProgress(InstallProgress{Language: norm, Fraction: 1})
		}
		return nil
	}

	if err := os.MkdirAll(c.root, 0o755); err != nil {
		return err
	}

	var downloaded int64
	report := func(delta int64) {
		downloaded += delta
		if onProgress == nil {
			return
		}
		frac := 0.0
		if totalBytes > 0 {
			frac = min(1.0, float64(downloaded)/float64(totalBytes))
		}
		onProgress(InstallProgress{
			Language:        norm,
			DownloadedBytes: downloaded,
			TotalBytes:      totalBytes,
			Fraction:        frac,
		})
	}
	report(0)

	for _, spec := range pending {
		if err := c.installPair(ctx, snap.AttachmentBaseURL, spec, report); err != nil {
			return err
		}
	}

	if c.onChange != nil {
		c.onChange()
	}
	return nil
}

// Remove deletes all downloaded model directories for lang.
func (c *Catalog) Remove(lang string) error {
	norm, err := NormalizeLanguage(lang)
	if err != nil {
		return err
	}
	if norm == PivotLanguage {
		return nil
	}
	if c.root == "" {
		return nil
	}
	if !c.beginOp(norm) {
		return ErrInstallInProgress
	}
	defer c.endOp(norm)

	removedAny := false
	for _, pair := range LanguageDirections(norm) {
		dir := filepath.Join(c.root, pair.DirName())
		if _, err := os.Stat(dir); err == nil {
			removedAny = true
		}
		if err := os.RemoveAll(dir); err != nil {
			return err
		}
	}
	if removedAny && c.onChange != nil {
		c.onChange()
	}
	return nil
}

func (c *Catalog) installPair(ctx context.Context, baseURL string, spec PairSpec, report func(int64)) error {
	stageDir := filepath.Join(c.root, ".staging-"+spec.Pair.DirName()+"-"+randomSuffix())
	if err := os.MkdirAll(stageDir, 0o755); err != nil {
		return err
	}
	cleanupStage := true
	defer func() {
		if cleanupStage {
			_ = os.RemoveAll(stageDir)
		}
	}()

	manifest := pairManifest{
		Pair:         spec.Pair,
		Version:      spec.Version,
		Architecture: spec.Architecture,
		Files:        make([]manifestFile, 0, len(spec.Files)),
	}

	for _, file := range spec.Files {
		if err := c.downloadAndVerifyFile(ctx, baseURL, stageDir, file, report); err != nil {
			return err
		}
		manifest.Files = append(manifest.Files, manifestFile{
			Name:     file.Name,
			FileType: file.FileType,
			Size:     file.DecompressedSize,
			SHA256:   file.DecompressedHash,
		})
	}

	rawManifest, err := json.Marshal(manifest, jsontext.WithIndent("  "), json.Deterministic(true))
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(stageDir, pairManifestFile), rawManifest, 0o644); err != nil {
		return err
	}

	targetDir := filepath.Join(c.root, spec.Pair.DirName())
	if err := atomicReplaceDir(stageDir, targetDir); err != nil {
		return err
	}
	cleanupStage = false
	return nil
}

func (c *Catalog) downloadAndVerifyFile(ctx context.Context, baseURL, dstDir string, spec FileSpec, report func(int64)) error {
	if !isSafeFilename(spec.Name) {
		return fmt.Errorf("offline: unsafe file name %q", spec.Name)
	}
	if strings.Contains(spec.Location, "..") || strings.HasPrefix(spec.Location, "/") {
		return fmt.Errorf("offline: invalid attachment path %q", spec.Location)
	}
	url := strings.TrimRight(baseURL, "/") + "/" + spec.Location
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := c.doRequest(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("offline: download %s: HTTP %d", spec.Name, resp.StatusCode)
	}

	compHash := sha256.New()
	var compBytes int64
	compCounter := &progressHashWriter{
		hash:     compHash,
		total:    &compBytes,
		onReport: report,
	}
	limitedBody := io.LimitReader(resp.Body, spec.CompressedSize+1)
	tee := io.TeeReader(limitedBody, compCounter)

	zr, err := zstd.NewReader(tee)
	if err != nil {
		return fmt.Errorf("offline: zstd reader for %s: %w", spec.Name, err)
	}
	defer zr.Close()

	dstPath := filepath.Join(dstDir, spec.Name)
	out, err := os.Create(dstPath)
	if err != nil {
		return err
	}
	decompHash := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(out, decompHash), io.LimitReader(zr, spec.DecompressedSize+1))
	closeErr := out.Close()
	if copyErr != nil {
		return fmt.Errorf("offline: decompress %s: %w", spec.Name, copyErr)
	}
	if closeErr != nil {
		return closeErr
	}
	// Drain trailing frame bytes so compressed hash and size cover the entire response.
	if _, err := io.Copy(io.Discard, tee); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if compBytes != spec.CompressedSize {
		return fmt.Errorf("offline: compressed size mismatch for %s: got %d want %d", spec.Name, compBytes, spec.CompressedSize)
	}
	if got := hex.EncodeToString(compHash.Sum(nil)); !strings.EqualFold(got, spec.CompressedHash) {
		return fmt.Errorf("offline: compressed hash mismatch for %s", spec.Name)
	}
	if n != spec.DecompressedSize {
		return fmt.Errorf("offline: decompressed size mismatch for %s: got %d want %d", spec.Name, n, spec.DecompressedSize)
	}
	if got := hex.EncodeToString(decompHash.Sum(nil)); !strings.EqualFold(got, spec.DecompressedHash) {
		return fmt.Errorf("offline: decompressed hash mismatch for %s", spec.Name)
	}
	return nil
}

type progressHashWriter struct {
	hash     io.Writer
	total    *int64
	onReport func(int64)
}

func (w *progressHashWriter) Write(p []byte) (int, error) {
	n, err := w.hash.Write(p)
	*w.total += int64(n)
	if n > 0 && w.onReport != nil {
		w.onReport(int64(n))
	}
	return n, err
}

func (c *Catalog) pairMatchesSpec(ctx context.Context, spec PairSpec) (bool, error) {
	dir := filepath.Join(c.root, spec.Pair.DirName())
	manifest, ok := readManifest(filepath.Join(dir, pairManifestFile))
	if !ok {
		return false, nil
	}
	if manifest.Version != spec.Version || manifest.Architecture != spec.Architecture || len(manifest.Files) != len(spec.Files) {
		return false, nil
	}
	byName := make(map[string]manifestFile, len(manifest.Files))
	for _, mf := range manifest.Files {
		byName[mf.Name] = mf
	}
	for _, f := range spec.Files {
		mf, ok := byName[f.Name]
		if !ok || mf.Size != f.DecompressedSize || !strings.EqualFold(mf.SHA256, f.DecompressedHash) {
			return false, nil
		}
		valid, err := verifyFileSHA256(ctx, filepath.Join(dir, f.Name), f.DecompressedSize, f.DecompressedHash)
		if err != nil {
			return false, err
		}
		if !valid {
			return false, nil
		}
	}
	return true, nil
}

func (c *Catalog) doRequest(req *http.Request) (*http.Response, error) {
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp == nil {
		return nil, errors.New("offline: empty HTTP response")
	}
	return resp, nil
}

func (c *Catalog) fetchAttachmentBaseURL(ctx context.Context) (string, error) {
	if c.serverInfoURL == "" {
		return "", nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.serverInfoURL, nil)
	if err != nil {
		return "", err
	}
	resp, err := c.doRequest(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var info struct {
		Capabilities struct {
			Attachments struct {
				BaseURL string `json:"base_url"`
			} `json:"attachments"`
		} `json:"capabilities"`
	}
	if err := json.UnmarshalRead(io.LimitReader(resp.Body, 1<<20), &info); err != nil {
		return "", err
	}
	baseURL := strings.TrimSpace(info.Capabilities.Attachments.BaseURL)
	if baseURL != "" && !strings.HasSuffix(baseURL, "/") {
		baseURL += "/"
	}
	return baseURL, nil
}

func (c *Catalog) beginOp(lang string) bool {
	c.opMu.Lock()
	defer c.opMu.Unlock()
	if _, busy := c.active[lang]; busy {
		return false
	}
	c.active[lang] = struct{}{}
	return true
}

func (c *Catalog) endOp(lang string) {
	c.opMu.Lock()
	defer c.opMu.Unlock()
	delete(c.active, lang)
}

func (c *Catalog) currentSnapshot() *catalogSnapshot {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.snapshot
}

func (c *Catalog) setSnapshot(snap *catalogSnapshot) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.snapshot = snap
}

func (c *Catalog) loadCached() error {
	if c.currentSnapshot() != nil || c.root == "" {
		return nil
	}
	raw, err := os.ReadFile(filepath.Join(c.root, catalogCacheFile))
	if err != nil {
		return err
	}
	var snap catalogSnapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		return err
	}
	if len(snap.Pairs) == 0 {
		return ErrInvalidCatalog
	}
	built := buildSnapshot(snap.AttachmentBaseURL, snap.ETag, snap.UpdatedAt, snap.Pairs)
	c.setSnapshot(built)
	return nil
}

func (c *Catalog) saveSnapshot(snap *catalogSnapshot) error {
	if err := os.MkdirAll(c.root, 0o755); err != nil {
		return err
	}
	raw, err := json.Marshal(snap, jsontext.WithIndent("  "), json.Deterministic(true))
	if err != nil {
		return err
	}
	dst := filepath.Join(c.root, catalogCacheFile)
	tmp := dst + ".tmp-" + randomSuffix()
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func (c *Catalog) discoverLocalPairs() []PairKey {
	if c.root == "" {
		return nil
	}
	entries, err := os.ReadDir(c.root)
	if err != nil {
		return nil
	}
	var pairs []PairKey
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		if pair, ok := parsePairDirName(entry.Name()); ok {
			pairs = append(pairs, pair)
		}
	}
	return pairs
}

func parsePairDirName(name string) (PairKey, bool) {
	if strings.HasPrefix(name, PivotLanguage+"-") {
		tgt := strings.TrimPrefix(name, PivotLanguage+"-")
		if norm, err := NormalizeLanguage(tgt); err == nil && norm == tgt && norm != PivotLanguage {
			return PairKey{Source: PivotLanguage, Target: norm}, true
		}
		return PairKey{}, false
	}
	if strings.HasSuffix(name, "-"+PivotLanguage) {
		src := strings.TrimSuffix(name, "-"+PivotLanguage)
		if norm, err := NormalizeLanguage(src); err == nil && norm == src && norm != PivotLanguage {
			return PairKey{Source: norm, Target: PivotLanguage}, true
		}
		return PairKey{}, false
	}
	return PairKey{}, false
}

func packLanguage(pair PairKey) string {
	if pair.Source == PivotLanguage && pair.Target != PivotLanguage {
		return pair.Target
	}
	if pair.Target == PivotLanguage && pair.Source != PivotLanguage {
		return pair.Source
	}
	return ""
}

type rsRecordsResponse struct {
	Data []rsRecord `json:"data"`
}

type rsRecord struct {
	Name             string `json:"name"`
	SourceLanguage   string `json:"sourceLanguage"`
	TargetLanguage   string `json:"targetLanguage"`
	FileType         string `json:"fileType"`
	Version          string `json:"version"`
	Architecture     string `json:"architecture"`
	DecompressedHash string `json:"decompressedHash"`
	DecompressedSize int64  `json:"decompressedSize"`
	FilterExpression string `json:"filter_expression"`
	Attachment       struct {
		Hash     string `json:"hash"`
		Size     int64  `json:"size"`
		Filename string `json:"filename"`
		Location string `json:"location"`
		Mimetype string `json:"mimetype"`
	} `json:"attachment"`
}

func selectDesktopPairs(records []rsRecord) []PairSpec {
	type groupKey struct {
		pair PairKey
		arch string
		ver  string
	}
	groups := make(map[groupKey][]FileSpec)

	for _, rec := range records {
		if !isDesktopStableRecord(rec) {
			continue
		}
		src, err := NormalizeLanguage(rec.SourceLanguage)
		if err != nil {
			continue
		}
		tgt, err := NormalizeLanguage(rec.TargetLanguage)
		if err != nil || src == tgt {
			continue
		}
		k := groupKey{
			pair: PairKey{Source: src, Target: tgt},
			arch: rec.Architecture,
			ver:  rec.Version,
		}
		groups[k] = append(groups[k], FileSpec{
			Name:             rec.Name,
			FileType:         rec.FileType,
			Location:         rec.Attachment.Location,
			CompressedHash:   rec.Attachment.Hash,
			CompressedSize:   rec.Attachment.Size,
			DecompressedHash: rec.DecompressedHash,
			DecompressedSize: rec.DecompressedSize,
		})
	}

	best := make(map[PairKey]PairSpec)
	for k, files := range groups {
		if !specHasRequiredFiles(files) {
			continue
		}
		slices.SortFunc(files, func(a, b FileSpec) int {
			return strings.Compare(a.Name, b.Name)
		})
		candidate := PairSpec{
			Pair:         k.pair,
			Version:      k.ver,
			Architecture: k.arch,
			Files:        files,
		}
		cur, exists := best[k.pair]
		if !exists || preferSpec(candidate, cur) {
			best[k.pair] = candidate
		}
	}

	out := make([]PairSpec, 0, len(best))
	for _, spec := range best {
		out = append(out, spec)
	}
	slices.SortFunc(out, func(a, b PairSpec) int {
		return strings.Compare(a.Pair.String(), b.Pair.String())
	})
	return out
}

func isDesktopStableRecord(rec rsRecord) bool {
	if strings.Contains(rec.FilterExpression, "== 'Android'") ||
		strings.Contains(rec.FilterExpression, "'nightly'") ||
		strings.Contains(rec.FilterExpression, "'beta'") {
		return false
	}
	if !isStableVersion(rec.Version) {
		return false
	}
	if archRank(rec.Architecture) == 0 {
		return false
	}
	if !isSafeFilename(rec.Name) {
		return false
	}
	if rec.DecompressedHash == "" || rec.DecompressedSize <= 0 ||
		rec.Attachment.Hash == "" || rec.Attachment.Size <= 0 ||
		rec.Attachment.Location == "" {
		return false
	}
	if rec.Attachment.Mimetype != "" && rec.Attachment.Mimetype != "application/zstd" {
		return false
	}
	lower := strings.ToLower(rec.Name)
	switch rec.FileType {
	case "model":
		return strings.HasPrefix(lower, "model") && strings.HasSuffix(lower, ".intgemm.alphas.bin")
	case "vocab":
		return strings.HasPrefix(lower, "vocab") && strings.HasSuffix(lower, ".spm")
	case "srcvocab":
		return strings.HasPrefix(lower, "srcvocab") && strings.HasSuffix(lower, ".spm")
	case "trgvocab":
		return strings.HasPrefix(lower, "trgvocab") && strings.HasSuffix(lower, ".spm")
	case "lex":
		return strings.HasPrefix(lower, "lex") && strings.HasSuffix(lower, ".bin")
	default:
		return false
	}
}

func isStableVersion(ver string) bool {
	if ver == "" {
		return false
	}
	for _, part := range strings.Split(ver, ".") {
		if part == "" {
			return false
		}
		for i := 0; i < len(part); i++ {
			if part[i] < '0' || part[i] > '9' {
				return false
			}
		}
	}
	return true
}

func archRank(arch string) int {
	switch arch {
	case "base":
		return 3
	case "base-memory":
		return 2
	case "tiny":
		return 1
	default:
		return 0
	}
}

func preferSpec(a, b PairSpec) bool {
	if ra, rb := archRank(a.Architecture), archRank(b.Architecture); ra != rb {
		return ra > rb
	}
	return compareVersions(a.Version, b.Version) > 0
}

func compareVersions(a, b string) int {
	pa := strings.Split(a, ".")
	pb := strings.Split(b, ".")
	n := max(len(pa), len(pb))
	for i := 0; i < n; i++ {
		var va, vb int
		if i < len(pa) {
			va, _ = strconv.Atoi(pa[i])
		}
		if i < len(pb) {
			vb, _ = strconv.Atoi(pb[i])
		}
		if va != vb {
			if va > vb {
				return 1
			}
			return -1
		}
	}
	return 0
}

func specHasRequiredFiles(files []FileSpec) bool {
	var hasModel, hasJoint, hasSrc, hasTrg bool
	for _, f := range files {
		switch f.FileType {
		case "model":
			hasModel = true
		case "vocab":
			hasJoint = true
		case "srcvocab":
			hasSrc = true
		case "trgvocab":
			hasTrg = true
		}
	}
	return hasModel && (hasJoint || (hasSrc && hasTrg))
}

func manifestHasRequiredFiles(files []manifestFile) bool {
	var hasModel, hasJoint, hasSrc, hasTrg bool
	for _, f := range files {
		switch f.FileType {
		case "model":
			hasModel = true
		case "vocab":
			hasJoint = true
		case "srcvocab":
			hasSrc = true
		case "trgvocab":
			hasTrg = true
		}
	}
	return hasModel && (hasJoint || (hasSrc && hasTrg))
}

func buildSnapshot(baseURL, etag string, updatedAt time.Time, pairs []PairSpec) *catalogSnapshot {
	if baseURL == "" {
		baseURL = DefaultAttachmentBaseURL
	}
	if !strings.HasSuffix(baseURL, "/") {
		baseURL += "/"
	}
	pairMap := make(map[PairKey]PairSpec, len(pairs))
	for _, spec := range pairs {
		pairMap[spec.Pair] = spec
	}
	return &catalogSnapshot{
		AttachmentBaseURL: baseURL,
		ETag:              etag,
		UpdatedAt:         updatedAt,
		Pairs:             pairs,
		pairMap:           pairMap,
	}
}

func isSafeFilename(name string) bool {
	return name != "" && name != "." && name != ".." &&
		!strings.ContainsAny(name, "/\\") && filepath.Base(name) == name
}

func readManifest(path string) (pairManifest, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return pairManifest{}, false
	}
	var m pairManifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return pairManifest{}, false
	}
	return m, true
}

func verifyFileSHA256(ctx context.Context, path string, expectedSize int64, expectedHash string) (bool, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() || info.Size() != expectedSize {
		return false, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()

	h := sha256.New()
	buf := make([]byte, 32*1024)
	for {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		n, readErr := f.Read(buf)
		if n > 0 {
			_, _ = h.Write(buf[:n])
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			return false, readErr
		}
	}
	return strings.EqualFold(hex.EncodeToString(h.Sum(nil)), expectedHash), nil
}

func dirFileBytes(dir string) int64 {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	var total int64
	for _, entry := range entries {
		if entry.Name() == pairManifestFile {
			continue
		}
		info, err := entry.Info()
		if err == nil && info.Mode().IsRegular() {
			total += info.Size()
		}
	}
	return total
}

func atomicReplaceDir(stageDir, targetDir string) error {
	var backupDir string
	if _, err := os.Lstat(targetDir); err == nil {
		backupDir = targetDir + ".old-" + randomSuffix()
		if err := os.Rename(targetDir, backupDir); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}

	if err := os.Rename(stageDir, targetDir); err != nil {
		if backupDir != "" {
			_ = os.Rename(backupDir, targetDir)
		}
		return err
	}
	if backupDir != "" {
		_ = os.RemoveAll(backupDir)
	}
	return nil
}

func randomSuffix() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}
