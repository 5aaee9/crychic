// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package media

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/crypto/attachment"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/matrix/mxerr"
	"crychic/internal/mediacodec"
)

const maxUploadBytes = 100 * 1024 * 1024 // 100 MiB safety cap per upload

// UploadedMedia holds the Matrix event content produced by uploading a local file.
type UploadedMedia struct {
	Content *event.MessageEventContent
	// Extra is merged into Content when sending, for fields FileInfo
	// cannot carry: it omits is_animated when false.
	Extra map[string]any
	MXC   id.ContentURIString
}

// DecodeLocalMedia decodes a local picture for previews: an SVG stays a
// document, anything else decodes to a still bitmap within maxEdge (0 keeps
// the full size).
// DecodeMediaBytes decodes raw image bytes for previews: an SVG stays a
// document, anything else decodes to a still bitmap within maxEdge (0 keeps
// the full size).
func DecodeMediaBytes(raw []byte, maxEdge int) (*Image, error) {
	return decodeMedia(context.Background(), raw, maxEdge, false, true)
}

func DecodeLocalMedia(path string, maxEdge int) (*Image, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if st.Size() <= 0 || st.Size() > MaxImageDownloadBytes {
		return nil, fmt.Errorf("picture size %d out of range", st.Size())
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	var hdr [mediacodec.SniffBytes]byte
	n, _ := f.Read(hdr[:])
	_ = f.Close()
	if n > 0 && mediacodec.IsSVG(hdr[:n]) {
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		doc, err := mediacodec.SVGSource(raw)
		if err != nil {
			return nil, err
		}
		return &Image{SVG: doc}, nil
	}
	rgba, err := mediacodec.DecodeFile(context.Background(), path, maxEdge)
	if err != nil {
		return nil, err
	}
	return &Image{RGBA: rgba}, nil
}

type progressReadSeekCloser struct {
	r          io.ReadSeekCloser
	read       int64
	total      int64
	lastReport time.Time
	cb         func(sent, total int64)
}

func (p *progressReadSeekCloser) Read(b []byte) (int, error) {
	n, err := p.r.Read(b)
	if n > 0 {
		p.read += int64(n)
		if p.cb != nil {
			now := time.Now()
			if err == io.EOF || p.read >= p.total || now.Sub(p.lastReport) >= 60*time.Millisecond {
				p.lastReport = now
				p.cb(p.read, p.total)
			}
		}
	}
	return n, err
}

func (p *progressReadSeekCloser) Seek(offset int64, whence int) (int64, error) {
	pos, err := p.r.Seek(offset, whence)
	if err == nil {
		p.read = pos
		if p.cb != nil {
			p.cb(p.read, p.total)
		}
	}
	return pos, err
}

func (p *progressReadSeekCloser) Close() error {
	return p.r.Close()
}

// lockedReadSeekCloser serializes Read, Seek, and Close on a streaming upload
// body so Close cannot race with net/http's writeLoop after an early server
// response or context cancellation.
type lockedReadSeekCloser struct {
	mu     sync.Mutex
	r      io.ReadSeekCloser
	closed bool
}

func (l *lockedReadSeekCloser) Read(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return 0, io.ErrClosedPipe
	}
	return l.r.Read(p)
}

func (l *lockedReadSeekCloser) Seek(offset int64, whence int) (int64, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return 0, io.ErrClosedPipe
	}
	return l.r.Seek(offset, whence)
}

func (l *lockedReadSeekCloser) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return nil
	}
	l.closed = true
	return l.r.Close()
}

// canDecodeImage asks mediacodec whether this machine reads pictures of a
// type. Tests replace it to pin the answer.
var canDecodeImage = mediacodec.CanDecodeImage

// detectUploadMIME determines the MIME type of a local file to upload, by
// mediacodec.FileMIME's rule.
func detectUploadMIME(f *os.File, filename, hint string) string {
	var sniff [mediacodec.SniffBytes]byte
	n, _ := f.ReadAt(sniff[:], 0)
	return mediacodec.FileMIME(filename, sniff[:n], hint)
}

// imageDimensions returns the size of the image f holds, in pixels, or 0, 0
// when it cannot tell.
func imageDimensions(ctx context.Context, f *os.File, path, mimeType string) (int, int) {
	if mediacodec.IsVectorMIME(mimeType) {
		raw, err := io.ReadAll(io.LimitReader(f, mediacodec.MaxSVGBytes+1))
		if err != nil {
			return 0, 0
		}
		doc, err := mediacodec.SVGSource(raw)
		if err != nil {
			return 0, 0
		}
		return mediacodec.SVGIntrinsicSize(doc)
	}
	if path != "" {
		if w, h, err := mediacodec.ProbeFile(ctx, path); err == nil {
			return w, h
		}
		return 0, 0
	}
	w, h, err := mediacodec.ProbeReader(f)
	if err != nil {
		return 0, 0
	}
	return w, h
}

func (m *Manager) SetUploadSizeLimit(limit int64) {
	if m != nil {
		m.uploadSizeLimit.Store(limit)
	}
}

func (m *Manager) UploadLimit() int64 {
	if srv := m.uploadSizeLimit.Load(); srv > 0 && srv < maxUploadBytes {
		return srv
	}
	return maxUploadBytes
}

// uploadThumbnailEdge bounds the thumbnails uploads carry, within
// Element's 800×600.
// compat(element)
const uploadThumbnailEdge = 800

// Thumbnail is an encoded thumbnail to upload with a picture.
type Thumbnail struct {
	Data          []byte
	MIME          string
	Width, Height int
}

// MakeThumbnail returns a thumbnail of the picture in raw, or nil when the
// picture is small enough to show itself, animated or a vector document,
// which a bitmap thumbnail would not show as it is.
func MakeThumbnail(raw []byte) *Thumbnail {
	if mediacodec.IsSVG(raw) || mediacodec.IsAnimated(raw) {
		return nil
	}
	return scalePicture(context.Background(), raw, uploadThumbnailEdge, false)
}

// scalePicture does locally what the homeserver's /thumbnail does: fits the
// still picture in raw within edge pixels a side, or with crop fills an
// edge-pixel square and cuts off the rest. It returns nil when that leaves
// the picture as it is or no smaller.
func scalePicture(ctx context.Context, raw []byte, edge int, crop bool) *Thumbnail {
	w, h, err := mediacodec.Probe(ctx, raw)
	if err != nil || w <= 0 || h <= 0 {
		return nil
	}
	long, short := max(w, h), min(w, h)
	decodeEdge := edge
	if crop {
		if w == h && w <= edge {
			return nil
		}
		decodeEdge = min(long, (edge*long+short-1)/short)
	} else if long <= edge {
		return nil
	}
	decoded, err := mediacodec.Decode(ctx, raw, decodeEdge)
	if err != nil {
		return nil
	}
	rgba := decoded
	if crop {
		b := decoded.Bounds()
		side := min(edge, b.Dx(), b.Dy())
		x, y := b.Min.X+(b.Dx()-side)/2, b.Min.Y+(b.Dy()-side)/2
		rgba = image.NewRGBA(image.Rect(0, 0, side, side))
		draw.Draw(rgba, rgba.Bounds(), decoded, image.Pt(x, y), draw.Src)
	}
	t := &Thumbnail{Width: rgba.Bounds().Dx(), Height: rgba.Bounds().Dy()}
	t.Data, t.MIME, err = mediacodec.Encode(rgba, mediacodec.PurposeThumbnail)
	if err != nil || (!crop && len(t.Data) >= len(raw)) {
		return nil
	}
	return t
}

// videoThumbnail reads the video at path's size and length into info and
// returns its first frame as a JPEG thumbnail, nil where the platform cannot
// decode it.
func videoThumbnail(ctx context.Context, path string, info *event.FileInfo) *Thumbnail {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	frame, err := mediacodec.ExtractVideoFrame(ctx, path, uploadThumbnailEdge)
	if err != nil {
		return nil
	}
	info.Width, info.Height = frame.Width, frame.Height
	info.Duration = int(frame.Duration.Milliseconds())
	data, mimeType, err := mediacodec.Encode(frame.Image, mediacodec.PurposeVideoThumbnail)
	if err != nil {
		return nil
	}
	b := frame.Image.Bounds()
	return &Thumbnail{Data: data, MIME: mimeType, Width: b.Dx(), Height: b.Dy()}
}

// uploadThumbnail uploads t, encrypted when encrypt is true, and records it
// in info.
func (m *Manager) uploadThumbnail(ctx context.Context, info *event.FileInfo, t *Thumbnail, encrypt bool) error {
	mxc, file, err := m.UploadBytes(ctx, t.Data, t.MIME, encrypt)
	if err != nil {
		return err
	}
	m.KeepSentFile(ctx, FileKey(mxc, file), FileRef{MIME: t.MIME}.FileExt(), int64(len(t.Data)), bytes.NewReader(t.Data))
	if file != nil {
		info.ThumbnailFile = file
	} else {
		info.ThumbnailURL = mxc
	}
	info.ThumbnailInfo = &event.FileInfo{MimeType: t.MIME, Width: t.Width, Height: t.Height, Size: len(t.Data)}
	return nil
}

// uploadBytes uploads data, encrypted when encrypt is true, and returns its
// URI, plus the decryption info when encrypted.
func (m *Manager) UploadBytes(ctx context.Context, data []byte, mime string, encrypt bool) (id.ContentURIString, *event.EncryptedFileInfo, error) {
	return m.UploadBytesWithProgress(ctx, data, mime, encrypt, nil)
}

func (m *Manager) UploadBytesWithProgress(ctx context.Context, data []byte, mime string, encrypt bool, onProgress func(int64, int64)) (id.ContentURIString, *event.EncryptedFileInfo, error) {
	contentType := mime
	var enc *attachment.EncryptedFile
	if encrypt {
		enc = attachment.NewEncryptedFile()
		data = bytes.Clone(data)
		enc.EncryptInPlace(data)
		contentType = "application/octet-stream"
	}
	request := &mautrix.ReqUploadMedia{ContentBytes: data, ContentType: contentType}
	if onProgress != nil {
		pr := &lockedReadSeekCloser{r: &progressReadSeekCloser{r: bytesReadSeekCloser{bytes.NewReader(data)}, total: int64(len(data)), cb: onProgress}}
		defer func() { _ = pr.Close() }()
		request.ContentBytes = nil
		request.ContentLength = int64(len(data))
		request.Content = pr
	}
	resp, err := m.client.UploadMedia(ctx, request)
	if err != nil {
		return "", nil, err
	}
	if resp == nil {
		return "", nil, errors.New("upload media: empty response")
	}
	mxc := resp.ContentURI.CUString()
	if enc == nil {
		return mxc, nil, nil
	}
	return mxc, &event.EncryptedFileInfo{EncryptedFile: *enc, URL: mxc}, nil
}

// keepUploadedFile copies the sent file into the media cache as the local
// copy of mxc, so nothing shown from it downloads it again.
func (m *Manager) keepUploadedFile(filePath string, ref FileRef) {
	in, err := os.Open(filePath)
	if err != nil {
		return
	}
	defer in.Close()
	m.KeepSentFile(context.Background(), FileKey(ref.MXC, ref.File), ref.FileExt(), ref.Size, in)
}

// SetKeepSentMedia sets whether uploads keep their files in the media cache.
func (m *Manager) SetKeepSentMedia(keep bool) {
	if m != nil {
		m.keepSentCopies.Store(keep)
	}
}

// keepSentFile is keepMediaFile for a file this client sent.
func (m *Manager) KeepSentFile(ctx context.Context, key, ext string, size int64, r io.Reader) {
	if m.keepSentCopies.Load() {
		m.keepMediaFile(ctx, key, ext, size, r)
	}
}

// keepMediaFile stores size bytes of plaintext read from r in the media
// cache under key, a FileKey.
func (m *Manager) keepMediaFile(ctx context.Context, key, ext string, size int64, r io.Reader) {
	if m.cache == nil || !m.cache.Fits(size) {
		return
	}
	out, err := m.cache.CreateMediaFile()
	if err != nil {
		return
	}
	_, err = io.Copy(out, r)
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		_, err = m.cache.PutMediaFile(ctx, key, ext, out.Name())
	}
	if err != nil {
		_ = os.Remove(out.Name())
	}
}

type bytesReadSeekCloser struct{ *bytes.Reader }

func (bytesReadSeekCloser) Close() error { return nil }

// UploadMedia uploads a local file to the Matrix homeserver (encrypting it
// when encrypt is true), reporting byte progress via onProgress, and returns
// the ready-to-send MessageEventContent.
func (m *Manager) UploadMedia(
	ctx context.Context,
	filePath string,
	filename string,
	mimeHint string,
	encrypt bool,
	onProgress func(sent, total int64),
) (*UploadedMedia, error) {
	if m == nil || m.client == nil {
		return nil, mxerr.ErrNotLoggedIn
	}
	if filePath == "" {
		return nil, errors.New("missing file path")
	}
	f, err := os.Open(filePath)
	if err != nil {
		return nil, fmt.Errorf("open file: %w", err)
	}
	defer f.Close()

	st, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("stat file: %w", err)
	}
	if st.IsDir() {
		return nil, errors.New("cannot upload a directory")
	}
	fileSize := st.Size()
	if fileSize <= 0 {
		return nil, errors.New("file is empty")
	}
	if limit := m.UploadLimit(); fileSize > limit {
		return nil, &UploadTooLargeError{Size: fileSize, Limit: limit}
	}

	if filename == "" {
		filename = filepath.Base(filePath)
	}
	mimeType := detectUploadMIME(f, filename, mimeHint)

	msgType := event.MsgFile
	var raw []byte
	var videoThumb *Thumbnail
	var extra map[string]any
	info := &event.FileInfo{
		MimeType: mimeType,
		Size:     int(fileSize),
	}
	switch {
	case strings.HasPrefix(mimeType, "image/"):
		msgType = event.MsgImage
		if canDecodeImage(mimeType) == core.MediaUnsupported {
			// No decoder here reads it, so it goes as a picture without
			// size, thumbnail or is_animated, for clients that read it.
			break
		}
		info.Width, info.Height = imageDimensions(ctx, f, filePath, mimeType)
		_, _ = f.Seek(0, io.SeekStart)
		// Larger images stay without is_animated, which the spec reserves
		// for when the sender cannot tell.
		if fileSize <= MaxImageDownloadBytes {
			if b, err := os.ReadFile(filePath); err == nil {
				raw = b
				info.IsAnimated = mediacodec.IsAnimated(raw)
				if !info.IsAnimated {
					extra = map[string]any{"info": map[string]any{"is_animated": false}}
				}
			}
		}
	case strings.HasPrefix(mimeType, "video/"):
		msgType = event.MsgVideo
		videoThumb = videoThumbnail(ctx, filePath, info)
	case strings.HasPrefix(mimeType, "audio/"):
		msgType = event.MsgAudio
	}

	var reader io.ReadSeekCloser = f
	var encFile *attachment.EncryptedFile
	uploadMIME := mimeType
	uploadName := filename
	if encrypt {
		encFile = attachment.NewEncryptedFile()
		reader = encFile.EncryptStream(f)
		uploadMIME = "application/octet-stream"
		uploadName = ""
	}
	if onProgress != nil {
		onProgress(0, fileSize)
		reader = &progressReadSeekCloser{
			r:     reader,
			total: fileSize,
			cb:    onProgress,
		}
	}
	reader = &lockedReadSeekCloser{r: reader}

	resp, err := m.client.UploadMedia(ctx, &mautrix.ReqUploadMedia{
		Content:       reader,
		ContentLength: fileSize,
		ContentType:   uploadMIME,
		FileName:      uploadName,
	})
	closeErr := reader.Close()
	if err != nil {
		return nil, err
	}
	if closeErr != nil {
		return nil, fmt.Errorf("finalize upload: %w", closeErr)
	}
	if resp == nil {
		return nil, errors.New("upload media: empty response")
	}
	if onProgress != nil {
		onProgress(fileSize, fileSize)
	}

	mxc := resp.ContentURI.CUString()
	content := &event.MessageEventContent{
		MsgType:  msgType,
		Body:     filename,
		FileName: filename,
		Info:     info,
	}
	if encFile != nil {
		content.File = &event.EncryptedFileInfo{
			EncryptedFile: *encFile,
			URL:           mxc,
		}
	} else {
		content.URL = mxc
	}

	var thumb *Thumbnail
	switch {
	case videoThumb != nil:
		// No homeserver thumbnails video, so without one every client shows
		// a blank box until it downloads the whole file.
		_ = m.uploadThumbnail(ctx, info, videoThumb, encFile != nil)
	case encFile != nil && len(raw) > 0:
		// The homeserver cannot thumbnail ciphertext, so without one every
		// client downloads the whole picture to show it in the timeline.
		if t := MakeThumbnail(raw); t != nil && m.uploadThumbnail(ctx, info, t, true) == nil {
			thumb = t
		}
	}

	// Put the sent picture in memory, so its row renders without a frame
	// spent reading the local copy back.
	if len(raw) > 0 {
		ref := Ref{MXC: mxc, File: content.File, MIME: mimeType, Animated: &info.IsAnimated, Use: Inline, Size: InlineImageMaxEdge}
		shown := raw
		if thumb != nil {
			ref.ThumbMXC, ref.ThumbFile = info.ThumbnailFile.URL, info.ThumbnailFile
			shown = thumb.Data
		}
		req := ref.request()
		if mi, err := decodeMedia(context.Background(), shown, req.maxEdge, req.animated, req.pixels); err == nil {
			m.storeMem(req.memKey, mi)
		}
	}
	m.keepUploadedFile(filePath, FileRef{MXC: mxc, File: content.File, Name: filename, MIME: mimeType, Size: fileSize})

	return &UploadedMedia{
		Content: content,
		Extra:   extra,
		MXC:     mxc,
	}, nil
}

// UploadTooLargeError reports a file over the upload size limit, detected
// before any bytes are sent.
type UploadTooLargeError struct {
	Size  int64
	Limit int64
}

func (e *UploadTooLargeError) Error() string {
	return fmt.Sprintf("file is %d bytes, over the %d byte upload limit", e.Size, e.Limit)
}
