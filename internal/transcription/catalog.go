// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package transcription

import (
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
)

var (
	ErrUnknownPack       = errors.New("transcription: unknown model pack")
	ErrInstallInProgress = errors.New("transcription: model operation already in progress")
)

// PackStatus describes the local installation state of an ASR language pack.
type PackStatus string

const (
	PackNotInstalled PackStatus = "not_installed"
	PackReady        PackStatus = "ready"
	// PackDamaged means the pack file is present but it, or a shared asset it
	// needs, is missing or has the wrong size. InstallPack repairs it.
	PackDamaged PackStatus = "damaged"
)

// PackInfo summarizes one ASR language pack metadata and local install state.
// DownloadBytes counts every asset InstallPack would still fetch.
type PackInfo struct {
	PackSpec
	Status        PackStatus
	DiskBytes     int64
	DownloadBytes int64
}

// InstallProgress reports streaming download progress for a pack installation.
type InstallProgress struct {
	PackID          string
	DownloadedBytes int64
	TotalBytes      int64
	Fraction        float64
}

// CatalogConfig configures a pinned TinyASR model Catalog.
type CatalogConfig struct {
	Root     string
	Client   *http.Client
	BaseURL  string
	Revision string
	Packs    []PackSpec
	OnChange func()
}

// Catalog manages immutable TinyASR model assets under <Root>/<Revision>/.
// Status queries never touch the network; downloads happen only via InstallPack.
type Catalog struct {
	root     string
	client   *http.Client
	baseURL  string
	revision string
	packs    []PackSpec
	packMap  map[string]PackSpec
	onChange func()

	opMu   sync.Mutex
	active map[string]struct{}
}

// NewCatalog creates a Catalog backed by cfg.Root.
func NewCatalog(cfg CatalogConfig) *Catalog {
	client := cfg.Client
	if client == nil {
		client = http.DefaultClient
	}
	rev := strings.TrimSpace(cfg.Revision)
	if rev == "" {
		rev = DefaultRevision
	}
	baseURL := strings.TrimSpace(cfg.BaseURL)
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}
	if !strings.HasSuffix(baseURL, "/") {
		baseURL += "/"
	}
	packs := cfg.Packs
	if len(packs) == 0 {
		packs = builtinPacks
	}
	cloned := make([]PackSpec, len(packs))
	packMap := make(map[string]PackSpec, len(packs))
	for i, p := range packs {
		p.Languages = slices.Clone(p.Languages)
		cloned[i] = p
		packMap[p.ID] = p
	}
	return &Catalog{
		root:     cfg.Root,
		client:   client,
		baseURL:  baseURL,
		revision: rev,
		packs:    cloned,
		packMap:  packMap,
		onChange: cfg.OnChange,
		active:   make(map[string]struct{}),
	}
}

// Revision returns the pinned Hugging Face revision string.
func (c *Catalog) Revision() string {
	if c == nil {
		return DefaultRevision
	}
	return c.revision
}

// Root returns the base directory containing revision subdirectories.
func (c *Catalog) Root() string {
	if c == nil {
		return ""
	}
	return c.root
}

// AssetPath returns the local path for an immutable model asset.
func (c *Catalog) AssetPath(asset AssetSpec) string {
	if c == nil || c.root == "" || asset.LocalName == "" {
		return ""
	}
	return filepath.Join(c.root, c.revision, asset.LocalName)
}

// IsAssetInstalled reports whether asset exists on disk with its unpacked size.
func (c *Catalog) IsAssetInstalled(asset AssetSpec) bool {
	size, ok := c.assetFileSize(asset)
	return ok && size == asset.UnpackedSize
}

func (c *Catalog) assetFileSize(asset AssetSpec) (int64, bool) {
	p := c.AssetPath(asset)
	if p == "" {
		return 0, false
	}
	info, err := os.Stat(p)
	if err != nil || !info.Mode().IsRegular() {
		return 0, false
	}
	return info.Size(), true
}

// IsPackReady reports whether packID and the shared Silero VAD asset are installed.
func (c *Catalog) IsPackReady(packID string) bool {
	spec, ok := c.Pack(packID)
	if !ok {
		return false
	}
	return c.IsAssetInstalled(spec.AssetSpec) && c.IsAssetInstalled(VADAsset)
}

// IsLIDReady reports whether TinyLID and Silero VAD are both installed.
func (c *Catalog) IsLIDReady() bool {
	return c.IsAssetInstalled(LIDAsset) && c.IsAssetInstalled(VADAsset)
}

// ParaPath returns the local path to tinypar.tpar if installed, or empty.
func (c *Catalog) ParaPath() string {
	if !c.IsAssetInstalled(ParaAsset) {
		return ""
	}
	return c.AssetPath(ParaAsset)
}

// Pack looks up one ASR language pack by ID.
func (c *Catalog) Pack(id string) (PackSpec, bool) {
	if c == nil {
		return PackSpec{}, false
	}
	p, ok := c.packMap[id]
	return p, ok
}

// Packs returns all catalog packs with their current local install state and sizes.
func (c *Catalog) Packs() []PackInfo {
	if c == nil {
		return nil
	}
	out := make([]PackInfo, 0, len(c.packs))
	for _, p := range c.packs {
		disk, present := c.assetFileSize(p.AssetSpec)
		pending := c.pendingAssetsForPack(p)
		var dl int64
		for _, asset := range pending {
			dl += asset.CompressedSize
		}
		status := PackReady
		switch {
		case !present:
			status = PackNotInstalled
		case len(pending) > 0:
			status = PackDamaged
		}
		out = append(out, PackInfo{
			PackSpec:      p,
			Status:        status,
			DiskBytes:     disk,
			DownloadBytes: dl,
		})
	}
	return out
}

// InstalledPacks returns all ready ASR packs in catalog order.
func (c *Catalog) InstalledPacks() []PackSpec {
	if c == nil {
		return nil
	}
	var out []PackSpec
	for _, p := range c.packs {
		if c.IsPackReady(p.ID) {
			out = append(out, p)
		}
	}
	return out
}

// TotalDiskBytes returns total bytes currently occupied under the revision directory.
func (c *Catalog) TotalDiskBytes() int64 {
	if c == nil || c.root == "" {
		return 0
	}
	dir := filepath.Join(c.root, c.revision)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	var total int64
	for _, e := range entries {
		if e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		if info, err := e.Info(); err == nil {
			total += info.Size()
		}
	}
	return total
}

func (c *Catalog) pendingAssetsForPack(spec PackSpec) []AssetSpec {
	var pending []AssetSpec
	for _, asset := range []AssetSpec{VADAsset, LIDAsset, ParaAsset, spec.AssetSpec} {
		if !c.IsAssetInstalled(asset) {
			pending = append(pending, asset)
		}
	}
	return pending
}

// NormalizeLanguage maps common BCP 47 / locale tags to TinyASR language codes.
// preferredScript ("zh-Hans" or "zh-Hant") disambiguates bare "zh".
func NormalizeLanguage(code, preferredScript string) string {
	s := strings.TrimSpace(strings.ReplaceAll(code, "_", "-"))
	if s == "" {
		return ""
	}
	lower := strings.ToLower(s)
	switch {
	case lower == "zh":
		if strings.EqualFold(strings.TrimSpace(preferredScript), "zh-Hant") {
			return "zh-Hant"
		}
		return "zh-Hans"
	case strings.HasPrefix(lower, "zh-hant") || lower == "zh-tw" || lower == "zh-hk" || lower == "zh-mo":
		return "zh-Hant"
	case strings.HasPrefix(lower, "zh-hans") || lower == "zh-cn" || lower == "zh-sg":
		return "zh-Hans"
	case lower == "yue" || strings.HasPrefix(lower, "yue-"):
		return "yue"
	case lower == "nb" || lower == "nn" || strings.HasPrefix(lower, "nb-") || strings.HasPrefix(lower, "nn-"):
		return "no"
	case lower == "iw" || strings.HasPrefix(lower, "iw-"):
		return "he"
	case lower == "in" || strings.HasPrefix(lower, "in-"):
		return "id"
	}
	parts := strings.Split(s, "-")
	if len(parts) == 1 {
		return strings.ToLower(parts[0])
	}
	return s
}

// preferredDefaultPack chooses the primary pack when multiple packs serve a
// language and none of them are installed yet.
var preferredDefaultPack = map[string]string{
	"en": "en-es-it-pt",
	"bn": "bn",
	"fa": "fa",
}

// ResolveLanguage finds the best PackSpec and canonical TinyASR language code
// for lang. Installed packs are always preferred over uninstalled packs.
func (c *Catalog) ResolveLanguage(lang, preferredScript string) (PackSpec, string, bool, bool) {
	if c == nil {
		return PackSpec{}, "", false, false
	}
	norm := NormalizeLanguage(lang, preferredScript)
	if norm == "" {
		return PackSpec{}, "", false, false
	}

	type match struct {
		pack      PackSpec
		canonical string
		installed bool
		exact     bool
	}
	var candidates []match

	base := strings.ToLower(strings.Split(norm, "-")[0])
	for _, p := range c.packs {
		installed := c.IsPackReady(p.ID)
		var matched string
		var exact bool
		for _, code := range p.Languages {
			if strings.EqualFold(code, norm) {
				matched = code
				exact = true
				break
			}
		}
		if matched == "" {
			for _, code := range p.Languages {
				codeBase := strings.ToLower(strings.Split(code, "-")[0])
				if codeBase == base {
					matched = code
					break
				}
			}
		}
		if matched != "" {
			candidates = append(candidates, match{
				pack:      p,
				canonical: matched,
				installed: installed,
				exact:     exact,
			})
		}
	}
	if len(candidates) == 0 {
		return PackSpec{}, "", false, false
	}

	preferredID := preferredDefaultPack[base]
	best := candidates[0]
	for _, cand := range candidates[1:] {
		if betterMatch(cand.installed, cand.exact, cand.pack.ID, best.installed, best.exact, best.pack.ID, preferredID, base) {
			best = cand
		}
	}
	return best.pack, best.canonical, best.installed, true
}

func betterMatch(aInst, aExact bool, aID string, bInst, bExact bool, bID, preferredID, base string) bool {
	if aInst != bInst {
		return aInst
	}
	if aExact != bExact {
		return aExact
	}
	if preferredID != "" {
		if aID == preferredID && bID != preferredID {
			return true
		}
		if bID == preferredID && aID != preferredID {
			return false
		}
	}
	if aID == base && bID != base {
		return true
	}
	if bID == base && aID != base {
		return false
	}
	return aID < bID
}

// InstallPack downloads and verifies packID along with any missing or damaged
// shared components (Silero VAD, TinyLID, TinyPar), decompresses them
// atomically, and notifies OnChange.
func (c *Catalog) InstallPack(ctx context.Context, packID string, onProgress func(InstallProgress)) error {
	if c == nil || c.root == "" {
		return errors.New("transcription: model directory is not configured")
	}
	spec, ok := c.Pack(packID)
	if !ok {
		return ErrUnknownPack
	}
	if !c.beginOp(packID) {
		return ErrInstallInProgress
	}
	defer c.endOp(packID)

	pending := c.pendingAssetsForPack(spec)
	if len(pending) == 0 {
		if onProgress != nil {
			onProgress(InstallProgress{PackID: packID, Fraction: 1})
		}
		return nil
	}

	revDir := filepath.Join(c.root, c.revision)
	if err := os.MkdirAll(revDir, 0o755); err != nil {
		return err
	}

	var totalBytes int64
	for _, asset := range pending {
		totalBytes += asset.CompressedSize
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
			PackID:          packID,
			DownloadedBytes: downloaded,
			TotalBytes:      totalBytes,
			Fraction:        frac,
		})
	}
	report(0)

	for _, asset := range pending {
		if err := c.downloadAsset(ctx, revDir, asset, report); err != nil {
			return err
		}
	}

	if c.onChange != nil {
		c.onChange()
	}
	return nil
}

// RemovePack removes the local .tzf file for packID. When no ASR packs remain
// installed in the revision directory, shared assets are also removed.
func (c *Catalog) RemovePack(packID string) error {
	if c == nil || c.root == "" {
		return nil
	}
	spec, ok := c.Pack(packID)
	if !ok {
		return ErrUnknownPack
	}
	if !c.beginOp(packID) {
		return ErrInstallInProgress
	}
	defer c.endOp(packID)

	removed := false
	p := c.AssetPath(spec.AssetSpec)
	if err := os.Remove(p); err == nil {
		removed = true
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}

	anyLeft := false
	for _, other := range c.packs {
		if _, present := c.assetFileSize(other.AssetSpec); present {
			anyLeft = true
			break
		}
	}
	if !anyLeft {
		for _, shared := range []AssetSpec{VADAsset, LIDAsset, ParaAsset} {
			if err := os.Remove(c.AssetPath(shared)); err == nil {
				removed = true
			}
		}
	}

	if removed && c.onChange != nil {
		c.onChange()
	}
	return nil
}

func (c *Catalog) downloadAsset(ctx context.Context, revDir string, asset AssetSpec, report func(int64)) error {
	if !isSafeFilename(asset.LocalName) {
		return fmt.Errorf("transcription: unsafe file name %q", asset.LocalName)
	}
	if strings.Contains(asset.RemotePath, "..") || strings.HasPrefix(asset.RemotePath, "/") {
		return fmt.Errorf("transcription: invalid remote path %q", asset.RemotePath)
	}
	url := strings.TrimRight(c.baseURL, "/") + "/" + asset.RemotePath
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return err
	}
	if resp == nil {
		return errors.New("transcription: empty HTTP response")
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("transcription: download %s: HTTP %d", asset.LocalName, resp.StatusCode)
	}

	tmpPath := filepath.Join(revDir, ".tmp-"+asset.LocalName+"-"+randomSuffix())
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	compHash := sha256.New()
	var compBytes int64
	counter := &progressHashWriter{
		hash:     compHash,
		total:    &compBytes,
		onReport: report,
	}
	limitSize := asset.CompressedSize
	var body io.Reader = resp.Body
	if limitSize > 0 {
		body = io.LimitReader(resp.Body, limitSize+1)
	}
	tee := io.TeeReader(body, counter)

	gz, err := gzip.NewReader(tee)
	if err != nil {
		return fmt.Errorf("transcription: gzip header for %s: %w", asset.LocalName, err)
	}
	defer func() { _ = gz.Close() }()

	out, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	written, copyErr := io.Copy(out, io.LimitReader(gz, asset.UnpackedSize+1))
	gzCloseErr := gz.Close()
	closeErr := out.Close()
	if copyErr != nil {
		return fmt.Errorf("transcription: decompress %s: %w", asset.LocalName, copyErr)
	}
	if gzCloseErr != nil {
		return fmt.Errorf("transcription: gzip checksum for %s: %w", asset.LocalName, gzCloseErr)
	}
	if closeErr != nil {
		return closeErr
	}
	if written != asset.UnpackedSize {
		return fmt.Errorf("transcription: unpacked size mismatch for %s: got %d want %d", asset.LocalName, written, asset.UnpackedSize)
	}
	if _, err := io.Copy(io.Discard, tee); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if asset.CompressedSize > 0 && compBytes != asset.CompressedSize {
		return fmt.Errorf("transcription: size mismatch for %s: got %d want %d", asset.LocalName, compBytes, asset.CompressedSize)
	}
	if asset.CompressedHash != "" {
		got := hex.EncodeToString(compHash.Sum(nil))
		if !strings.EqualFold(got, asset.CompressedHash) {
			return fmt.Errorf("transcription: sha256 mismatch for %s", asset.LocalName)
		}
	}

	dstPath := filepath.Join(revDir, asset.LocalName)
	if err := os.Rename(tmpPath, dstPath); err != nil {
		return err
	}
	cleanup = false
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

func (c *Catalog) beginOp(id string) bool {
	c.opMu.Lock()
	defer c.opMu.Unlock()
	if _, busy := c.active[id]; busy {
		return false
	}
	c.active[id] = struct{}{}
	return true
}

func (c *Catalog) endOp(id string) {
	c.opMu.Lock()
	defer c.opMu.Unlock()
	delete(c.active, id)
}

func isSafeFilename(name string) bool {
	if name == "" || name == "." || name == ".." {
		return false
	}
	return !strings.ContainsAny(name, "/\\") && filepath.Base(name) == name
}

func randomSuffix() string {
	var buf [8]byte
	_, _ = rand.Read(buf[:])
	return hex.EncodeToString(buf[:])
}
