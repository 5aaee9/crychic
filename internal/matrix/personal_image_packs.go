// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"crychic/internal/matrix/media"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/matrix/mxerr"
	"crychic/internal/mediacodec"
	"crychic/internal/state"
)

const personalImagePackID = "user"

func (s *Service) PersonalImages(ctx context.Context) []state.CustomEmoji {
	if s == nil || s.client == nil || s.client.DB == nil || s.client.Account == nil {
		return nil
	}
	raw := s.cachedImagePackAccountData(ctx, accountDataUserEmotes, accountDataLegacyPack)
	if p := ParseImagePackForUsage(raw, personalImagePackID, "", ""); p != nil {
		return p.Emojis
	}
	return nil
}

func (s *Service) SavePersonalImage(ctx context.Context, code string, mxc id.ContentURIString, usages []string, info map[string]any, body string) error {
	entry, err := newImagePackEntry(code, mxc, usages, info)
	if err != nil {
		return err
	}
	if body != "" {
		entry["body"] = body
	}
	return s.changePersonalImages(ctx, func(images map[string]any) (bool, error) {
		if _, exists := images[code]; exists {
			return false, ErrImagePackShortcodeTaken
		}
		images[code] = entry
		return true, nil
	})
}

// SavePersonalImageFile validates, uploads unencrypted, and stores a local image
// in the user's personal image pack.
func (s *Service) SavePersonalImageFile(ctx context.Context, code, filePath, filename, mimeHint string, usages []string, body string) error {
	if s == nil || s.client == nil || s.client.Client == nil || s.client.Account == nil || s.media == nil {
		return mxerr.ErrClientUnavailable
	}
	if !validImagePackShortcode(code) {
		return ErrImagePackShortcodeInvalid
	}
	if filePath == "" {
		return ErrImagePackNotImage
	}
	f, err := os.Open(filePath)
	if err != nil {
		return err
	}
	st, statErr := f.Stat()
	if statErr != nil {
		_ = f.Close()
		return statErr
	}
	if !st.Mode().IsRegular() || st.Size() <= 0 {
		_ = f.Close()
		return ErrImagePackNotImage
	}
	limit := min(s.media.UploadLimit(), media.MaxImageDownloadBytes)
	if st.Size() > limit {
		_ = f.Close()
		return &media.UploadTooLargeError{Size: st.Size(), Limit: limit}
	}
	var sniff [mediacodec.SniffBytes]byte
	n, _ := f.ReadAt(sniff[:], 0)
	_ = f.Close()
	if !strings.HasPrefix(mediacodec.SniffMIME(sniff[:n]), "image/") {
		return ErrImagePackNotImage
	}
	s.personalImagePackMu.Lock()
	_, _, existing, err := s.loadPersonalImages(ctx)
	s.personalImagePackMu.Unlock()
	if err != nil {
		return err
	}
	if _, exists := existing[code]; exists {
		return ErrImagePackShortcodeTaken
	}
	if filename == "" {
		filename = filepath.Base(filePath)
	}
	uploaded, err := s.media.UploadMedia(ctx, filePath, filename, mimeHint, false, nil)
	if err != nil {
		return err
	}
	var info map[string]any
	if uploaded.Content != nil && uploaded.Content.Info != nil {
		fi := uploaded.Content.Info
		info = make(map[string]any)
		if fi.MimeType != "" {
			info["mimetype"] = fi.MimeType
		}
		if fi.Width > 0 {
			info["w"] = fi.Width
		}
		if fi.Height > 0 {
			info["h"] = fi.Height
		}
		if fi.Size > 0 {
			info["size"] = fi.Size
		}
		if fi.IsAnimated {
			info["is_animated"] = true
		}
	}
	return s.SavePersonalImage(ctx, code, uploaded.MXC, usages, info, body)
}

func (s *Service) RemovePersonalImage(ctx context.Context, code string) error {
	return s.changePersonalImages(ctx, func(images map[string]any) (bool, error) {
		if _, exists := images[code]; !exists {
			return false, nil
		}
		delete(images, code)
		return true, nil
	})
}

// loadPersonalImages reads the user's own image pack, from the legacy type
// when the current one is not set yet, and returns the type to write it to.
func (s *Service) loadPersonalImages(ctx context.Context) (event.Type, map[string]any, map[string]any, error) {
	var raw jsontext.Value
	typ := accountDataUserEmotes
	for _, form := range []event.Type{accountDataUserEmotes, accountDataLegacyPack} {
		err := s.client.Client.GetAccountData(ctx, form.Type, &raw)
		if errors.Is(err, mautrix.MNotFound) {
			raw = nil
			continue
		}
		if err != nil {
			return typ, nil, nil, err
		}
		break
	}
	doc := make(map[string]any)
	if len(raw) > 0 {
		var err error
		doc, err = decodeImagePackDocument(raw)
		if err != nil {
			return typ, nil, nil, err
		}
	}
	images := make(map[string]any)
	if value, exists := doc["images"]; exists {
		var ok bool
		images, ok = value.(map[string]any)
		if !ok {
			return typ, nil, nil, ErrImagePackInvalid
		}
	}
	return typ, doc, images, nil
}

func (s *Service) changePersonalImages(ctx context.Context, change func(map[string]any) (bool, error)) error {
	if s == nil || s.client == nil || s.client.Client == nil || s.client.Account == nil {
		return mxerr.ErrClientUnavailable
	}
	s.personalImagePackMu.Lock()
	defer s.personalImagePackMu.Unlock()
	typ, doc, images, err := s.loadPersonalImages(ctx)
	if err != nil {
		return err
	}
	changed, err := change(images)
	if err != nil || !changed {
		return err
	}
	doc["images"] = images
	return s.client.Client.SetAccountData(ctx, typ.Type, doc)
}
