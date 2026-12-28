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

// UploadPhase is the step of an upload currently running.
type UploadPhase uint8

const (
	// UploadUploading streams the file bytes to the homeserver.
	UploadUploading UploadPhase = iota
	// UploadPreparing inspects the file before sending bytes.
	UploadPreparing
	// UploadThumbnailing extracts or encodes a preview thumbnail.
	UploadThumbnailing
	// UploadFinishing uploads the thumbnail and caches the sent copy.
	UploadFinishing
)

// UploadProgress reports an upload's current step, transferred bytes, and any
// preview decoded along the way.
type UploadProgress struct {
	Phase     UploadPhase
	Sent      int64
	Total     int64
	Thumbnail *Image
}

type uploadReporter struct {
	mu     sync.Mutex
	cb     func(UploadProgress)
	phase  UploadPhase
	sent   int64
	total  int64
	closed bool
}

func (r *uploadReporter) setPhase(phase UploadPhase) {
	if r == nil || r.cb == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return
	}
	r.phase = phase
	r.cb(UploadProgress{Phase: r.phase, Sent: r.sent, Total: r.total})
}

func (r *uploadReporter) setBytes(sent, total int64) {
	if r == nil || r.cb == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return
	}
	r.phase = UploadUploading
	r.sent = sent
	r.total = total
	r.cb(UploadProgress{Phase: r.phase, Sent: r.sent, Total: r.total})
}

func (r *uploadReporter) setThumbnail(img *Image) {
	if r == nil || r.cb == nil || img == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return
	}
	r.cb(UploadProgress{Phase: r.phase, Sent: r.sent, Total: r.total, Thumbnail: img})
}

func (r *uploadReporter) close() {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.closed = true
	r.mu.Unlock()
}

// DecodeMediaBytes decodes raw image bytes for previews: an SVG stays a
// document, anything else decodes to a still bitmap within maxEdge (0 keeps
// the full size).
func DecodeMediaBytes(raw []byte, maxEdge int) (*Image, error) {
	return decodeMedia(context.Background(), raw, maxEdge, 0, true)
}

// DecodeViewerBytes decodes raw for the image viewer: as DecodeMediaBytes
// at full size, but an animation also keeps its bytes, to play.
func DecodeViewerBytes(raw []byte) (*Image, error) {
	return decodeMedia(context.Background(), raw, 0, maxViewerAnimatedBytes, true)
}

// DecodeLocalMedia decodes a local picture for previews: an SVG stays a
// document, anything else decodes to a still bitmap within maxEdge (0 keeps
// the full size).
func DecodeLocalMedia(path string, maxEdge int) (*Image, error) {
	return decodeLocalMedia(path, maxEdge, 0)
}

// DecodeLocalViewer decodes a local picture for the image viewer: as
// DecodeLocalMedia at full size, but an animation also keeps its bytes, to
// play.
func DecodeLocalViewer(path string) (*Image, error) {
	return decodeLocalMedia(path, 0, maxViewerAnimatedBytes)
}

// decodeLocalMedia decodes the picture at path as decodeMedia does. Only an
// SVG or a picture that may be animated is read whole; any other streams
// into its decoder.
func decodeLocalMedia(path string, maxEdge int, maxAnimated int64) (*Image, error) {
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
	head := hdr[:n]
	if n > 0 && (mediacodec.IsSVG(head) || st.Size() <= maxAnimated && mayBeAnimated(head)) {
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		return decodeMedia(context.Background(), raw, maxEdge, maxAnimated, true)
	}
	rgba, err := mediacodec.DecodeFile(context.Background(), path, maxEdge)
	if err != nil {
		return nil, err
	}
	return &Image{RGBA: rgba}, nil
}

// mayBeAnimated reports whether a file starting with head may hold an
// animation: a GIF's second frame can lie past head, so every GIF may.
func mayBeAnimated(head []byte) bool {
	return mediacodec.IsAnimatableMIME(mediacodec.SniffMIME(head)) || mediacodec.IsAnimated(head)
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

// extractVideoFrame extracts a video's first frame. Tests replace it to control timing.
var extractVideoFrame = mediacodec.ExtractVideoFrame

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

// uploadPreviewEdge bounds the lightweight preview frame reported back to the
// composer while a video uploads.
const uploadPreviewEdge = 88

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
	return makeThumbnail(context.Background(), raw)
}

func makeThumbnail(ctx context.Context, raw []byte) *Thumbnail {
	if mediacodec.IsSVG(raw) || mediacodec.IsAnimated(raw) {
		return nil
	}
	return scalePicture(ctx, raw, uploadThumbnailEdge, false)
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

type videoThumbResult struct {
	thumb    *Thumbnail
	width    int
	height   int
	duration time.Duration
}

// videoThumbnail extracts the video at path's size, length, and first-frame
// thumbnail, reporting a small preview through onPreview as soon as the frame
// decodes.
func videoThumbnail(ctx context.Context, path string, onPreview func(*Image)) videoThumbResult {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	frame, err := extractVideoFrame(ctx, path, uploadThumbnailEdge)
	if err != nil {
		return videoThumbResult{}
	}
	if onPreview != nil && frame.Image != nil {
		onPreview(&Image{RGBA: mediacodec.FitRGBA(frame.Image, uploadPreviewEdge)})
	}
	res := videoThumbResult{width: frame.Width, height: frame.Height, duration: frame.Duration}
	data, mimeType, err := mediacodec.Encode(frame.Image, mediacodec.PurposeVideoThumbnail)
	if err != nil {
		return res
	}
	b := frame.Image.Bounds()
	res.thumb = &Thumbnail{Data: data, MIME: mimeType, Width: b.Dx(), Height: b.Dy()}
	return res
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
// when encrypt is true), reporting stage and byte progress via onProgress,
// and returns the ready-to-send MessageEventContent.
func (m *Manager) UploadMedia(
	ctx context.Context,
	filePath string,
	filename string,
	mimeHint string,
	encrypt bool,
	onProgress func(UploadProgress),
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

	rep := &uploadReporter{cb: onProgress, total: fileSize}
	type pendingThumbnail struct {
		done     chan struct{}
		cancel   context.CancelFunc
		thumb    *Thumbnail
		width    int
		height   int
		duration time.Duration
	}
	var pendingThumb *pendingThumbnail
	defer func() {
		rep.close()
		if pendingThumb != nil {
			pendingThumb.cancel()
			<-pendingThumb.done
		}
	}()

	rep.setPhase(UploadPreparing)

	if filename == "" {
		filename = filepath.Base(filePath)
	}
	mimeType := detectUploadMIME(f, filename, mimeHint)

	msgType := event.MsgFile
	var raw []byte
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
		if encrypt && len(raw) > 0 {
			// The homeserver cannot thumbnail ciphertext; scale concurrently with
			// the main upload so uploading starts immediately.
			thumbCtx, thumbCancel := context.WithCancel(ctx)
			pt := &pendingThumbnail{done: make(chan struct{}), cancel: thumbCancel}
			pendingThumb = pt
			go func() {
				defer close(pt.done)
				pt.thumb = makeThumbnail(thumbCtx, raw)
			}()
		}
	case strings.HasPrefix(mimeType, "video/"):
		msgType = event.MsgVideo
		// No homeserver thumbnails video; extract the first frame concurrently
		// so uploading starts immediately instead of waiting on decoding.
		thumbCtx, thumbCancel := context.WithCancel(ctx)
		pt := &pendingThumbnail{done: make(chan struct{}), cancel: thumbCancel}
		pendingThumb = pt
		go func() {
			defer close(pt.done)
			res := videoThumbnail(thumbCtx, filePath, rep.setThumbnail)
			pt.thumb = res.thumb
			pt.width = res.width
			pt.height = res.height
			pt.duration = res.duration
		}()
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
		rep.setBytes(0, fileSize)
		reader = &progressReadSeekCloser{
			r:     reader,
			total: fileSize,
			cb:    rep.setBytes,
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
	if pendingThumb != nil {
		select {
		case <-pendingThumb.done:
		default:
			rep.setPhase(UploadThumbnailing)
			<-pendingThumb.done
		}
		if pendingThumb.width > 0 && pendingThumb.height > 0 {
			info.Width, info.Height = pendingThumb.width, pendingThumb.height
		}
		if pendingThumb.duration > 0 {
			info.Duration = int(pendingThumb.duration.Milliseconds())
		}
		thumb = pendingThumb.thumb
	}

	if thumb != nil || len(raw) > 0 || m.keepSentCopies.Load() {
		rep.setPhase(UploadFinishing)
	}

	var uploadedImageThumb *Thumbnail
	if thumb != nil {
		if err := m.uploadThumbnail(ctx, info, thumb, encFile != nil); err == nil && encFile != nil && len(raw) > 0 {
			uploadedImageThumb = thumb
		}
	}

	// Put the sent picture in memory, so its row renders without a frame
	// spent reading the local copy back.
	if len(raw) > 0 {
		ref := Ref{MXC: mxc, File: content.File, MIME: mimeType, Animated: &info.IsAnimated, Use: Inline, Size: InlineImageMaxEdge}
		shown := raw
		if uploadedImageThumb != nil {
			ref.ThumbMXC, ref.ThumbFile = info.ThumbnailFile.URL, info.ThumbnailFile
			shown = uploadedImageThumb.Data
		}
		req := ref.request()
		if mi, err := decodeMedia(context.Background(), shown, req.maxEdge, req.maxAnimated, req.pixels); err == nil {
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
