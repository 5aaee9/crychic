// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"mime"
	"os"
	"slices"
	"sync"

	"crychic/internal/matrix/media"

	"golang.org/x/sync/errgroup"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/matrix/mxerr"
	"crychic/internal/mediacodec"
)

const (
	imagePackManifestPath = "pack.json"
	imagePackMediaLimit   = 64 << 20
	imagePackFileLimit    = 1024
	// imagePackTransferConcurrency bounds how many images of one pack
	// upload or download at once: enough to hide round trips, few enough
	// to stay clear of homeserver rate limits.
	imagePackTransferConcurrency = 4
)

var (
	ErrImagePackMissing  = errors.New("image pack is missing")
	ErrImagePackInvalid  = errors.New("invalid image pack")
	ErrImagePackTooLarge = errors.New("image pack is too large")
)

func (s *Service) exportRoomImagePack(ctx context.Context, roomID id.RoomID, stateKey string, progress func(int64, int64)) ([]byte, error) {
	if s == nil || s.client == nil || s.client.Client == nil || s.media == nil || roomID == "" {
		return nil, mxerr.ErrClientUnavailable
	}
	var raw jsontext.Value
	err := s.client.Client.StateEvent(ctx, roomID, stateImagePack, stateKey, &raw)
	if errors.Is(err, mautrix.MNotFound) {
		err = s.client.Client.StateEvent(ctx, roomID, stateRoomEmotes, stateKey, &raw)
	}
	if errors.Is(err, mautrix.MNotFound) {
		return nil, ErrImagePackMissing
	}
	if err != nil {
		return nil, err
	}
	return exportImagePackZIPWithProgress(ctx, raw, s.media.FetchOriginalBytes, progress)
}

// DownloadRoomImagePack saves a self-contained ZIP alongside other downloads.
func (s *Service) DownloadRoomImagePack(ctx context.Context, roomID id.RoomID, key, filename, dir string, progress func(int64, int64)) (string, error) {
	data, err := s.exportRoomImagePack(ctx, roomID, key, progress)
	if err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	target, err := media.AttachmentTarget(dir, filename)
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(target, data, 0o600); err != nil {
		return "", err
	}
	return target, nil
}

type imagePackMediaSource struct {
	uri  id.ContentURIString
	file *event.EncryptedFileInfo
}

func exportImagePackZIP(ctx context.Context, raw jsontext.Value, fetch func(context.Context, id.ContentURIString, *event.EncryptedFileInfo) ([]byte, string, error)) ([]byte, error) {
	return exportImagePackZIPWithProgress(ctx, raw, fetch, nil)
}

func exportImagePackZIPWithProgress(ctx context.Context, raw jsontext.Value, fetch func(context.Context, id.ContentURIString, *event.EncryptedFileInfo) ([]byte, string, error), progress func(int64, int64)) ([]byte, error) {
	manifest, err := decodeImagePackDocument(raw)
	if err != nil {
		return nil, err
	}
	images, ok := manifest["images"].(map[string]any)
	if !ok {
		return nil, ErrImagePackInvalid
	}
	if len(images) == 0 {
		return nil, ErrImagePackMissing
	}
	if len(images) > imagePackFileLimit {
		return nil, ErrImagePackTooLarge
	}

	// Validate structure and collect media references before downloading anything.
	paths := make(map[id.ContentURIString]string)
	var sources []imagePackMediaSource
	assignPath := func(uri id.ContentURIString, file *event.EncryptedFileInfo) (string, error) {
		if !validPackMXC(uri) {
			return "", ErrImagePackInvalid
		}
		if name, exists := paths[uri]; exists {
			return name, nil
		}
		if len(sources) == imagePackFileLimit {
			return "", ErrImagePackTooLarge
		}
		name := fmt.Sprintf("media/%04d", len(sources)+1)
		paths[uri] = name
		sources = append(sources, imagePackMediaSource{uri: uri, file: file})
		return name, nil
	}
	rewriteURL := func(object map[string]any, key string) error {
		value, exists := object[key]
		if !exists {
			return nil
		}
		uri, ok := value.(string)
		if !ok {
			return ErrImagePackInvalid
		}
		name, err := assignPath(id.ContentURIString(uri), nil)
		if err == nil {
			object[key] = name
		}
		return err
	}
	if rawPack, exists := manifest["pack"]; exists {
		pack, ok := rawPack.(map[string]any)
		if !ok {
			return nil, ErrImagePackInvalid
		}
		if err := rewriteURL(pack, "avatar_url"); err != nil {
			return nil, fmt.Errorf("avatar: %w", err)
		}
	}
	for _, shortcode := range slices.Sorted(maps.Keys(images)) {
		if !exportableImagePackShortcode(shortcode) {
			return nil, fmt.Errorf("%s: %w", shortcode, ErrImagePackInvalid)
		}
		img, ok := images[shortcode].(map[string]any)
		if !ok {
			return nil, ErrImagePackInvalid
		}
		if _, exists := img["url"]; !exists {
			return nil, fmt.Errorf("%s: %w", shortcode, ErrImagePackInvalid)
		}
		if err := rewriteURL(img, "url"); err != nil {
			return nil, fmt.Errorf("%s: %w", shortcode, err)
		}
		if info, ok := img["info"].(map[string]any); ok {
			if encrypted, exists := info["thumbnail_file"]; exists {
				encRaw, err := json.Marshal(encrypted)
				if err != nil {
					return nil, err
				}
				var file event.EncryptedFileInfo
				if err := json.Unmarshal(encRaw, &file); err != nil {
					return nil, fmt.Errorf("%s thumbnail: %w", shortcode, ErrImagePackInvalid)
				}
				name, err := assignPath(file.URL, &file)
				if err != nil {
					return nil, fmt.Errorf("%s thumbnail: %w", shortcode, err)
				}
				delete(info, "thumbnail_file")
				info["thumbnail_url"] = name
			} else if err := rewriteURL(info, "thumbnail_url"); err != nil {
				return nil, fmt.Errorf("%s thumbnail: %w", shortcode, err)
			}
		}
	}

	var archive bytes.Buffer
	writer := zip.NewWriter(&archive)
	writeEntry := func(name string, data []byte) error {
		entry, err := writer.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
		if err != nil {
			return err
		}
		_, err = entry.Write(data)
		return err
	}
	blobs, mimeTypes, err := fetchImagePackMedia(ctx, sources, fetch, progress)
	if err != nil {
		return nil, err
	}
	renamed := make(map[string]string, len(sources))
	for idx, source := range sources {
		name := paths[source.uri]
		finalName := name + imagePackMediaExtension(blobs[idx], mimeTypes[idx])
		renamed[name] = finalName
		if err := writeEntry(finalName, blobs[idx]); err != nil {
			return nil, err
		}
	}
	replacePath := func(object map[string]any, key string) {
		if name, ok := object[key].(string); ok {
			object[key] = renamed[name]
		}
	}
	if pack, ok := manifest["pack"].(map[string]any); ok {
		replacePath(pack, "avatar_url")
	}
	for _, value := range images {
		img, ok := value.(map[string]any)
		if !ok {
			continue
		}
		replacePath(img, "url")
		if info, ok := img["info"].(map[string]any); ok {
			replacePath(info, "thumbnail_url")
		}
	}
	doc, err := json.Marshal(manifest, jsontext.WithIndent("  "), json.Deterministic(true))
	if err != nil {
		return nil, err
	}
	if err := writeEntry(imagePackManifestPath, append(doc, '\n')); err != nil {
		return nil, err
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}
	return archive.Bytes(), nil
}

// fetchImagePackMedia downloads sources imagePackTransferConcurrency at a
// time, so a pack of many small images is not one round trip after
// another. It returns the images in the order of sources and reports
// progress as each finishes, out of one more step than there are sources
// for writing the archive.
func fetchImagePackMedia(ctx context.Context, sources []imagePackMediaSource, fetch func(context.Context, id.ContentURIString, *event.EncryptedFileInfo) ([]byte, string, error), progress func(int64, int64)) ([][]byte, []string, error) {
	images := make([][]byte, len(sources))
	mimeTypes := make([]string, len(sources))
	steps := int64(len(sources) + 1)
	if progress != nil {
		progress(0, steps)
	}
	var (
		mu    sync.Mutex
		total int64
		done  int64
	)
	group, groupCtx := errgroup.WithContext(ctx)
	group.SetLimit(imagePackTransferConcurrency)
	for idx, source := range sources {
		group.Go(func() error {
			if err := groupCtx.Err(); err != nil {
				return err
			}
			image, mimeType, err := fetch(groupCtx, source.uri, source.file)
			if err != nil {
				return fmt.Errorf("%s: %w", source.uri, err)
			}
			if len(image) > media.MaxImageDownloadBytes {
				return ErrImagePackTooLarge
			}
			if len(image) == 0 {
				return ErrImagePackInvalid
			}
			mu.Lock()
			defer mu.Unlock()
			if total += int64(len(image)); total > imagePackMediaLimit {
				return ErrImagePackTooLarge
			}
			images[idx], mimeTypes[idx] = image, mimeType
			done++
			if progress != nil {
				progress(done, steps)
			}
			return nil
		})
	}
	if err := group.Wait(); err != nil {
		return nil, nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	return images, mimeTypes, nil
}

func imagePackMediaExtension(data []byte, contentType string) string {
	switch mediacodec.SniffMIME(data) {
	case "image/png":
		return ".png"
	case "image/gif":
		return ".gif"
	case "image/jpeg":
		return ".jpg"
	case "image/webp":
		return ".webp"
	case "image/bmp":
		return ".bmp"
	case "image/svg+xml":
		return ".svg"
	case "image/avif":
		return ".avif"
	case "image/heic":
		return ".heic"
	case "image/heif":
		return ".heif"
	case "image/jxl":
		return ".jxl"
	}
	if t, _, err := mime.ParseMediaType(contentType); err == nil && t == "image/apng" {
		return ".apng"
	}
	return ""
}
