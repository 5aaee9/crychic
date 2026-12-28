// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package media

import (
	"context"
	"errors"
	"fmt"
	"image"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/matrix/mxerr"
	"crychic/internal/mediacodec"
)

// Peek returns the picture ref names when it is already in memory, without
// I/O.
func (m *Manager) Peek(ref Ref) *Image {
	if ref.MXC == "" {
		return nil
	}
	if mi := m.peek(ref.request().memKey); mi != nil {
		return mi
	}
	if fb, ok := ref.fallbackRequest(); ok {
		return m.peek(fb.memKey)
	}
	return nil
}

// Fetch resolves the picture ref names from memory, the disk cache or the
// homeserver. Concurrent callers for the same picture share one fetch.
func (m *Manager) Fetch(ctx context.Context, ref Ref) (*Image, error) {
	return m.FetchWithProgress(ctx, ref, nil)
}

// FetchWithProgress is Fetch reporting the bytes downloaded so far to
// onProgress, also when it joins another caller's fetch. total is 0 when
// the server does not say.
func (m *Manager) FetchWithProgress(ctx context.Context, ref Ref, onProgress func(done, total int64)) (*Image, error) {
	mi, err := m.fetchWithWatcher(ctx, ref.request(), onProgress)
	if err != nil && ctx.Err() == nil && !errors.Is(err, mxerr.ErrNotLoggedIn) {
		if fb, ok := ref.fallbackRequest(); ok {
			if fbImg, fbErr := m.fetchWithWatcher(ctx, fb, onProgress); fbErr == nil {
				return fbImg, nil
			}
		}
	}
	return mi, err
}

func (m *Manager) fetchWithWatcher(ctx context.Context, req mediaRequest, onProgress func(done, total int64)) (*Image, error) {
	if m != nil && onProgress != nil && req.mxc != "" {
		w := &progressWatcher{fn: onProgress}
		m.mu.Lock()
		m.watchers[req.memKey] = append(m.watchers[req.memKey], w)
		m.mu.Unlock()
		defer func() {
			m.mu.Lock()
			if rest := slices.DeleteFunc(m.watchers[req.memKey], func(o *progressWatcher) bool { return o == w }); len(rest) > 0 {
				m.watchers[req.memKey] = rest
			} else {
				delete(m.watchers, req.memKey)
			}
			m.mu.Unlock()
		}()
	}
	return m.fetch(ctx, req)
}

// RetryAfter reports whether ref's last failure is eligible for automatic
// retry and how long callers should wait before trying again.
func (m *Manager) RetryAfter(ref Ref) (time.Duration, bool) {
	if m == nil || ref.MXC == "" {
		return 0, false
	}
	req := ref.request()
	fb, hasFB := ref.fallbackRequest()
	m.mu.Lock()
	defer m.mu.Unlock()
	if hasFB {
		if fail, ok := m.failed[fb.memKey]; ok {
			if !fail.retryable {
				return 0, false
			}
			return max(time.Duration(0), time.Until(fail.retryAfter)), true
		}
	}
	fail, ok := m.failed[req.memKey]
	if !ok || !fail.retryable {
		return 0, false
	}
	return max(time.Duration(0), time.Until(fail.retryAfter)), true
}

// ClearFailure drops any negative-cache backoff and attempt history for ref
// so an explicit retry fetches from the cache or homeserver at once.
func (m *Manager) ClearFailure(ref Ref) {
	if m == nil || ref.MXC == "" {
		return
	}
	req := ref.request()
	fb, hasFB := ref.fallbackRequest()
	m.mu.Lock()
	delete(m.failed, req.memKey)
	delete(m.failAttempts, req.memKey)
	if hasFB {
		delete(m.failed, fb.memKey)
		delete(m.failAttempts, fb.memKey)
	}
	m.mu.Unlock()
	m.group.Forget(req.memKey)
	if hasFB {
		m.group.Forget(fb.memKey)
	}
}

// clearMXCFailures drops negative-cache entries for every cached variant of
// mxc once its original bytes are available locally, and notifies mounted
// media views to retry.
func (m *Manager) clearMXCFailures(mxc id.ContentURIString) {
	if m == nil || mxc == "" {
		return
	}
	suffix := ":" + string(mxc)
	var cleared []string
	m.mu.Lock()
	for k := range m.failed {
		if strings.HasSuffix(k, suffix) {
			delete(m.failed, k)
			delete(m.failAttempts, k)
			cleared = append(cleared, k)
		}
	}
	m.mu.Unlock()
	for _, k := range cleared {
		m.group.Forget(k)
	}
	if len(cleared) > 0 {
		m.bumpRetryGen()
	}
}

// InvalidateOriginal clears any negative-cache backoff, in-flight deduplication,
// and disk-cached original bytes for mxc so the next Original fetch
// requests a fresh copy from the homeserver.
func (m *Manager) InvalidateOriginal(ctx context.Context, mxc id.ContentURIString, encFile *event.EncryptedFileInfo) {
	if m == nil || mxc == "" {
		return
	}
	req := originalRequest(mxc, encFile)
	m.mu.Lock()
	delete(m.failed, req.memKey)
	delete(m.failAttempts, req.memKey)
	m.mu.Unlock()
	m.group.Forget(req.memKey)
	if m.cache != nil {
		_, _ = m.cache.DeleteMedia(ctx, []string{req.diskKey})
	}
}

// reportProgress tells key's watchers how far its download is.
func (m *Manager) reportProgress(key string, done, total int64) {
	m.mu.Lock()
	watchers := slices.Clone(m.watchers[key])
	m.mu.Unlock()
	for _, w := range watchers {
		w.fn(done, total)
	}
}

// fetch resolves req, sharing one in-flight fetch among concurrent callers
// and refusing keys in negative-cache backoff.
func (m *Manager) fetch(ctx context.Context, req mediaRequest) (*Image, error) {
	if m == nil || req.mxc == "" {
		return nil, errNoMedia
	}
	m.mu.Lock()
	if mi := m.memGetLocked(req.memKey); mi != nil {
		m.mu.Unlock()
		return mi, nil
	}
	if fail, ok := m.failed[req.memKey]; ok {
		if time.Now().Before(fail.retryAfter) {
			m.mu.Unlock()
			return nil, fail.error()
		}
		delete(m.failed, req.memKey)
	}
	m.mu.Unlock()

	ch := m.group.DoChan(req.memKey, func() (any, error) {
		// Another fetch may have landed between the checks above and this
		// call becoming the leader; re-check under the lock.
		m.mu.Lock()
		if mi := m.memGetLocked(req.memKey); mi != nil {
			m.mu.Unlock()
			return mi, nil
		}
		if fail, ok := m.failed[req.memKey]; ok {
			if time.Now().Before(fail.retryAfter) {
				m.mu.Unlock()
				return nil, fail.error()
			}
			delete(m.failed, req.memKey)
		}
		m.mu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), req.timeout)
		defer cancel()
		mi, err := m.load(ctx, req)
		if err == nil {
			if req.keep {
				m.storeMem(req.memKey, mi)
			} else {
				m.mu.Lock()
				delete(m.failed, req.memKey)
				delete(m.failAttempts, req.memKey)
				m.mu.Unlock()
			}
		}
		return mi, err
	})
	select {
	case res := <-ch:
		mi, _ := res.Val.(*Image)
		return mi, res.Err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// load resolves req from the disk cache, else from the homeserver, and
// caches downloaded bytes on disk.
func (m *Manager) load(ctx context.Context, req mediaRequest) (*Image, error) {
	if m.cache != nil {
		if data, _, ok, err := m.cache.GetMedia(ctx, req.diskKey); err == nil && ok && len(data) > 0 {
			mi, err := m.decodeBounded(ctx, data, req)
			if err == nil {
				if req.source == sourceOriginal {
					m.clearMXCFailures(req.mxc)
				}
				return mi, nil
			}
			if ctx.Err() != nil || errors.Is(err, ErrImageTooLarge) || errors.Is(err, image.ErrFormat) {
				return nil, err
			}
		}
	}

	if mi, ok := m.loadLocalCopy(ctx, req); ok {
		return mi, nil
	}

	baseURL, token, ok := m.session()
	if !ok {
		return nil, mxerr.ErrNotLoggedIn
	}
	parsed, err := req.mxc.Parse()
	if err != nil || parsed.IsEmpty() {
		m.markFailed(req.memKey, permanentBackoff)
		return nil, fmt.Errorf("invalid media URI %q", req.mxc)
	}

	select {
	case m.sem <- struct{}{}:
		defer func() { <-m.sem }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	res := m.download(ctx, baseURL, token, parsed, req)
	if len(res.data) == 0 {
		m.recordDownloadFailure(req.memKey, res)
		return nil, fmt.Errorf("empty media response (HTTP %d)", res.status)
	}
	if req.encFile != nil {
		if err := req.encFile.DecryptInPlace(res.data); err != nil {
			m.markFailed(req.memKey, permanentBackoff)
			return nil, fmt.Errorf("decrypt media: %w", err)
		}
	}
	mi, err := m.decodeBounded(ctx, res.data, req)
	if err != nil {
		if ctx.Err() == nil {
			m.markFailedWithErr(req.memKey, permanentBackoff, err)
		}
		return nil, err
	}
	if m.cache != nil && !res.noStore && (req.maxDiskBytes == 0 || int64(len(res.data)) <= req.maxDiskBytes) {
		_ = m.cache.PutMedia(ctx, req.diskKey, res.mimeType, res.data)
	}
	if req.source == sourceOriginal {
		m.clearMXCFailures(req.mxc)
	}
	return mi, nil
}

// loadLocalCopy resolves req from an already-cached original of req.mxc on
// disk (either a media file or the cached original blob from lightbox/copy),
// scaling it as the homeserver's thumbnail would be. A scaled picture is
// cached under req.diskKey; the local copy already holds the original.
func (m *Manager) loadLocalCopy(ctx context.Context, req mediaRequest) (*Image, bool) {
	if m.cache == nil {
		return nil, false
	}
	var data []byte
	if path, ok, err := m.cache.MediaFile(ctx, FileKey(req.mxc, req.encFile)); err == nil && ok {
		// The download cap guards the network; a local copy only has to fit
		// what a picture may decode from.
		if st, err := os.Stat(path); err == nil && st.Size() <= MaxImageDownloadBytes {
			data, _ = os.ReadFile(path)
		}
	}
	if len(data) == 0 && req.source != sourceOriginal {
		if orig, _, ok, err := m.cache.GetMedia(ctx, mediaOrigDiskKey(req.mxc, req.encFile != nil)); err == nil && ok && len(orig) > 0 && int64(len(orig)) <= MaxImageDownloadBytes {
			data = orig
		}
	}
	if len(data) == 0 {
		return nil, false
	}
	scaled := false
	if req.source != sourceOriginal && !mediacodec.IsSVG(data) && !mediacodec.IsAnimated(data) {
		if t := scalePicture(ctx, data, req.maxEdge, req.source == sourceThumbnailCrop); t != nil {
			data, scaled = t.Data, true
		}
	}
	mi, err := m.decodeBounded(ctx, data, req)
	if err != nil {
		return nil, false
	}
	if scaled {
		_ = m.cache.PutMedia(ctx, req.diskKey, "", data)
	}
	return mi, true
}

// decodeBounded decodes in one of decodeSem's slots, so opening large
// sticker or emoji packs never saturates every CPU core, and a large
// picture also waits for largeDecodeSem's. A still picture whose pixels
// the request does not need stays bytes, for the UI to decode at the size
// it shows it.
func (m *Manager) decodeBounded(ctx context.Context, data []byte, req mediaRequest) (*Image, error) {
	if !req.pixels {
		return decodeMedia(ctx, data, req.maxEdge, req.maxAnimated, false)
	}
	if w, h, err := mediacodec.Probe(ctx, data); err == nil && int64(w)*int64(h) >= largeDecodePixels {
		select {
		case m.largeDecodeSem <- struct{}{}:
			defer func() { <-m.largeDecodeSem }()
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	select {
	case m.decodeSem <- struct{}{}:
		defer func() { <-m.decodeSem }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return decodeMedia(ctx, data, req.maxEdge, req.maxAnimated, true)
}

// decodeMedia turns fetched bytes into a Image. An SVG stays a
// document. An animated image of at most maxAnimated bytes stays as bytes
// for native playback (0 plays none). A still picture stays bytes too,
// unless pixels is set: then it decodes to a bitmap within maxEdge (0 keeps
// the full size), and an animation kept as bytes adds its first frame.
func decodeMedia(ctx context.Context, data []byte, maxEdge int, maxAnimated int64, pixels bool) (*Image, error) {
	if mediacodec.IsSVG(data) {
		doc, err := mediacodec.SVGSource(data)
		if err != nil {
			return nil, err
		}
		return &Image{SVG: doc}, nil
	}
	var animated []byte
	if int64(len(data)) <= maxAnimated && mediacodec.IsAnimated(data) {
		if !pixels {
			return &Image{Animated: data}, nil
		}
		animated = data
	}
	if !pixels {
		return &Image{Still: data}, nil
	}
	rgba, err := mediacodec.Decode(ctx, data, maxEdge)
	if err != nil {
		return nil, err
	}
	return &Image{Animated: animated, RGBA: rgba}, nil
}

// session returns the homeserver base URL and access token media requests
// authenticate with.
func (m *Manager) session() (baseURL, token string, ok bool) {
	if m.client == nil {
		return "", "", false
	}
	return m.client.Session()
}

func mediaEndpoint(baseURL, endpoint string, parsed id.ContentURI) string {
	return fmt.Sprintf("%s/_matrix/client/v1/media/%s/%s/%s", baseURL, endpoint,
		url.PathEscape(parsed.Homeserver), url.PathEscape(parsed.FileID))
}

func (m *Manager) download(ctx context.Context, baseURL, token string, parsed id.ContentURI, req mediaRequest) mediaFetchResult {
	client := m.imageClient
	if req.small {
		client = m.httpClient
	}
	dlURL := mediaEndpoint(baseURL, "download", parsed)
	progress := func(done, total int64) { m.reportProgress(req.memKey, done, total) }
	if req.source == sourceOriginal {
		return m.fetchMediaURL(ctx, client, dlURL, token, req.maxBytes, 0, progress)
	}
	method := "scale"
	if req.source == sourceThumbnailCrop {
		method = "crop"
	}
	thumbURL := fmt.Sprintf("%s?width=%d&height=%d&method=%s", mediaEndpoint(baseURL, "thumbnail", parsed), req.maxEdge, req.maxEdge, method)
	thumbCtx, thumbCancel := ctx, func() {}
	if !req.small {
		thumbCtx, thumbCancel = context.WithTimeout(ctx, thumbnailAttemptTimeout)
	}
	res := m.fetchMediaURL(thumbCtx, client, thumbURL, token, req.maxBytes, 0, progress)
	thumbCancel()
	if len(res.data) > 0 {
		return res
	}
	if ctx.Err() != nil || !downloadAfterThumbnail(res.status) {
		return res
	}
	return m.fetchMediaURL(ctx, client, dlURL, token, req.maxBytes, 0, progress)
}

// downloadAfterThumbnail reports whether a failed thumbnail request leaves
// the file worth downloading. Servers answer 400, 404 or 500 for files they
// cannot thumbnail, such as SVG; a refusal, a rate limit, gone media or an
// unreachable remote server fails the download too.
func downloadAfterThumbnail(status int) bool {
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusGone, http.StatusTooManyRequests,
		http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return false
	}
	return true
}
