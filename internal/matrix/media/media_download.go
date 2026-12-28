// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package media

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/matrix/mxerr"
	"crychic/internal/netproxy"
)

// FetchOriginalBytes returns the full-resolution decrypted bytes of a Matrix
// media item from the disk cache, fetching from the homeserver if not yet
// cached (without saving to the user's Downloads folder).
func (m *Manager) FetchOriginalBytes(
	ctx context.Context,
	mxc id.ContentURIString,
	encFile *event.EncryptedFileInfo,
) ([]byte, string, error) {
	return m.fetchMediaBytes(ctx, mxc, encFile, MaxImageDownloadBytes, false)
}

// FetchBoundedBytes fetches (and decrypts if E2EE) a Matrix media item up to
// maxBytes without saving to Downloads, returning ErrMediaTooLarge if larger.
func (m *Manager) FetchBoundedBytes(
	ctx context.Context,
	mxc id.ContentURIString,
	encFile *event.EncryptedFileInfo,
	maxBytes int64,
) ([]byte, error) {
	if maxBytes <= 0 {
		return nil, ErrMediaTooLarge
	}
	data, _, err := m.fetchMediaBytes(ctx, mxc, encFile, maxBytes, true)
	return data, err
}

func (m *Manager) fetchMediaBytes(
	ctx context.Context,
	mxc id.ContentURIString,
	encFile *event.EncryptedFileInfo,
	maxBytes int64,
	strict bool,
) ([]byte, string, error) {
	if m == nil || mxc == "" {
		return nil, "", errNoMedia
	}
	diskKey := mediaOrigDiskKey(mxc, encFile != nil)
	if m.cache != nil {
		if data, mime, ok, err := m.cache.GetMedia(ctx, diskKey); err == nil && ok && len(data) > 0 {
			if strict && int64(len(data)) > maxBytes {
				return nil, "", ErrMediaTooLarge
			}
			return data, mime, nil
		}
		if path, ok := m.CachedMediaFile(ctx, FileRef{MXC: mxc, File: encFile}); ok {
			if st, err := os.Stat(path); err == nil && strict && st.Size() > maxBytes {
				return nil, "", ErrMediaTooLarge
			}
			if data, err := os.ReadFile(path); err == nil && len(data) > 0 {
				if strict && int64(len(data)) > maxBytes {
					return nil, "", ErrMediaTooLarge
				}
				return data, "", nil
			}
		}
	}
	baseURL, token, ok := m.session()
	if !ok {
		return nil, "", mxerr.ErrNotLoggedIn
	}
	parsed, err := mxc.Parse()
	if err != nil || parsed.IsEmpty() {
		return nil, "", fmt.Errorf("invalid media URI %q", mxc)
	}
	fetchCap := maxBytes
	if strict {
		fetchCap = maxBytes + 1
	}
	res := m.fetchMediaURL(ctx, m.imageClient, mediaEndpoint(baseURL, "download", parsed), token, fetchCap, 0, nil)
	if len(res.data) == 0 {
		if res.status > 0 {
			return nil, "", fmt.Errorf("download failed (HTTP %d)", res.status)
		}
		return nil, "", errors.New("download failed")
	}
	if strict && int64(len(res.data)) > maxBytes {
		return nil, "", ErrMediaTooLarge
	}
	if encFile != nil {
		if err := encFile.DecryptInPlace(res.data); err != nil {
			return nil, "", fmt.Errorf("decrypt media: %w", err)
		}
	}
	if m.cache != nil && !res.noStore && int64(len(res.data)) <= maxAttachmentCacheBytes {
		_ = m.cache.PutMedia(ctx, diskKey, res.mimeType, res.data)
	}
	m.clearMXCFailures(mxc)
	return res.data, res.mimeType, nil
}

// DownloadAttachment fetches (and decrypts if E2EE) a Matrix file/audio/video
// attachment with throttled progress updates, caches smaller files in cache.db,
// and saves it to destDir under a sanitized unique filename. A download that
// stops partway keeps what it received for the next download of the same
// attachment to resume, unless its context was cancelled for a cause other
// than ErrDownloadPaused.
func (m *Manager) DownloadAttachment(
	ctx context.Context,
	mxc id.ContentURIString,
	encFile *event.EncryptedFileInfo,
	filename, destDir string,
	expectedSize int64,
	onProgress func(downloaded, total int64),
) (string, error) {
	target := func() (string, error) { return AttachmentTarget(destDir, filename) }
	return m.saveAttachment(ctx, mxc, encFile, target, false, expectedSize, onProgress)
}

// SaveAttachmentAs downloads the attachment as DownloadAttachment does and
// writes it to path, replacing any file there once the download is whole.
func (m *Manager) SaveAttachmentAs(
	ctx context.Context,
	mxc id.ContentURIString,
	encFile *event.EncryptedFileInfo,
	path string,
	expectedSize int64,
	onProgress func(downloaded, total int64),
) (string, error) {
	target := func() (string, error) { return path, nil }
	return m.saveAttachment(ctx, mxc, encFile, target, true, expectedSize, onProgress)
}

func (m *Manager) saveAttachment(
	ctx context.Context,
	mxc id.ContentURIString,
	encFile *event.EncryptedFileInfo,
	attachmentPath func() (string, error),
	replace bool,
	expectedSize int64,
	onProgress func(downloaded, total int64),
) (string, error) {
	if m == nil || mxc == "" {
		return "", errors.New("missing attachment media URI")
	}
	if m.cache != nil {
		// A video played earlier is already a file.
		if src, ok, err := m.cache.MediaFile(ctx, FileKey(mxc, encFile)); err == nil && ok {
			target, err := attachmentPath()
			if err != nil {
				return "", err
			}
			in, err := os.Open(src)
			if err != nil {
				return "", fmt.Errorf("save attachment: %w", err)
			}
			n, err := writeAttachment(target, in, replace)
			_ = in.Close()
			if err != nil {
				return "", fmt.Errorf("save attachment: %w", err)
			}
			if onProgress != nil {
				onProgress(n, n)
			}
			return target, nil
		}
	}

	baseURL, token, ok := m.session()
	if !ok {
		return "", mxerr.ErrNotLoggedIn
	}
	parsed, err := mxc.Parse()
	if err != nil || parsed.IsEmpty() {
		return "", fmt.Errorf("invalid media URI %q", mxc)
	}
	key := FileKey(mxc, encFile)
	res, err := m.fetchResumable(ctx, key, mediaEndpoint(baseURL, "download", parsed), token, maxAttachmentDownloadBytes, expectedSize, onProgress)
	if err != nil {
		return "", err
	}
	defer func() { _ = os.Remove(res.path) }()
	data, err := os.ReadFile(res.path)
	if err != nil {
		return "", fmt.Errorf("download failed: %w", err)
	}
	if encFile != nil {
		// A file that fails its hash is not one to resume.
		if err := encFile.DecryptInPlace(data); err != nil {
			return "", fmt.Errorf("decrypt attachment: %w", err)
		}
	}

	target, err := attachmentPath()
	if err != nil {
		return "", err
	}
	if !res.noStore {
		m.keepMediaFile(ctx, key, filepath.Ext(target), int64(len(data)), bytes.NewReader(data))
	}
	if _, err := writeAttachment(target, bytes.NewReader(data), replace); err != nil {
		return "", fmt.Errorf("save attachment: %w", err)
	}
	return target, nil
}

// AttachmentTarget returns an unused path for filename in destDir, the
// user's Downloads folder the app found, or without one ~/Downloads,
// creating the folder.
func AttachmentTarget(destDir, filename string) (string, error) {
	if destDir == "" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			destDir = filepath.Join(home, "Downloads")
		} else {
			destDir = os.TempDir()
		}
	}
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return "", fmt.Errorf("create downloads directory: %w", err)
	}
	return uniqueFilePath(destDir, SanitizeFilename(filename)), nil
}

// writeAttachment writes r to a new file at dst and returns the bytes
// written. With replace it writes a temporary file beside dst and renames it
// over dst, so a failed write leaves any file there as it was.
func writeAttachment(dst string, r io.Reader, replace bool) (int64, error) {
	var out *os.File
	var err error
	if replace {
		out, err = os.CreateTemp(filepath.Dir(dst), "."+filepath.Base(dst)+".*")
	} else {
		out, err = os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	}
	if err != nil {
		return 0, err
	}
	// Mark the empty file before any untrusted bytes become visible.
	var n int64
	if err = markDownloadedFile(out); err == nil {
		n, err = io.Copy(out, r)
	}
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err == nil && replace {
		err = os.Rename(out.Name(), dst)
	}
	if err != nil {
		_ = os.Remove(out.Name())
	}
	return n, err
}

func newFileClient() *http.Client {
	transport := netproxy.CloneDefaultTransport()
	transport.ResponseHeaderTimeout = 20 * time.Second
	return &http.Client{Transport: transport}
}

// FileKey names the plaintext of an upload kept as a file in the media
// cache. An encrypted upload's key also covers the event's key, IV and
// ciphertext hash, so a copy only serves events that decrypt to it: a
// homeserver that hands out one mxc twice cannot swap one event's media
// for another's.
func FileKey(mxc id.ContentURIString, enc *event.EncryptedFileInfo) string {
	if enc == nil {
		return "file:" + string(mxc)
	}
	sum := sha256.Sum256([]byte(enc.Key.Key + "\x00" + enc.InitVector + "\x00" + enc.Hashes.SHA256))
	return "file:" + string(mxc) + "#" + hex.EncodeToString(sum[:])
}

// FileRef names an upload to keep as a file.
type FileRef struct {
	MXC  id.ContentURIString
	File *event.EncryptedFileInfo
	// Name and MIME are the event's file name and info.mimetype, which
	// give the file its extension.
	Name string
	MIME string
	// Size is the event's info.size, or 0 when unknown.
	Size int64
}

// fileExt is the extension ref's file goes by: players tell formats apart
// by it.
func (ref FileRef) FileExt() string {
	if ext := filepath.Ext(ref.Name); ext != "" {
		return ext
	}
	mediaType, _, _ := mime.ParseMediaType(ref.MIME)
	switch mediaType {
	case "video/mp4":
		return ".mp4"
	case "video/quicktime":
		return ".mov"
	case "video/webm":
		return ".webm"
	case "video/x-matroska":
		return ".mkv"
	case "video/ogg":
		return ".ogv"
	}
	if exts, _ := mime.ExtensionsByType(mediaType); len(exts) > 0 {
		return exts[0]
	}
	return ""
}

// CachedMediaFile returns the path of the local copy of the upload ref
// names, when the media cache holds one.
func (m *Manager) CachedMediaFile(ctx context.Context, ref FileRef) (string, bool) {
	if m == nil || m.cache == nil || ref.MXC == "" {
		return "", false
	}
	path, ok, err := m.cache.MediaFile(ctx, FileKey(ref.MXC, ref.File))
	return path, ok && err == nil
}

// InvalidateMediaFile removes any locally cached file for mxc so the next
// MediaFile call downloads it again.
func (m *Manager) InvalidateMediaFile(ctx context.Context, mxc id.ContentURIString, encFile *event.EncryptedFileInfo) {
	if m == nil || m.cache == nil || mxc == "" {
		return
	}
	_, _ = m.cache.DeleteMedia(ctx, []string{FileKey(mxc, encFile)})
}

// StreamSource returns the URL and request headers a player streams the
// upload ref names from. An encrypted upload has none: its hash covers the
// whole file, so nothing may play before all of it is checked. Neither has
// a homeserver that does not serve byte ranges.
func (m *Manager) StreamSource(ctx context.Context, ref FileRef) (string, map[string]string, bool) {
	if m == nil || ref.MXC == "" || ref.File != nil {
		return "", nil, false
	}
	baseURL, token, ok := m.session()
	if !ok {
		return "", nil, false
	}
	parsed, err := ref.MXC.Parse()
	if err != nil || parsed.IsEmpty() {
		return "", nil, false
	}
	download := mediaEndpoint(baseURL, "download", parsed)
	if !canNativeStream(m.proxy, download) {
		return "", nil, false
	}
	if !m.servesRanges(ctx, baseURL, download, token) {
		return "", nil, false
	}
	return download, map[string]string{"Authorization": "Bearer " + token}, true
}

// canNativeStream reports whether handing targetURL to the OS video player
// (GStreamer/AVFoundation/Android) will honor Crychic's proxy configuration.
// Native players do not read netproxy, so any proxied, manual, PAC, or
// proxy-off-with-system-proxy route must download through fileClient instead.
func canNativeStream(r *netproxy.Router, targetURL string) bool {
	if r == nil {
		r = netproxy.Default()
	}
	route := r.EffectiveRoute(targetURL)
	if route.Mode == config.ProxyModeManual || !route.Direct || route.Bypassed || route.PAC || route.Source != netproxy.SourceNone {
		return false
	}
	sys := r.EffectiveSystemSummary(targetURL)
	return sys.Source == netproxy.SourceNone && sys.Direct && !sys.PAC
}

// servesRanges reports whether the homeserver at baseURL answers byte range
// requests, which players need to seek and to read an MP4 whose index comes
// last. Synapse answers them with the whole file (element-hq/synapse#4780), which
// GStreamer fails on and AVFoundation waits on forever. It asks once per
// homeserver, with download, and asks again after a failed request.
// compat(element-hq/synapse#4780)
func (m *Manager) servesRanges(ctx context.Context, baseURL, download, token string) bool {
	if known, ok := m.rangeSupport.Load(baseURL); ok {
		if supported, ok := known.(bool); ok {
			return supported
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, download, nil)
	if err != nil {
		return false
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Range", "bytes=0-0")
	resp, err := m.httpClient.Do(req)
	if err != nil || resp == nil {
		return false
	}
	_ = resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusPartialContent:
		m.rangeSupport.Store(baseURL, true)
		return true
	case http.StatusOK:
		m.rangeSupport.Store(baseURL, false)
	}
	return false
}

// MediaFile returns the path of a local copy of the upload ref names,
// downloading it into the media cache once. An encrypted upload is
// decrypted, and refused unless the whole file matches its hash.
// onProgress, when set, receives the bytes received so far and the total,
// or 0 when unknown.
func (m *Manager) MediaFile(ctx context.Context, ref FileRef, onProgress func(downloaded, total int64)) (string, error) {
	if m == nil || ref.MXC == "" {
		return "", errNoMedia
	}
	if m.cache == nil {
		return "", ErrNoMediaCache
	}
	key := FileKey(ref.MXC, ref.File)
	if path, ok, err := m.cache.MediaFile(ctx, key); err == nil && ok {
		return path, nil
	}
	baseURL, token, ok := m.session()
	if !ok {
		return "", mxerr.ErrNotLoggedIn
	}
	parsed, err := ref.MXC.Parse()
	if err != nil || parsed.IsEmpty() {
		return "", fmt.Errorf("invalid media URI %q", ref.MXC)
	}
	if !m.cache.Fits(ref.Size) {
		return "", ErrMediaTooLarge
	}
	f, err := m.cache.CreateMediaFile()
	if err != nil {
		return "", err
	}
	tmp := f.Name()
	defer func() {
		_ = f.Close()
		if tmp != "" {
			_ = os.Remove(tmp)
		}
	}()
	if err := m.downloadToFile(ctx, mediaEndpoint(baseURL, "download", parsed), token, ref.File, f, m.cache.MaxBytes(), ref.Size, onProgress); err != nil {
		return "", err
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	path, err := m.cache.PutMediaFile(ctx, key, ref.FileExt(), tmp)
	if err != nil {
		return "", err
	}
	tmp = ""
	return path, nil
}

// downloadToFile streams dlURL into dst, decrypting it with encFile when set,
// and fails once the file passes limit bytes, unless limit is 0.
func (m *Manager) downloadToFile(
	ctx context.Context,
	dlURL, token string,
	encFile *event.EncryptedFileInfo,
	dst io.Writer,
	limit, expectedSize int64,
	onProgress func(downloaded, total int64),
) error {
	doGet := func(tok string) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, dlURL, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+tok)
		resp, err := m.fileClient.Do(req)
		if err != nil {
			return nil, err
		}
		if resp == nil {
			return nil, errors.New("download failed: empty response")
		}
		return resp, nil
	}
	resp, err := doGet(token)
	if err != nil {
		return err
	}
	if resp.StatusCode == http.StatusUnauthorized {
		_ = resp.Body.Close()
		newToken, ok := m.refreshToken(ctx, token)
		if !ok || newToken == "" || newToken == token {
			return fmt.Errorf("download failed (HTTP %d)", resp.StatusCode)
		}
		resp, err = doGet(newToken)
		if err != nil {
			return err
		}
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download failed (HTTP %d)", resp.StatusCode)
	}
	total := resp.ContentLength
	if total <= 0 {
		total = expectedSize
	}
	if limit > 0 && total > limit {
		return ErrMediaTooLarge
	}

	var body io.Reader = resp.Body
	var decrypted io.Closer
	if encFile != nil {
		if err := encFile.PrepareForDecryption(); err != nil {
			return fmt.Errorf("decrypt media: %w", err)
		}
		stream := encFile.DecryptStream(resp.Body)
		body, decrypted = stream, stream
	}
	if limit > 0 {
		body = io.LimitReader(body, limit+1)
	}
	counter := &progressWriter{w: dst, total: max(total, 0), onProgress: onProgress}
	n, err := io.Copy(counter, body)
	if err != nil {
		return err
	}
	if limit > 0 && n > limit {
		return ErrMediaTooLarge
	}
	if decrypted != nil {
		// Close checks the hash of everything read.
		if err := decrypted.Close(); err != nil {
			return fmt.Errorf("decrypt media: %w", err)
		}
	}
	counter.finish()
	return nil
}

// progressWriter reports the bytes written through it at most every
// progressInterval.
type progressWriter struct {
	w          io.Writer
	written    int64
	total      int64
	onProgress func(downloaded, total int64)
	lastEmit   time.Time
}

const progressInterval = 50 * time.Millisecond

func (p *progressWriter) Write(b []byte) (int, error) {
	n, err := p.w.Write(b)
	p.written += int64(n)
	if p.onProgress != nil && time.Since(p.lastEmit) >= progressInterval {
		p.lastEmit = time.Now()
		p.onProgress(p.written, p.total)
	}
	return n, err
}

func (p *progressWriter) finish() {
	if p.onProgress != nil {
		p.onProgress(p.written, max(p.total, p.written))
	}
}

// SanitizeFilename makes a sender-chosen name safe to save under.
func SanitizeFilename(name string) string {
	// Format characters such as U+202E reorder the displayed name, so
	// "invoice\u202efdp.exe" would show as a PDF.
	name = strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Cf, r) || unicode.IsControl(r) {
			return -1
		}
		if runtime.GOOS == "windows" && strings.ContainsRune(`<>:"|?*`, r) {
			return '_'
		}
		return r
	}, name)
	name = strings.TrimSpace(name)
	// Strip any path separators or traversal components.
	name = strings.ReplaceAll(name, "\\", "/")
	name = path.Base(name)
	name = strings.Trim(name, ". ")
	if name == "" || name == "." || name == "/" {
		return "attachment"
	}
	if !filepath.IsLocal(name) {
		// Windows also rejects reserved device names, even with extensions.
		return "_" + name
	}
	return name
}

func uniqueFilePath(dir, name string) string {
	candidate := filepath.Join(dir, name)
	if _, err := os.Stat(candidate); errors.Is(err, os.ErrNotExist) {
		return candidate
	}
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	for i := 1; i < 1000; i++ {
		next := filepath.Join(dir, fmt.Sprintf("%s (%d)%s", stem, i, ext))
		if _, err := os.Stat(next); errors.Is(err, os.ErrNotExist) {
			return next
		}
	}
	return filepath.Join(dir, fmt.Sprintf("%s-%d%s", stem, time.Now().Unix(), ext))
}

// Clear drops all in-memory decoded avatars and negative backoff entries.
func (m *Manager) Clear() {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.mem.reset()
	clear(m.failed)
	m.mu.Unlock()
}

// PrewarmFromDisk synchronously decodes up to maxPrewarm already-cached avatars
// from the local disk cache into L1 RAM (zero network I/O) so frame 0 renders
// cached room and space avatars immediately without flashing initials.
func (m *Manager) PrewarmFromDisk(ctx context.Context, mxcs []id.ContentURIString, size int) {
	if m == nil || m.cache == nil || len(mxcs) == 0 {
		return
	}
	if size <= 0 {
		size = 96
	}
	const maxPrewarm = 48
	seen := make(map[id.ContentURIString]struct{}, min(len(mxcs), maxPrewarm))
	unique := make([]id.ContentURIString, 0, min(len(mxcs), maxPrewarm))
	for _, u := range mxcs {
		if u == "" {
			continue
		}
		if _, dup := seen[u]; dup {
			continue
		}
		if m.Peek(Ref{MXC: u, Use: Avatar, Size: size}) != nil {
			continue
		}
		seen[u] = struct{}{}
		unique = append(unique, u)
		if len(unique) >= maxPrewarm {
			break
		}
	}
	if len(unique) == 0 {
		return
	}
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	for _, u := range unique {
		uri := u
		key := avatarRequest(uri, size).diskKey
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			if data, _, ok, err := m.cache.GetMedia(ctx, key); err == nil && ok && len(data) > 0 {
				if mi, err := decodeMedia(ctx, data, size, false, false); err == nil {
					m.storeMem(key, mi)
				}
			}
		}()
	}
	wg.Wait()
}
