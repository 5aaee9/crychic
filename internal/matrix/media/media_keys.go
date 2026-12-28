// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package media

import (
	"errors"
	"fmt"
	"time"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/mediacodec"
	"crychic/internal/state"
)

func avatarCacheKey(mxc id.ContentURIString, size int) string {
	if size <= 0 {
		size = 96
	}
	return fmt.Sprintf("avatar:%d:%s", size, mxc)
}

func imageMemKey(mxc id.ContentURIString, maxEdge int) string {
	if maxEdge <= 0 {
		maxEdge = 720
	}
	return fmt.Sprintf("img:%d:%s", maxEdge, mxc)
}

func imageDiskKey(mxc id.ContentURIString, encrypted bool, maxEdge int) string {
	if encrypted {
		return "img:enc:" + string(mxc)
	}
	if maxEdge <= 0 {
		maxEdge = 720
	}
	return fmt.Sprintf("img:%d:%s", maxEdge, mxc)
}

func mediaMemKey(mxc id.ContentURIString, maxEdge int) string {
	if maxEdge <= 0 {
		maxEdge = 720
	}
	return fmt.Sprintf("media:%d:%s", maxEdge, mxc)
}

func mediaOrigDiskKey(mxc id.ContentURIString, encrypted bool) string {
	if encrypted {
		return "img:enc:" + string(mxc)
	}
	return "img:orig:" + string(mxc)
}

var (
	errNoMedia      = errors.New("missing media URI")
	ErrNoMediaCache = errors.New("media cache unavailable")
)

// mediaSource is the homeserver endpoint a fetch downloads from.
type mediaSource uint8

const (
	// sourceThumbnailCrop and sourceThumbnailScale ask /thumbnail for a
	// server-side thumbnail and fall back to /download when the server cannot
	// thumbnail the file.
	sourceThumbnailCrop mediaSource = iota
	sourceThumbnailScale
	// sourceOriginal downloads the uploaded file itself.
	sourceOriginal
)

// mediaRequest is one fetch through the shared pipeline: L1 memory, then the
// disk cache, then the homeserver.
type mediaRequest struct {
	mxc     id.ContentURIString
	encFile *event.EncryptedFileInfo
	// memKey names the result in L1, the in-flight table and the negative cache.
	memKey  string
	diskKey string
	source  mediaSource
	// maxEdge bounds the decoded bitmap and the thumbnail asked for; 0 keeps
	// the full size.
	maxEdge int
	// maxAnimated keeps an animated image of at most this many bytes as
	// bytes for native playback; 0 shows every animation still.
	maxAnimated int64
	// pixels decodes a still picture to RGBA, for a use that needs its
	// pixels rather than showing it as an image.
	pixels bool
	// keep stores the result in L1.
	keep bool
	// small sends the download through the short-timeout avatar client.
	small    bool
	maxBytes int64
	// maxDiskBytes skips the disk cache for larger files; 0 stores any size.
	maxDiskBytes int64
	timeout      time.Duration
}

func avatarRequest(mxc id.ContentURIString, size int) mediaRequest {
	if size <= 0 {
		size = 96
	}
	key := avatarCacheKey(mxc, size)
	return mediaRequest{
		mxc: mxc, memKey: key, diskKey: key, source: sourceThumbnailCrop, maxEdge: size,
		keep: true, small: true, maxBytes: maxAvatarDownloadBytes, timeout: 20 * time.Second,
	}
}

// InlineImageMaxEdge bounds timeline pictures, which uploads prefill.
const InlineImageMaxEdge = 720

func imageRequest(mxc id.ContentURIString, encFile *event.EncryptedFileInfo, maxEdge int, keep bool) mediaRequest {
	if maxEdge <= 0 {
		maxEdge = 720
	}
	source := sourceThumbnailScale
	if encFile != nil {
		// The homeserver cannot thumbnail ciphertext.
		source = sourceOriginal
	}
	return mediaRequest{
		mxc: mxc, encFile: encFile, memKey: imageMemKey(mxc, maxEdge), diskKey: imageDiskKey(mxc, encFile != nil, maxEdge),
		source: source, maxEdge: maxEdge, keep: keep, maxBytes: MaxImageDownloadBytes, timeout: 30 * time.Second,
	}
}

// uploadRequest fetches the uploaded file itself, since thumbnails drop
// animation and vector shapes.
func uploadRequest(mxc id.ContentURIString, encFile *event.EncryptedFileInfo, maxEdge int) mediaRequest {
	if maxEdge <= 0 {
		maxEdge = 720
	}
	return mediaRequest{
		mxc: mxc, encFile: encFile, memKey: mediaMemKey(mxc, maxEdge), diskKey: mediaOrigDiskKey(mxc, encFile != nil),
		source: sourceOriginal, maxEdge: maxEdge, maxAnimated: maxAnimatedImageBytes, keep: true, maxBytes: MaxImageDownloadBytes, timeout: 30 * time.Second,
	}
}

// maxOriginalEdge bounds an original picture's bitmap, as Telegram's
// viewer bounds what it shows (kMaxDisplayImageSize): one 4096 pixels a side
// takes 64 MB, a 48 MP photo at full size 192 MB.
const maxOriginalEdge = 4096

func originalRequest(mxc id.ContentURIString, encFile *event.EncryptedFileInfo) mediaRequest {
	return mediaRequest{
		mxc: mxc, encFile: encFile, memKey: "img:orig:" + string(mxc), diskKey: mediaOrigDiskKey(mxc, encFile != nil),
		source: sourceOriginal, maxEdge: maxOriginalEdge, maxAnimated: maxViewerAnimatedBytes, maxBytes: maxAttachmentDownloadBytes, maxDiskBytes: maxAttachmentCacheBytes, timeout: 45 * time.Second,
	}
}

// peek returns the L1 entry under key without I/O and promotes it.
func (m *Manager) peek(key string) *Image {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.memGetLocked(key)
}

// Use is what a picture is shown as. It decides where the picture is
// fetched from and whether it stays in memory.
type Use uint8

const (
	// Inline is a picture in the timeline, a tile or a pack icon,
	// bounded by Size and kept in memory. Animated formats play.
	Inline Use = iota
	// Avatar is a square avatar cropped to Size pixels.
	Avatar
	// Emoji is a custom emoji or sticker: the original upload, which
	// plays when animated whatever its MIME type says.
	Emoji
	// Preview is a large picture shown one at a time, bounded by Size
	// and not kept in memory, so it does not evict the timeline's pictures.
	Preview
	// Original is the upload itself, at most 4096 pixels a side, not
	// kept in memory. An animation also keeps its bytes, to play.
	Original
)

// Ref names a picture and how it is shown.
type Ref struct {
	MXC  id.ContentURIString
	File *event.EncryptedFileInfo
	// MIME is the event's info.mimetype, when known.
	MIME string
	// Animated is the event's info.is_animated, when set.
	Animated *bool
	Use      Use
	// Size bounds the picture's longer side in pixels.
	Size int
	// ThumbMXC and ThumbFile name the thumbnail an encrypted picture's
	// event carries, which Inline shows instead of downloading and
	// decrypting the whole upload: the homeserver cannot thumbnail
	// ciphertext.
	ThumbMXC  id.ContentURIString
	ThumbFile *event.EncryptedFileInfo
	ThumbMIME string
}

// MessageMediaRef names the picture an image, sticker or video message
// shows: a video shows its thumbnail, and its MXC is empty when it has none.
func MessageMediaRef(m *state.Message, size int) Ref {
	if m.IsVideo() {
		return Ref{MXC: m.MediaThumbMXC, File: m.MediaThumbFile, MIME: m.MediaThumbMime, Use: Inline, Size: size}
	}
	use := Inline
	if m.IsSticker {
		use = Emoji
	}
	return Ref{
		MXC: m.MediaMXC, File: m.MediaFile, MIME: m.MediaMime, Animated: m.MediaAnimated, Use: use, Size: size,
		ThumbMXC: m.MediaThumbMXC, ThumbFile: m.MediaThumbFile, ThumbMIME: m.MediaThumbMime,
	}
}

// DecodedMIME returns the media type of the picture ref's request decodes,
// or "" when the homeserver makes it as a thumbnail, whose type only its
// response tells.
func (ref Ref) DecodedMIME() string {
	req := ref.request()
	switch {
	case req.source != sourceOriginal:
		return ""
	case ref.ThumbMXC != "" && req.mxc == ref.ThumbMXC:
		return ref.ThumbMIME
	}
	return ref.MIME
}

func (ref Ref) request() mediaRequest {
	switch ref.Use {
	case Avatar:
		return avatarRequest(ref.MXC, ref.Size)
	case Emoji:
		return uploadRequest(ref.MXC, ref.File, ref.Size)
	case Preview:
		if mediacodec.IsVectorMIME(ref.MIME) {
			return originalRequest(ref.MXC, ref.File)
		}
		req := imageRequest(ref.MXC, ref.File, ref.Size, false)
		req.pixels = true
		return req
	case Original:
		req := originalRequest(ref.MXC, ref.File)
		req.pixels = true
		return req
	}
	animated := mediacodec.IsAnimatableMIME(ref.MIME)
	if ref.Animated != nil {
		// is_animated beats the MIME guess: a static GIF or WebP gets a
		// thumbnail, an APNG sent as image/png still plays. decodeMedia
		// re-checks the bytes, so a wrong true only costs the full download.
		animated = *ref.Animated
	}
	if animated || mediacodec.IsVectorMIME(ref.MIME) {
		return uploadRequest(ref.MXC, ref.File, ref.Size)
	}
	if ref.File != nil && ref.ThumbMXC != "" {
		return imageRequest(ref.ThumbMXC, ref.ThumbFile, ref.Size, true)
	}
	return imageRequest(ref.MXC, ref.File, ref.Size, true)
}

// fallbackRequest returns the full encrypted image request when an inline
// encrypted image tried its thumbnail first and the thumbnail failed.
func (ref Ref) fallbackRequest() (mediaRequest, bool) {
	if ref.Use == Inline && ref.File != nil && ref.ThumbMXC != "" && ref.MXC != "" && ref.MXC != ref.ThumbMXC {
		return imageRequest(ref.MXC, ref.File, ref.Size, true), true
	}
	return mediaRequest{}, false
}
