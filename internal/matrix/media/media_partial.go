// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package media

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

// ErrDownloadPaused is the cause to cancel an attachment download's context
// with to keep the bytes it has received, so the next download of the same
// attachment resumes from there. Any other cancellation drops them.
var ErrDownloadPaused = errors.New("download paused")

// partialDownload is an attachment download that stopped partway: the
// bytes the homeserver sent, still encrypted for an encrypted upload, in a
// file of their own.
type partialDownload struct {
	path string
}

// claimPartial takes the kept partial download of key, so no other
// download appends to the same file.
func (m *Manager) claimPartial(key string) (string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.partials[key]
	if ok {
		delete(m.partials, key)
	}
	return p.path, ok
}

// keepPartial keeps path as the partial download of key, dropping any
// other one kept meanwhile.
func (m *Manager) keepPartial(key, path string) {
	m.mu.Lock()
	if m.partials == nil {
		m.partials = make(map[string]partialDownload)
	}
	old, had := m.partials[key]
	m.partials[key] = partialDownload{path: path}
	m.mu.Unlock()
	if had && old.path != path {
		_ = os.Remove(old.path)
	}
}

// DiscardPartialDownload drops the bytes kept from an interrupted download
// of the attachment, so the next download starts over.
func (m *Manager) DiscardPartialDownload(mxc id.ContentURIString, encFile *event.EncryptedFileInfo) {
	if m == nil || mxc == "" {
		return
	}
	if path, ok := m.claimPartial(FileKey(mxc, encFile)); ok {
		_ = os.Remove(path)
	}
}

// createPartialFile opens a new file for a partial download: in the media
// cache, which removes ones left behind by an earlier run, or else in the
// system's temporary folder.
func (m *Manager) createPartialFile() (*os.File, error) {
	if m.cache != nil {
		if f, err := m.cache.CreateMediaFile(); err == nil {
			return f, nil
		}
	}
	return os.CreateTemp("", "crychic-download-*"+".part")
}

// openPartial reopens the kept partial download of key for appending, or
// creates a new one, and returns it with the bytes it already holds.
func (m *Manager) openPartial(key string) (*os.File, int64, error) {
	if path, ok := m.claimPartial(key); ok {
		if f, err := os.OpenFile(path, os.O_RDWR, 0); err == nil {
			if size, err := f.Seek(0, io.SeekEnd); err == nil {
				return f, size, nil
			}
			_ = f.Close()
		}
		_ = os.Remove(path)
	}
	f, err := m.createPartialFile()
	return f, 0, err
}

// resumableFetch is what fetchResumable received.
type resumableFetch struct {
	// path is the file holding the whole download, which the caller owns.
	path    string
	noStore bool
}

// fetchResumable downloads dlURL into a partial download of key, picking up
// where a kept one stopped when the homeserver answers byte ranges, and
// starting over where it does not. When it fails with bytes received, it
// keeps them for the next download of key, unless ctx was cancelled for any
// cause other than ErrDownloadPaused or the bytes cannot be resumed.
func (m *Manager) fetchResumable(
	ctx context.Context,
	key, dlURL, token string,
	limit, expectedSize int64,
	onProgress func(downloaded, total int64),
) (resumableFetch, error) {
	f, offset, err := m.openPartial(key)
	if err != nil {
		return resumableFetch{}, fmt.Errorf("download failed: %w", err)
	}
	path := f.Name()
	keep, done := false, false
	defer func() {
		_ = f.Close()
		switch {
		case done:
		case keep && resumable(ctx):
			if info, err := os.Stat(path); err == nil && info.Size() > 0 {
				m.keepPartial(key, path)
				return
			}
			_ = os.Remove(path)
		default:
			_ = os.Remove(path)
		}
	}()
	restart := func() error {
		offset = 0
		if err := f.Truncate(0); err != nil {
			return err
		}
		_, err := f.Seek(0, io.SeekStart)
		return err
	}

	refreshed := false
	for range 4 {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, dlURL, nil)
		if err != nil {
			return resumableFetch{}, err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		if offset > 0 {
			req.Header.Set("Range", "bytes="+strconv.FormatInt(offset, 10)+"-")
		}
		resp, err := m.fileClient.Do(req)
		if err != nil || resp == nil {
			keep = true
			if err == nil {
				err = errors.New("empty response")
			}
			return resumableFetch{}, fmt.Errorf("download failed: %w", err)
		}
		switch {
		case resp.StatusCode == http.StatusUnauthorized && !refreshed:
			_ = resp.Body.Close()
			refreshed = true
			if newToken, ok := m.refreshToken(ctx, token); ok && newToken != "" && newToken != token {
				token = newToken
				continue
			}
			keep = true
			return resumableFetch{}, fmt.Errorf("download failed (HTTP %d)", resp.StatusCode)
		case resp.StatusCode == http.StatusRequestedRangeNotSatisfiable && offset > 0:
			// The kept bytes do not fit what the homeserver holds.
			_ = resp.Body.Close()
			if err := restart(); err != nil {
				return resumableFetch{}, fmt.Errorf("download failed: %w", err)
			}
			continue
		case resp.StatusCode == http.StatusPartialContent && offset > 0:
			if start, ok := contentRangeStart(resp.Header.Get("Content-Range")); !ok || start != offset {
				_ = resp.Body.Close()
				if err := restart(); err != nil {
					return resumableFetch{}, fmt.Errorf("download failed: %w", err)
				}
				continue
			}
		case resp.StatusCode == http.StatusOK:
			// A homeserver that ignores the range sends the whole file.
			if offset > 0 {
				if err := restart(); err != nil {
					_ = resp.Body.Close()
					return resumableFetch{}, fmt.Errorf("download failed: %w", err)
				}
			}
		default:
			_ = resp.Body.Close()
			keep = true
			return resumableFetch{}, fmt.Errorf("download failed (HTTP %d)", resp.StatusCode)
		}

		res, err := m.copyResumable(f, resp, offset, limit, expectedSize, onProgress)
		_ = resp.Body.Close()
		if err != nil {
			keep = !errors.Is(err, ErrMediaTooLarge)
			return resumableFetch{}, err
		}
		if err := f.Sync(); err != nil {
			return resumableFetch{}, fmt.Errorf("download failed: %w", err)
		}
		done = true
		res.path = path
		return res, nil
	}
	keep = true
	return resumableFetch{}, errors.New("download failed")
}

// copyResumable appends the body of resp, which starts offset bytes into
// the file, to f.
func (m *Manager) copyResumable(f *os.File, resp *http.Response, offset, limit, expectedSize int64, onProgress func(downloaded, total int64)) (resumableFetch, error) {
	total := expectedSize
	if resp.ContentLength > 0 {
		total = offset + resp.ContentLength
	}
	if limit > 0 && total > limit {
		return resumableFetch{}, ErrMediaTooLarge
	}
	var body io.Reader = resp.Body
	if limit > 0 {
		body = io.LimitReader(body, limit-offset+1)
	}
	counter := &progressWriter{w: f, written: offset, total: max(total, 0), onProgress: onProgress}
	if _, err := io.Copy(counter, body); err != nil {
		return resumableFetch{}, fmt.Errorf("download failed: %w", err)
	}
	if limit > 0 && counter.written > limit {
		return resumableFetch{}, ErrMediaTooLarge
	}
	if counter.written == 0 {
		return resumableFetch{}, errors.New("download failed")
	}
	counter.finish()
	cc := strings.ToLower(resp.Header.Get("Cache-Control"))
	return resumableFetch{noStore: strings.Contains(cc, "no-store")}, nil
}

// resumable reports whether a download that stopped under ctx keeps its
// bytes: one that failed on its own or was paused does.
func resumable(ctx context.Context) bool {
	return ctx.Err() == nil || errors.Is(context.Cause(ctx), ErrDownloadPaused)
}

// contentRangeStart is the first byte a Content-Range header such as
// "bytes 100-199/200" covers.
func contentRangeStart(v string) (int64, bool) {
	rest, ok := strings.CutPrefix(strings.TrimSpace(v), "bytes ")
	if !ok {
		return 0, false
	}
	first, _, ok := strings.Cut(rest, "-")
	if !ok {
		return 0, false
	}
	n, err := strconv.ParseInt(strings.TrimSpace(first), 10, 64)
	return n, err == nil && n >= 0
}
