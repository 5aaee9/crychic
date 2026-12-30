// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"

	"crychic/internal/matrix/media"

	"github.com/nsgo-dev/nsgo/base/richeditor"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/matrix/mxerr"
)

// Gallery is a single message. Item order is the order of selection, not
// the order in which the uploads finished.
type Gallery struct {
	Items      []*media.UploadedMedia
	Caption    string
	CaptionDoc *richeditor.Node
	Formatted  bool
	Relation   Relation
	Previews   []*event.BeeperLinkPreview
}

func (s *Service) SendGallery(ctx context.Context, roomID id.RoomID, gallery Gallery) error {
	if s.client == nil || s.client.Account == nil {
		return mxerr.ErrClientUnavailable
	}
	if roomID == "" {
		return mxerr.ErrNoRoomSelected
	}
	content, err := s.galleryContent(ctx, roomID, gallery, s.client.Account.UserID)
	if err != nil {
		return err
	}
	return s.sendEventWithEcho(ctx, roomID, event.EventMessage, content)
}

func (s *Service) galleryContent(ctx context.Context, roomID id.RoomID, gallery Gallery, self id.UserID) (jsontext.Value, error) {
	if len(gallery.Items) < 2 {
		return nil, ErrInvalidGallery
	}
	items := make([]*event.Content, 0, len(gallery.Items))
	for _, upload := range gallery.Items {
		if upload == nil || upload.Content == nil || !galleryItemType(upload.Content.MsgType) {
			return nil, ErrInvalidGallery
		}
		item := *upload.Content
		uri := item.URL
		if item.File != nil {
			uri = item.File.URL
		}
		if !uri.ParseOrIgnore().IsValid() {
			return nil, ErrInvalidGallery
		}
		item.UnstableGalleryItemType, item.MsgType = item.MsgType, ""
		// Merge each upload separately: flattening Extra at the gallery level
		// would lose explicit is_animated:false and other per-item fields.
		items = append(items, &event.Content{Parsed: &item, Raw: upload.Extra})
	}
	base, relatesTo, mentions := s.buildRichMessage(ctx, roomID, gallery.CaptionDoc, gallery.Caption, gallery.Relation, gallery.Formatted)
	if base == nil {
		base = &event.MessageEventContent{}
		relatesTo, mentions = s.relatesTo(roomID, gallery.Relation)
	}
	base.MsgType = event.MsgUnstableGallery
	content := composeMessageContent(base, relatesTo, mentions, gallery.Previews, self)
	raw, err := json.Marshal(&event.Content{Parsed: content, Raw: map[string]any{"itemtypes": items}})
	if err != nil {
		return nil, err
	}
	if !eventFits(s.IsRoomEncrypted(ctx, roomID), roomID, event.EventMessage, len(raw)) {
		return nil, ErrGalleryTooLarge
	}
	return raw, nil
}
