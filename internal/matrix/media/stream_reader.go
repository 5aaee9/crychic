// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package media

import (
	"container/list"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	streamChunkSize      = 256 * 1024 // 256 KiB per HTTP Range chunk
	streamCacheMaxChunks = 24         // 6 MiB bounded LRU cache
	streamRequestTimeout = 20 * time.Second
)

var errStreamClosed = errors.New("media stream closed")

type streamChunk struct {
	idx  int64
	data []byte
}

type chunkFetch struct {
	done chan struct{}
	data []byte
	err  error
}

// StreamReader serves random-access reads over HTTP byte ranges through
// Manager.fileClient (honoring netproxy and 401 token refresh) with a small
// bounded LRU chunk cache.
type StreamReader struct {
	mgr       *Manager
	url       string
	size      int64
	chunkSize int64
	maxChunks int

	ctx    context.Context
	cancel context.CancelFunc

	mu       sync.Mutex
	token    string
	closed   bool
	cache    map[int64]*list.Element
	lru      *list.List
	inflight map[int64]*chunkFetch
}

func newStreamReader(m *Manager, url, token string, size int64) *StreamReader {
	ctx, cancel := context.WithCancel(context.Background())
	return &StreamReader{
		mgr:       m,
		url:       url,
		size:      size,
		chunkSize: streamChunkSize,
		maxChunks: streamCacheMaxChunks,
		ctx:       ctx,
		cancel:    cancel,
		token:     token,
		cache:     make(map[int64]*list.Element, streamCacheMaxChunks),
		lru:       list.New(),
		inflight:  make(map[int64]*chunkFetch),
	}
}

// OpenStream opens a chunk-cached HTTP Range reader for the upload ref names.
// Encrypted uploads are refused because their hash covers the whole file;
// homeservers that do not answer 206 Partial Content are also refused.
func (m *Manager) OpenStream(ctx context.Context, ref FileRef) (*StreamReader, bool) {
	if m == nil || ref.MXC == "" || ref.File != nil {
		return nil, false
	}
	baseURL, token, ok := m.session()
	if !ok {
		return nil, false
	}
	parsed, err := ref.MXC.Parse()
	if err != nil || parsed.IsEmpty() {
		return nil, false
	}
	if known, ok := m.rangeSupport.Load(baseURL); ok {
		if supported, ok := known.(bool); ok && !supported {
			return nil, false
		}
	}
	download := mediaEndpoint(baseURL, "download", parsed)
	total, tok, ok := m.probeRange(ctx, baseURL, download, token, ref.Size)
	if !ok || total <= 0 {
		return nil, false
	}
	return newStreamReader(m, download, tok, total), true
}

// probeRange checks whether baseURL answers byte range requests (206 Partial
// Content) and extracts the total upload size from Content-Range. Synapse
// answers range requests with 200 OK and the whole file (element-hq/synapse#4780),
// which is cached per homeserver so subsequent opens skip the probe.
// compat(element-hq/synapse#4780)
func (m *Manager) probeRange(ctx context.Context, baseURL, download, token string, expectedSize int64) (int64, string, bool) {
	for attempt := 0; attempt < 2; attempt++ {
		reqCtx, cancel := context.WithTimeout(ctx, streamRequestTimeout)
		req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, download, nil)
		if err != nil {
			cancel()
			return 0, token, false
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Range", "bytes=0-0")
		resp, err := m.fileClient.Do(req)
		if err != nil || resp == nil {
			cancel()
			return 0, token, false
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64))
		_ = resp.Body.Close()
		cancel()

		if resp.StatusCode == http.StatusUnauthorized && attempt == 0 {
			if newToken, ok := m.refreshToken(ctx, token); ok && newToken != "" && newToken != token {
				token = newToken
				continue
			}
			return 0, token, false
		}
		switch resp.StatusCode {
		case http.StatusPartialContent:
			m.rangeSupport.Store(baseURL, true)
			total := parseContentRangeTotal(resp.Header.Get("Content-Range"))
			if total <= 0 {
				total = expectedSize
			}
			return total, token, total > 0
		case http.StatusOK:
			m.rangeSupport.Store(baseURL, false)
			return 0, token, false
		default:
			return 0, token, false
		}
	}
	return 0, token, false
}

// parseContentRangeTotal extracts <total> from "bytes <start>-<end>/<total>".
func parseContentRangeTotal(header string) int64 {
	_, after, ok := strings.Cut(header, "/")
	if !ok {
		return 0
	}
	s := strings.TrimSpace(after)
	if s == "" || s == "*" {
		return 0
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n <= 0 {
		return 0
	}
	return n
}

// Size returns the total length of the remote upload in bytes.
func (r *StreamReader) Size() int64 {
	if r == nil {
		return 0
	}
	return r.size
}

// Cancel aborts any in-flight HTTP range requests immediately so a blocked
// caller (such as player.Close waiting on decoding goroutines) unblocks at once.
func (r *StreamReader) Cancel() {
	if r == nil {
		return
	}
	r.cancel()
}

// Close cancels all in-flight HTTP requests immediately and releases cached
// chunks. Safe to call more than once and concurrently with ReadAt.
func (r *StreamReader) Close() error {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	r.closed = true
	clear(r.cache)
	r.lru.Init()
	r.mu.Unlock()
	r.cancel()
	return nil
}

// ReadAt implements io.ReaderAt using bounded-size HTTP byte-range chunks.
func (r *StreamReader) ReadAt(p []byte, off int64) (int, error) {
	if r == nil {
		return 0, errStreamClosed
	}
	if off < 0 {
		return 0, errors.New("media: negative offset")
	}
	if off >= r.size {
		return 0, io.EOF
	}
	if len(p) == 0 {
		return 0, nil
	}

	want := min(int64(len(p)), r.size-off)
	var written int
	for int64(written) < want {
		pos := off + int64(written)
		idx := pos / r.chunkSize
		chunkOff := pos % r.chunkSize

		data, err := r.getChunk(idx)
		if err != nil {
			return written, err
		}
		if chunkOff >= int64(len(data)) {
			return written, io.ErrUnexpectedEOF
		}
		n := copy(p[written:int(want)], data[chunkOff:])
		if n == 0 {
			return written, io.ErrUnexpectedEOF
		}
		written += n
	}
	if written < len(p) {
		return written, io.EOF
	}
	return written, nil
}

func (r *StreamReader) getChunk(idx int64) ([]byte, error) {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return nil, errStreamClosed
	}
	if el, ok := r.cache[idx]; ok {
		if ch, ok := el.Value.(*streamChunk); ok {
			r.lru.MoveToFront(el)
			data := ch.data
			r.mu.Unlock()
			return data, nil
		}
	}
	if cf, ok := r.inflight[idx]; ok {
		r.mu.Unlock()
		select {
		case <-cf.done:
			return cf.data, cf.err
		case <-r.ctx.Done():
			return nil, r.ctx.Err()
		}
	}
	cf := &chunkFetch{done: make(chan struct{})}
	r.inflight[idx] = cf
	tok := r.token
	r.mu.Unlock()

	data, newTok, err := r.fetchChunk(idx, tok)

	r.mu.Lock()
	delete(r.inflight, idx)
	if newTok != "" {
		r.token = newTok
	}
	if err == nil && !r.closed {
		if el, ok := r.cache[idx]; ok {
			if ch, ok := el.Value.(*streamChunk); ok {
				ch.data = data
			}
			r.lru.MoveToFront(el)
		} else {
			el := r.lru.PushFront(&streamChunk{idx: idx, data: data})
			r.cache[idx] = el
			for r.lru.Len() > r.maxChunks {
				back := r.lru.Back()
				if back == nil {
					break
				}
				r.lru.Remove(back)
				if ch, ok := back.Value.(*streamChunk); ok {
					delete(r.cache, ch.idx)
				}
			}
		}
	}
	cf.data, cf.err = data, err
	r.mu.Unlock()
	close(cf.done)
	return data, err
}

func (r *StreamReader) fetchChunk(idx int64, token string) ([]byte, string, error) {
	start := idx * r.chunkSize
	end := min(start+r.chunkSize-1, r.size-1)
	expectedLen := end - start + 1
	rangeHeader := fmt.Sprintf("bytes=%d-%d", start, end)

	for attempt := 0; attempt < 2; attempt++ {
		if err := r.ctx.Err(); err != nil {
			return nil, token, err
		}
		reqCtx, cancel := context.WithTimeout(r.ctx, streamRequestTimeout)
		req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, r.url, nil)
		if err != nil {
			cancel()
			return nil, token, err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Range", rangeHeader)
		resp, err := r.mgr.fileClient.Do(req)
		if err != nil {
			cancel()
			return nil, token, err
		}
		if resp == nil {
			cancel()
			return nil, token, errors.New("stream read failed: empty response")
		}
		if resp.StatusCode == http.StatusUnauthorized && attempt == 0 {
			_ = resp.Body.Close()
			cancel()
			if newToken, ok := r.mgr.refreshToken(r.ctx, token); ok && newToken != "" && newToken != token {
				token = newToken
				continue
			}
			return nil, token, fmt.Errorf("stream read failed (HTTP %d)", resp.StatusCode)
		}
		if resp.StatusCode != http.StatusPartialContent {
			_ = resp.Body.Close()
			cancel()
			return nil, token, fmt.Errorf("stream read failed (HTTP %d)", resp.StatusCode)
		}
		data, err := io.ReadAll(io.LimitReader(resp.Body, expectedLen+1))
		_ = resp.Body.Close()
		cancel()
		if err != nil {
			return nil, token, err
		}
		if int64(len(data)) > expectedLen {
			data = data[:expectedLen]
		}
		if len(data) == 0 {
			return nil, token, io.ErrUnexpectedEOF
		}
		return data, token, nil
	}
	return nil, token, errors.New("stream read failed")
}
