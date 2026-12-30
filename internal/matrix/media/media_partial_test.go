// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package media

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"maunium.net/go/mautrix/crypto/attachment"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

// stallingServer serves body. A request without a Range header gets its
// first half and then waits for the client to go, as a download stopped
// partway sees, until full is set; with ignoreRange it also answers range
// requests with the whole file.
type stallingServer struct {
	body    []byte
	stalled chan struct{}

	mu          sync.Mutex
	full        bool
	ignoreRange bool
	ranges      []string
}

func newStallingServer(body []byte) *stallingServer {
	return &stallingServer{body: body, stalled: make(chan struct{}, 1)}
}

func (s *stallingServer) handle(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.ranges = append(s.ranges, r.Header.Get("Range"))
	full, ignoreRange := s.full, s.ignoreRange
	s.mu.Unlock()
	if r.Header.Get("Range") != "" && !ignoreRange || full {
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(s.body))
		return
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(s.body)))
	_, _ = w.Write(s.body[:len(s.body)/2])
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
	select {
	case s.stalled <- struct{}{}:
	default:
	}
	<-r.Context().Done()
}

func (s *stallingServer) set(full, ignoreRange bool) {
	s.mu.Lock()
	s.full, s.ignoreRange = full, ignoreRange
	s.mu.Unlock()
}

func (s *stallingServer) lastRange() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ranges[len(s.ranges)-1]
}

// stopPartway downloads mxc until some of it has arrived and the server
// has sent half, then cancels the download with cause.
func stopPartway(t *testing.T, mm *Manager, srv *stallingServer, mxc id.ContentURIString, enc *event.EncryptedFileInfo, cause error) {
	t.Helper()
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	got := make(chan struct{}, 1)
	go func() {
		select {
		case <-got:
		case <-time.After(10 * time.Second):
		}
		select {
		case <-srv.stalled:
		case <-time.After(10 * time.Second):
		}
		cancel(cause)
	}()
	_, err := mm.DownloadAttachment(ctx, mxc, enc, "file.bin", t.TempDir(), 0, func(done, _ int64) {
		if done > 0 {
			select {
			case got <- struct{}{}:
			default:
			}
		}
	})
	if err == nil {
		t.Fatal("a stopped download saved")
	}
}

func TestPausedAttachmentDownloadResumes(t *testing.T) {
	t.Parallel()
	body := bytes.Repeat([]byte("0123456789"), 4000)
	srv := newStallingServer(body)
	mm := newServedMediaManager(t, srv.handle)
	const mxc = "mxc://example.org/resume"

	stopPartway(t, mm, srv, mxc, nil, ErrDownloadPaused)
	var first int64 = -1
	saved, err := mm.DownloadAttachment(context.Background(), mxc, nil, "file.bin", t.TempDir(), 0, func(done, _ int64) {
		if first < 0 {
			first = done
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(saved); !bytes.Equal(got, body) {
		t.Fatal("resumed download differs from the file")
	}
	kept, ok := strings.CutPrefix(srv.lastRange(), "bytes=")
	n, err := strconv.ParseInt(strings.TrimSuffix(kept, "-"), 10, 64)
	if !ok || err != nil || n <= 0 || n > int64(len(body)/2) {
		t.Fatalf("resumed request Range = %q, want it to start after the kept bytes", srv.lastRange())
	}
	if first < n {
		t.Fatalf("first progress after resuming = %d, want it to count the %d kept bytes", first, n)
	}
}

func TestCancelledAttachmentDownloadStartsOver(t *testing.T) {
	t.Parallel()
	body := bytes.Repeat([]byte("abcdefghij"), 4000)
	srv := newStallingServer(body)
	mm := newServedMediaManager(t, srv.handle)
	const mxc = "mxc://example.org/cancel"

	stopPartway(t, mm, srv, mxc, nil, context.Canceled)
	srv.set(true, false)
	if _, err := mm.DownloadAttachment(context.Background(), mxc, nil, "file.bin", t.TempDir(), 0, nil); err != nil {
		t.Fatal(err)
	}
	if r := srv.lastRange(); r != "" {
		t.Fatalf("download after a cancel asked for range %q, want the whole file", r)
	}

	srv.set(false, false)
	stopPartway(t, mm, srv, mxc+"2", nil, ErrDownloadPaused)
	mm.DiscardPartialDownload(mxc+"2", nil)
	srv.set(true, false)
	if _, err := mm.DownloadAttachment(context.Background(), mxc+"2", nil, "file.bin", t.TempDir(), 0, nil); err != nil {
		t.Fatal(err)
	}
	if r := srv.lastRange(); r != "" {
		t.Fatalf("download after discarding asked for range %q, want the whole file", r)
	}
}

func TestResumedDownloadStartsOverWhenRangesAreIgnored(t *testing.T) {
	t.Parallel()
	body := bytes.Repeat([]byte("klmnopqrst"), 4000)
	srv := newStallingServer(body)
	mm := newServedMediaManager(t, srv.handle)
	const mxc = "mxc://example.org/norange"

	stopPartway(t, mm, srv, mxc, nil, ErrDownloadPaused)
	srv.set(true, true)
	saved, err := mm.DownloadAttachment(context.Background(), mxc, nil, "file.bin", t.TempDir(), 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(saved); !bytes.Equal(got, body) {
		t.Fatal("download from a server without ranges differs from the file")
	}
}

func encryptedAttachmentBody(t *testing.T, mxc id.ContentURIString, plain []byte) (*event.EncryptedFileInfo, []byte) {
	t.Helper()
	enc := attachment.NewEncryptedFile()
	cipher := enc.Encrypt(plain)
	raw, err := json.Marshal(event.EncryptedFileInfo{EncryptedFile: *enc, URL: mxc})
	if err != nil {
		t.Fatal(err)
	}
	file := new(event.EncryptedFileInfo)
	if err := json.Unmarshal(raw, file); err != nil {
		t.Fatal(err)
	}
	return file, cipher
}

func TestDifferentEncryptedAttachmentDoesNotConsumePausedBytes(t *testing.T) {
	t.Parallel()
	const mxc = "mxc://example.org/shared"
	first := bytes.Repeat([]byte("first file"), 4000)
	second := bytes.Repeat([]byte("other file"), 4000)
	fileA, cipherA := encryptedAttachmentBody(t, mxc, first)
	fileB, cipherB := encryptedAttachmentBody(t, mxc, second)
	a, b := newStallingServer(cipherA), newStallingServer(cipherB)
	b.set(true, false)
	var serveSecond atomic.Bool
	mm := newServedMediaManager(t, func(w http.ResponseWriter, r *http.Request) {
		if serveSecond.Load() {
			b.handle(w, r)
		} else {
			a.handle(w, r)
		}
	})
	stopPartway(t, mm, a, mxc, fileA, ErrDownloadPaused)
	dir := t.TempDir()
	save := func(file *event.EncryptedFileInfo, want []byte) string {
		t.Helper()
		path, err := mm.DownloadAttachment(t.Context(), mxc, file, "file.bin", dir, 0, nil)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, want) {
			t.Fatalf("wrong plaintext for %q: %v", path, err)
		}
		return path
	}
	serveSecond.Store(true)
	pathB := save(fileB, second)
	if got := b.lastRange(); got != "" {
		t.Fatalf("second file resumed the first at %q", got)
	}
	serveSecond.Store(false)
	a.set(true, false)
	pathA := save(fileA, first)
	if a.lastRange() == "" || pathA == pathB {
		t.Fatalf("first file resumed with Range %q, saved paths %q and %q", a.lastRange(), pathA, pathB)
	}
}

func TestPausedEncryptedDownloadResumesAndDecrypts(t *testing.T) {
	t.Parallel()
	plain := bytes.Repeat([]byte("secret attachment "), 3000)
	file, cipher := encryptedAttachmentBody(t, "mxc://example.org/enc", plain)
	srv := newStallingServer(cipher)
	mm := newServedMediaManager(t, srv.handle)

	stopPartway(t, mm, srv, file.URL, file, ErrDownloadPaused)
	saved, err := mm.DownloadAttachment(context.Background(), file.URL, file, "file.bin", t.TempDir(), 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(saved); !bytes.Equal(got, plain) {
		t.Fatal("resumed encrypted download differs from the plaintext")
	}
	if srv.lastRange() == "" {
		t.Fatal("encrypted download started over instead of resuming")
	}
}

func TestContentRangeStart(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]int64{"bytes 100-199/200": 100, "bytes 0-0/*": 0} {
		if got, ok := contentRangeStart(in); !ok || got != want {
			t.Errorf("contentRangeStart(%q) = %d, %v; want %d", in, got, ok, want)
		}
	}
	for _, in := range []string{"", "bytes */200", "items 1-2/3"} {
		if _, ok := contentRangeStart(in); ok {
			t.Errorf("contentRangeStart(%q) accepted a range without a start", in)
		}
	}
}
