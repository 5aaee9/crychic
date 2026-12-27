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
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/msc"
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

func (s *Service) SetOwnBio(ctx context.Context, bio string) error {
	if s == nil || s.client == nil || s.client.API == nil || s.client.Client == nil {
		return mxerr.ErrClientUnavailable
	}
	if s.client.Client.UserID == "" {
		return mxerr.ErrNotLoggedIn
	}
	if strings.TrimSpace(bio) == "" {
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
	rendered := BuildTextContentFull(bio, true, packs, nil)
	container := &event.ExtensibleTextContainer{Text: make([]event.ExtensibleText, 0, 3)}
	if rendered.FormattedBody != "" {
		container.Text = append(container.Text, event.ExtensibleText{
			Body:     rendered.FormattedBody,
			MimeType: "text/html",
		})
	}
	container.Text = append(container.Text, event.ExtensibleText{
		Body:     rendered.Body,
		MimeType: "text/plain",
	}, event.ExtensibleText{
		MimeType: "text/x-gomuks-input",
		Body:     bio,
	})
	rawVal, err := json.Marshal(container)
	if err != nil {
		return err
	}
	body := rendered.FormattedBody
	if body == "" {
		body = strings.ReplaceAll(html.EscapeString(bio), "\n", "<br/>")
	}
	preview := userBio(body, bio)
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
