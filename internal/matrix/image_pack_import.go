// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"

	"crychic/internal/matrix/media"

	"golang.org/x/sync/errgroup"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/id"

	"crychic/internal/matrix/mxerr"
	"crychic/internal/mediacodec"
	"crychic/internal/state"
)

const (
	maxImagePackManifestBytes = 256 << 10
	// MaxImagePackArchiveBytes includes the ZIP directory and manifest.
	MaxImagePackArchiveBytes = imagePackMediaLimit + (2 << 20)
	// Reserve space in the 64 KiB event limit for server-generated fields.
	maxImagePackContentBytes = 60 << 10
)

type ImagePackImportTarget struct {
	RoomID id.RoomID
	// A nil key creates a pack; an empty but present key replaces the default slot.
	ReplaceKey *string
}

type ImagePackImportPreview struct {
	Name, PreviousName       string
	Encrypted, Replace       bool
	Added, Replaced, Removed []string
	Before, After            map[string]ImagePackPreviewImage
}

// ImagePackPreviewImage identifies an original MXC or a validated ZIP member.
type ImagePackPreviewImage struct {
	MXC  id.ContentURIString
	Data []byte
	MIME string
}

type ImagePackImport struct {
	roomID   id.RoomID
	stateKey string
	manifest jsontext.Value
	media    map[string]packImportMedia
	fields   []packMediaField
	preview  ImagePackImportPreview
}

type ImagePackImportResult struct {
	RoomID   id.RoomID
	StateKey string
	EventID  id.EventID
}

type ImagePackUploadProgress struct {
	Sent, Total int64
	Publishing  bool
}

func (p *ImagePackImport) Preview() ImagePackImportPreview { return p.preview }

func (s *Service) CanImportImagePack(ctx context.Context, roomID id.RoomID) bool {
	if s == nil || s.client == nil || s.client.Client == nil || s.store == nil || roomID == "" {
		return false
	}
	var joined bool
	s.store.WithRLock(func(st *state.Store) { joined = st.Rooms[roomID] != nil })
	if !joined {
		return false
	}
	self := s.selfUserID()
	pl := s.roomState.PowerLevels(ctx, roomID)
	return self != "" && pl != nil && pl.GetUserLevel(self) >= pl.GetEventLevel(stateImagePack)
}

func (s *Service) fetchRoomImagePack(ctx context.Context, roomID id.RoomID, key string) (map[string]any, error) {
	var raw jsontext.Value
	err := s.client.Client.StateEvent(ctx, roomID, stateImagePack, key, &raw)
	if errors.Is(err, mautrix.MNotFound) {
		err = s.client.Client.StateEvent(ctx, roomID, stateRoomEmotes, key, &raw)
	}
	if errors.Is(err, mautrix.MNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return decodeImagePackDocument(raw)
}

func (s *Service) PrepareImagePackImport(ctx context.Context, filename string, target ImagePackImportTarget) (*ImagePackImport, error) {
	if !s.CanImportImagePack(ctx, target.RoomID) {
		return nil, mautrix.MForbidden
	}
	staged, doc, err := readImagePackZIP(ctx, filename)
	if err != nil {
		return nil, err
	}
	staged.roomID = target.RoomID
	preview := ImagePackImportPreview{
		Replace:   target.ReplaceKey != nil,
		Encrypted: s.IsRoomEncrypted(ctx, target.RoomID),
	}
	var oldImages map[string]any
	if target.ReplaceKey != nil {
		staged.stateKey = *target.ReplaceKey
		current, err := s.fetchRoomImagePack(ctx, target.RoomID, staged.stateKey)
		if err != nil {
			return nil, err
		}
		oldImages, _ = current["images"].(map[string]any)
		if len(oldImages) == 0 {
			return nil, ErrImagePackMissing
		}
		preview.PreviousName = imagePackDisplayName(current)
	} else {
		staged.stateKey = rand.Text()
	}
	staged.preview = diffImagePack(preview, doc, oldImages)
	staged.preview.After = make(map[string]ImagePackPreviewImage)
	for _, field := range staged.fields {
		if field.key == "url" {
			media := staged.media[field.name]
			staged.preview.After[field.shortcode] = ImagePackPreviewImage{Data: media.data, MIME: media.mime}
		}
	}
	return staged, nil
}

func diffImagePack(preview ImagePackImportPreview, doc, oldImages map[string]any) ImagePackImportPreview {
	preview.Name = imagePackDisplayName(doc)
	incoming, _ := doc["images"].(map[string]any)
	for _, code := range slices.Sorted(maps.Keys(incoming)) {
		if _, exists := oldImages[code]; exists {
			preview.Replaced = append(preview.Replaced, code)
		} else {
			preview.Added = append(preview.Added, code)
		}
	}
	for _, code := range slices.Sorted(maps.Keys(oldImages)) {
		if _, exists := incoming[code]; !exists {
			preview.Removed = append(preview.Removed, code)
		}
	}
	preview.Before = make(map[string]ImagePackPreviewImage)
	for code, raw := range oldImages {
		entry, _ := raw.(map[string]any)
		value, _ := entry["url"].(string)
		uri := id.ContentURIString(value)
		if validPackMXC(uri) {
			preview.Before[code] = ImagePackPreviewImage{MXC: uri}
		}
	}
	return preview
}

// ImportImagePack publishes a single state event after all uploads complete.
func (s *Service) ImportImagePack(ctx context.Context, staged *ImagePackImport) (ImagePackImportResult, error) {
	return s.ImportImagePackWithProgress(ctx, staged, nil)
}

func (s *Service) ImportImagePackWithProgress(ctx context.Context, staged *ImagePackImport, report func(ImagePackUploadProgress)) (ImagePackImportResult, error) {
	if staged == nil {
		return ImagePackImportResult{}, ErrImagePackInvalid
	}
	if !s.CanImportImagePack(ctx, staged.roomID) {
		return ImagePackImportResult{}, mautrix.MForbidden
	}
	content, err := s.uploadImagePack(ctx, staged, report)
	if err != nil {
		return ImagePackImportResult{}, err
	}
	if report != nil {
		report(ImagePackUploadProgress{Publishing: true})
	}
	resp, err := s.client.Client.SendStateEvent(ctx, staged.roomID, stateImagePack, staged.stateKey, content)
	if err != nil {
		return ImagePackImportResult{}, err
	}
	return ImagePackImportResult{RoomID: staged.roomID, StateKey: staged.stateKey, EventID: resp.EventID}, nil
}

func (s *Service) uploadImagePack(ctx context.Context, staged *ImagePackImport, report func(ImagePackUploadProgress)) (jsontext.Value, error) {
	if s.media == nil {
		return nil, mxerr.ErrClientUnavailable
	}
	limit := s.media.UploadLimit()
	var sent, total int64
	for _, asset := range staged.media {
		if size := int64(len(asset.data)); size > limit {
			return nil, &media.UploadTooLargeError{Size: size, Limit: limit}
		}
		total += int64(len(asset.data))
	}
	if report != nil {
		report(ImagePackUploadProgress{Total: total})
	}
	// Upload imagePackTransferConcurrency images at a time, so a pack of
	// many small images is not one round trip after another; sent sums
	// each image's own progress.
	names := slices.Sorted(maps.Keys(staged.media))
	var mu sync.Mutex
	perImage := make([]int64, len(names))
	setSent := func(idx int, n int64) {
		mu.Lock()
		defer mu.Unlock()
		sent += n - perImage[idx]
		perImage[idx] = n
		if report != nil {
			report(ImagePackUploadProgress{Sent: sent, Total: total})
		}
	}
	uploaded := make(map[string]string, len(names))
	group, groupCtx := errgroup.WithContext(ctx)
	group.SetLimit(imagePackTransferConcurrency)
	for idx, name := range names {
		asset := staged.media[name]
		group.Go(func() error {
			if err := groupCtx.Err(); err != nil {
				return err
			}
			var progress func(int64, int64)
			if report != nil {
				progress = func(n, _ int64) { setSent(idx, n) }
			}
			uri, _, err := s.media.UploadBytesWithProgress(groupCtx, asset.data, asset.mime, false, progress)
			if err != nil {
				return err
			}
			if !validPackMXC(uri) {
				return ErrImagePackInvalid
			}
			// Keep the image as the local copy of its MXC, so the picker
			// shows the pack without downloading it back.
			s.media.KeepSentFile(groupCtx, media.FileKey(uri, nil), media.FileRef{MIME: asset.mime}.FileExt(), int64(len(asset.data)), bytes.NewReader(asset.data))
			setSent(idx, int64(len(asset.data)))
			mu.Lock()
			uploaded[name] = string(uri)
			mu.Unlock()
			return nil
		})
	}
	if err := group.Wait(); err != nil {
		return nil, err
	}
	return staged.publishContent(uploaded)
}

func imagePackDisplayName(doc map[string]any) string {
	pack, _ := doc["pack"].(map[string]any)
	name, _ := pack["display_name"].(string)
	return strings.TrimSpace(name)
}

type packImportMedia struct {
	data []byte
	mime string
}

type packMediaField struct{ shortcode, key, name string }

func validArchiveMediaPath(name string) bool {
	return strings.HasPrefix(name, "media/") && fs.ValidPath(name) && !strings.ContainsAny(name, "\\:")
}

func readImagePackZIP(ctx context.Context, filename string) (*ImagePackImport, map[string]any, error) {
	file, err := os.Open(filename)
	if err != nil {
		return nil, nil, err
	}
	defer file.Close()
	st, err := file.Stat()
	if err != nil {
		return nil, nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, nil, ErrImagePackInvalid
	}
	if st.Size() > MaxImagePackArchiveBytes {
		return nil, nil, ErrImagePackTooLarge
	}
	reader, err := zip.NewReader(file, st.Size())
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %v", ErrImagePackInvalid, err)
	}
	entries := make(map[string]*zip.File, len(reader.File))
	for _, entry := range reader.File {
		name := strings.TrimSuffix(entry.Name, "/")
		if name == "." || !fs.ValidPath(name) || strings.ContainsAny(name, "\\:") || entries[name] != nil {
			return nil, nil, ErrImagePackInvalid
		}
		entries[name] = entry
	}
	readEntry := func(name string, limit int64) ([]byte, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		entry := entries[name]
		if entry == nil || !entry.Mode().IsRegular() {
			return nil, fmt.Errorf("%w: %s", ErrImagePackInvalid, name)
		}
		r, err := entry.Open()
		if err != nil {
			return nil, err
		}
		defer r.Close()
		data, err := io.ReadAll(io.LimitReader(r, limit+1))
		if err != nil {
			return nil, err
		}
		if int64(len(data)) > limit {
			return nil, ErrImagePackTooLarge
		}
		return data, nil
	}
	raw, err := readEntry(imagePackManifestPath, maxImagePackManifestBytes)
	if err != nil {
		return nil, nil, err
	}
	doc, err := decodeImagePackDocument(raw)
	if err != nil {
		return nil, nil, err
	}
	images, ok := doc["images"].(map[string]any)
	if !ok || len(images) == 0 {
		return nil, nil, ErrImagePackInvalid
	}
	if len(images) > imagePackFileLimit {
		return nil, nil, ErrImagePackTooLarge
	}
	staged := &ImagePackImport{manifest: raw, media: make(map[string]packImportMedia)}
	addField := func(code, key string, ob map[string]any, required bool) error {
		val, exists := ob[key]
		if !exists {
			if required {
				return ErrImagePackInvalid
			}
			return nil
		}
		name, ok := val.(string)
		if !ok || !validArchiveMediaPath(name) {
			return ErrImagePackInvalid
		}
		staged.fields = append(staged.fields, packMediaField{code, key, name})
		return nil
	}
	if rawPack, exists := doc["pack"]; exists {
		pack, ok := rawPack.(map[string]any)
		if !ok {
			return nil, nil, ErrImagePackInvalid
		}
		if err := addField("", "avatar_url", pack, false); err != nil {
			return nil, nil, err
		}
	}
	for _, code := range slices.Sorted(maps.Keys(images)) {
		if !ValidImagePackShortcode(code) {
			return nil, nil, &InvalidShortcodeError{Shortcode: code}
		}
		img, ok := images[code].(map[string]any)
		if !ok {
			return nil, nil, ErrImagePackInvalid
		}
		if err := addField(code, "url", img, true); err != nil {
			return nil, nil, err
		}
		if info, ok := img["info"].(map[string]any); ok {
			if _, hasEnc := info["thumbnail_file"]; hasEnc {
				return nil, nil, ErrImagePackInvalid
			}
			if err := addField(code, "thumbnail_url", info, false); err != nil {
				return nil, nil, err
			}
		}
	}
	var mediaBytes int64
	for _, field := range staged.fields {
		if _, ok := staged.media[field.name]; ok {
			continue
		}
		if len(staged.media) == imagePackFileLimit {
			return nil, nil, ErrImagePackTooLarge
		}
		blob, err := readEntry(field.name, media.MaxImageDownloadBytes)
		if err != nil {
			return nil, nil, err
		}
		mediaBytes += int64(len(blob))
		if mediaBytes > imagePackMediaLimit {
			return nil, nil, ErrImagePackTooLarge
		}
		contentType := mediacodec.SniffMIME(blob)
		if !strings.HasPrefix(contentType, "image/") {
			return nil, nil, fmt.Errorf("%w: %s", ErrImagePackInvalid, field.name)
		}
		staged.media[field.name] = packImportMedia{blob, contentType}
	}
	return staged, doc, nil
}

func decodeImagePackDocument(raw []byte) (map[string]any, error) {
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc, json.WithUnmarshalers(json.UnmarshalFromFunc(func(dec *jsontext.Decoder, value *any) error {
		if dec.PeekKind() != '0' {
			return errors.ErrUnsupported
		}
		raw, err := dec.ReadValue()
		if err != nil {
			return err
		}
		*value = raw.Clone()
		return nil
	}))); err != nil || doc == nil {
		return nil, ErrImagePackInvalid
	}
	return doc, nil
}

func (p *ImagePackImport) publishContent(media map[string]string) (jsontext.Value, error) {
	doc, err := decodeImagePackDocument(p.manifest)
	if err != nil {
		return nil, err
	}
	delete(doc, "$schema")
	images, ok := doc["images"].(map[string]any)
	if !ok {
		return nil, ErrImagePackInvalid
	}
	for _, field := range p.fields {
		var object map[string]any
		switch field.key {
		case "avatar_url":
			object, ok = doc["pack"].(map[string]any)
		case "thumbnail_url":
			img, imgOK := images[field.shortcode].(map[string]any)
			if !imgOK {
				return nil, ErrImagePackInvalid
			}
			object, ok = img["info"].(map[string]any)
		default:
			object, ok = images[field.shortcode].(map[string]any)
		}
		if !ok {
			return nil, ErrImagePackInvalid
		}
		object[field.key] = media[field.name]
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		return nil, err
	}
	if len(raw) > maxImagePackContentBytes {
		return nil, ErrImagePackTooLarge
	}
	return raw, nil
}
