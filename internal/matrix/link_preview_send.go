// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"net/url"
	"strings"

	"github.com/nsgo-dev/nsgo/base/richeditor"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/matrix/media"
	"crychic/internal/matrix/mxlink"
	"crychic/internal/mediacodec"
	"crychic/internal/mxrich"
)

// LinkPreviewCandidate returns the link in a draft that a sent message would
// carry a preview for.
func LinkPreviewCandidate(draft mxrich.Draft) string {
	if draft.Doc != nil {
		return linkPreviewCandidateInDoc(draft.Doc)
	}
	return previewCandidateURL(string(event.MsgText), draft.Markdown)
}

func linkPreviewCandidateInDoc(doc *richeditor.Node) string {
	if doc == nil {
		return ""
	}
	var walk func(n *richeditor.Node) string
	walk = func(n *richeditor.Node) string {
		if n == nil {
			return ""
		}
		if n.Type != nil {
			switch n.Type.Name {
			case "codeBlock", mxrich.NodeMathBlock, mxrich.NodeMathInline,
				mxrich.NodeMention, mxrich.NodeRoomMention, mxrich.NodeCustomEmote:
				return ""
			}
		}
		if n.IsText() {
			var linkHref string
			for _, mk := range n.Marks {
				if mk.Type == nil {
					continue
				}
				switch mk.Type.Name {
				case "code", mxrich.MarkSpoiler:
					return ""
				case "link":
					if href, ok := mk.Attrs["href"].(string); ok {
						linkHref = strings.TrimSpace(href)
					}
				}
			}
			if linkHref != "" {
				if u, err := url.Parse(linkHref); err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" && !mxlink.IsPermalinkURL(u) {
					return linkHref
				}
				return ""
			}
			return previewCandidateURL(string(event.MsgText), n.Text)
		}
		for _, child := range n.Content.Content {
			if found := walk(child); found != "" {
				return found
			}
		}
		return ""
	}
	return walk(doc)
}

// LinkPreviewForSend returns the preview to bundle with a message linking
// rawURL in roomID, or nil when there is none or previews are not allowed
// there. Its image is uploaded again, encrypted in encrypted rooms, because
// the server's preview copy is unencrypted and may expire.
func (s *Service) LinkPreviewForSend(ctx context.Context, roomID id.RoomID, rawURL string) (*event.BeeperLinkPreview, error) {
	p, err := s.URLPreview(ctx, roomID, rawURL)
	if err != nil || p == nil {
		return nil, err
	}
	out := &event.BeeperLinkPreview{
		MatchedURL: p.URL,
		LinkPreview: event.LinkPreview{
			Title:       p.Title,
			Description: p.Description,
			SiteName:    p.SiteName,
		},
	}
	if p.ImageMXC == "" || s.media == nil {
		return out, nil
	}
	img, err := s.rehostPreviewImage(ctx, p.ImageMXC, s.IsRoomEncrypted(ctx, roomID))
	if err != nil {
		if ctx.Err() != nil {
			// The draft's link changed; nobody will send this preview.
			return nil, ctx.Err()
		}
		s.log.Warn().Err(err).Str("url", rawURL).Msg("Failed to upload link preview image")
		return out, nil
	}
	out.ImageType = img.mime
	out.ImageWidth = event.IntOrString(img.w)
	out.ImageHeight = event.IntOrString(img.h)
	if img.file != nil {
		out.ImageEncryption = img.file
	} else {
		out.ImageURL = img.mxc
	}
	return out, nil
}

func (s *Service) rehostPreviewImage(ctx context.Context, src id.ContentURIString, encrypt bool) (rehostedImage, error) {
	key := rehostKey{src, encrypt}
	if img, ok := s.linkPreviews.rehostedImage(key); ok {
		return img, nil
	}
	raw, mime, err := s.media.FetchOriginalBytes(ctx, src, nil)
	if err != nil {
		return rehostedImage{}, err
	}
	w, h, err := mediacodec.Probe(ctx, raw)
	if err != nil {
		return rehostedImage{}, err
	}
	img := rehostedImage{mime: mime, w: w, h: h}
	if t := media.MakeThumbnail(raw); t != nil {
		raw, img.mime, img.w, img.h = t.Data, t.MIME, t.Width, t.Height
	}
	img.mxc, img.file, err = s.media.UploadBytes(ctx, raw, img.mime, encrypt)
	if err != nil {
		return rehostedImage{}, err
	}
	s.linkPreviews.putRehosted(key, img)
	return img, nil
}
