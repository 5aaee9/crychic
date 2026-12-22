// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"slices"
	"strings"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/matrix/mxerr"
	"crychic/internal/msc"
)

// Room and space banners follow MSC4221: a state event whose content names an
// MXC URI.
func roomBannerType(typ string) event.Type {
	return event.Type{Type: typ, Class: event.StateEventType}
}

type roomBannerContent struct {
	URL  id.ContentURIString `json:"url,omitempty"`
	Info *event.FileInfo     `json:"info,omitempty"`
}

// roomBannerFromContent returns the banner MXC URI in a banner event's
// content, or "" when it is cleared or not an MXC URI.
func roomBannerFromContent(raw jsontext.Value) id.ContentURIString {
	var c roomBannerContent
	if json.Unmarshal(raw, &c) != nil {
		return ""
	}
	if parsed, err := id.ParseContentURI(strings.TrimSpace(string(c.URL))); err == nil && parsed.IsValid() {
		return c.URL
	}
	return ""
}

// SetRoomBanner uploads an image file and sets it as roomID's banner.
func (s *Service) SetRoomBanner(ctx context.Context, roomID id.RoomID, filePath, filename, mimeHint string) (id.ContentURIString, error) {
	if s == nil || s.client == nil || s.client.Client == nil || s.media == nil || roomID == "" {
		return "", mxerr.ErrClientUnavailable
	}
	uploaded, err := s.media.UploadMedia(ctx, filePath, filename, mimeHint, false, nil)
	if err != nil {
		return "", fmt.Errorf("upload banner: %w", err)
	}
	content := roomBannerContent{URL: uploaded.MXC}
	if uploaded.Content != nil && uploaded.Content.Info != nil && uploaded.Content.Info.MimeType != "" {
		content.Info = &event.FileInfo{MimeType: uploaded.Content.Info.MimeType}
	}
	for _, typ := range msc.RoomBanner.Writes() {
		if _, err := s.client.Client.SendStateEvent(ctx, roomID, roomBannerType(typ), "", &content); err != nil {
			return "", err
		}
	}
	return uploaded.MXC, nil
}

// ClearRoomBanner removes roomID's banner under both event types it may be
// set with.
func (s *Service) ClearRoomBanner(ctx context.Context, roomID id.RoomID) error {
	if s == nil || s.client == nil || s.client.Client == nil || roomID == "" {
		return mxerr.ErrClientUnavailable
	}
	written := msc.RoomBanner.Writes()
	for _, typ := range written {
		if _, err := s.client.Client.SendStateEvent(ctx, roomID, roomBannerType(typ), "", &struct{}{}); err != nil {
			return err
		}
	}
	if s.client.DB == nil {
		return nil
	}
	// Other types are only ever set by other clients; clear those that are.
	for _, typ := range msc.RoomBanner.Reads() {
		if slices.Contains(written, typ) {
			continue
		}
		if evt, err := s.client.DB.CurrentState.Get(ctx, roomID, roomBannerType(typ), ""); err == nil && evt != nil && roomBannerFromContent(evt.Content) != "" {
			if _, err := s.client.Client.SendStateEvent(ctx, roomID, roomBannerType(typ), "", &struct{}{}); err != nil {
				return err
			}
		}
	}
	return nil
}
