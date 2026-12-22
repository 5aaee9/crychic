// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/tidwall/gjson"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli/database"
	"crychic/internal/matrix/identity"
	"crychic/internal/matrix/mxerr"
)

func (s *Service) InviteByEmail(ctx context.Context, roomID id.RoomID, email, locale string) error {
	if s.client == nil || s.client.Client == nil || roomID == "" {
		return mxerr.ErrClientUnavailable
	}
	addr, ok := identity.NormalizeEmailAddress(email)
	if !ok {
		return identity.ErrInvalidEmail
	}
	_, host, token, err := s.identity.Ready(ctx, locale)
	if err != nil {
		return err
	}
	body := map[string]string{
		"id_server":       host,
		"id_access_token": token,
		"medium":          string(identity.ThreePIDEmail),
		"address":         addr,
	}
	_, err = s.client.Client.MakeRequest(ctx, http.MethodPost, s.client.Client.BuildClientURL("v3", "rooms", roomID, "invite"), body, nil)
	if err != nil {
		err = classifyInviteError(err)
		return identity.ThreePIDError(err)
	}
	return nil
}

func (s *Service) InviteTarget(ctx context.Context, roomID id.RoomID, target, locale string) (InviteHistoryNotice, error) {
	target = strings.TrimSpace(target)
	if identity.LooksLikeEmail(target) {
		return "", s.InviteByEmail(ctx, roomID, target, locale)
	}
	return s.InviteUser(ctx, roomID, id.UserID(target))
}

// PendingThirdPartyInvite is an active m.room.third_party_invite waiting to be claimed.
type PendingThirdPartyInvite struct {
	Token       string
	DisplayName string
	Sender      id.UserID
	SenderName  string
	Timestamp   time.Time
}

func thirdPartyInviteContent(raw []byte) (displayName string, active bool) {
	displayName = strings.TrimSpace(gjson.GetBytes(raw, "display_name").Str)
	publicKey := strings.TrimSpace(gjson.GetBytes(raw, "public_key").Str)
	publicKeys := gjson.GetBytes(raw, "public_keys")
	return displayName, displayName != "" || publicKey != "" || (publicKeys.IsArray() && len(publicKeys.Array()) > 0)
}

func isActiveThirdPartyInvite(ev *database.Event) (displayName string, active bool) {
	if ev == nil || ev.StateKey == nil || *ev.StateKey == "" || ev.RedactedBy != "" {
		return "", false
	}
	return thirdPartyInviteContent(ev.Content)
}

func exchangedThirdPartyToken(ev *database.Event) string {
	return gjson.GetBytes(ev.Content, "third_party_invite.signed.token").Str
}

func pendingThirdPartyInvite(ev *database.Event, name string) PendingThirdPartyInvite {
	return PendingThirdPartyInvite{Token: *ev.StateKey, DisplayName: name, Sender: ev.Sender, Timestamp: ev.Timestamp.Time}
}

func (s *Service) PendingThirdPartyInviteCount(roomID id.RoomID) int {
	return s.roomState.ThirdPartyInviteCount(roomID)
}

func (s *Service) GetPendingThirdPartyInvites(ctx context.Context, roomID id.RoomID) []PendingThirdPartyInvite {
	return s.roomState.ThirdPartyInvites(ctx, roomID)
}

func (s *Service) RevokeThirdPartyInvite(ctx context.Context, roomID id.RoomID, token string) error {
	if s.client == nil || s.client.Client == nil || roomID == "" || strings.TrimSpace(token) == "" {
		return mxerr.ErrClientUnavailable
	}
	_, err := s.client.Client.SendStateEvent(ctx, roomID, event.StateThirdPartyInvite, token, map[string]any{})
	if err != nil {
		return err
	}
	s.roomState.DropThirdPartyInvite(roomID, token)
	s.notify()
	return nil
}
