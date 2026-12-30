// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json/v2"
	"net/http"
	"strings"

	"crychic/internal/hicli/jsoncmd"
	"crychic/internal/matrix/mxerr"
	"golang.org/x/net/html"
	"maunium.net/go/mautrix/event/extev"
	"maunium.net/go/mautrix/id"

	"crychic/internal/msc"
	"crychic/internal/mxrich"
)

// UserBio carries display text and, only for the current account, editable input.
type UserBio struct {
	HTML       string
	PlainText  string
	EditSource string
}

func userBio(body, source string) UserBio {
	return UserBio{HTML: body, PlainText: plainHTMLText(body), EditSource: source}
}

func (s *Service) GetUserBio(ctx context.Context, userID id.UserID) (UserBio, error) {
	if bio := s.cachedProfile(userID).bio; bio != nil {
		return *bio, nil
	}
	profile, err := s.fetchProfile(ctx, userID)
	if err != nil {
		return UserBio{}, err
	}
	return *profile.bio, nil
}

func (s *Service) GetOwnBio(ctx context.Context) (UserBio, error) {
	if s == nil || s.client == nil || s.client.Client == nil {
		return UserBio{}, mxerr.ErrClientUnavailable
	}
	uid := s.ownUserID()
	if uid == "" {
		return UserBio{}, mxerr.ErrNotLoggedIn
	}
	return s.GetUserBio(ctx, uid)
}

func (s *Service) SetOwnBio(ctx context.Context, bio mxrich.Draft) error {
	if s == nil || s.client == nil || s.client.API == nil || s.client.Client == nil {
		return mxerr.ErrClientUnavailable
	}
	if s.client.Client.UserID == "" {
		return mxerr.ErrNotLoggedIn
	}
	bio = bio.Trimmed()
	if bio.IsBlank() {
		// hicli handles nil as DELETE.
		for _, field := range msc.Biography.Writes() {
			if err := s.setOwnProfileField(ctx, &jsoncmd.SetProfileFieldParams{Field: field}, userProfile{bio: &UserBio{}}); err != nil {
				return classifyBioError(err)
			}
		}
		return classifyBioError(s.clearUnwrittenProfileForms(ctx, msc.Biography))
	}
	// Build extensible text directly so custom :shortcode: emotes from the
	// user's image packs expand into data-mx-emoticon <img> tags.
	packs := s.GetCustomEmojiPacks(ctx, "")
	rendered := BuildDraftContent(bio, true, packs, nil)
	sourceMD := strings.TrimSpace(bio.MarkdownText())
	container := &extev.TextContainer{Text: make([]extev.Text, 0, 3)}
	if rendered.FormattedBody != "" {
		container.Text = append(container.Text, extev.Text{
			Body:     rendered.FormattedBody,
			MimeType: "text/html",
		})
	}
	container.Text = append(container.Text, extev.Text{
		Body:     rendered.Body,
		MimeType: "text/plain",
	}, extev.Text{
		MimeType: "text/x-gomuks-input",
		Body:     sourceMD,
	})
	rawVal, err := json.Marshal(container)
	if err != nil {
		return err
	}
	body := rendered.FormattedBody
	if body == "" {
		body = strings.ReplaceAll(html.EscapeString(rendered.Body), "\n", "<br/>")
	}
	preview := userBio(body, sourceMD)
	for _, field := range msc.Biography.Writes() {
		params := &jsoncmd.SetProfileFieldParams{Field: field, Value: rawVal}
		if err := s.setOwnProfileField(ctx, params, userProfile{bio: &preview}); err != nil {
			return classifyBioError(err)
		}
	}
	if err := s.clearUnwrittenProfileForms(ctx, msc.Biography); err != nil {
		s.log.Warn().Err(err).Msg("Biography set, but a stale biography in another profile field remains")
	}
	return nil
}

func classifyBioError(err error) error {
	if mxerr.IsEndpointUnsupported(err, http.StatusMethodNotAllowed) {
		return ErrBioUnsupported
	}
	return err
}
