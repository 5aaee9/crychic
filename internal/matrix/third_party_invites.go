// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/tidwall/gjson"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli/database"
	"crychic/internal/matrix/mxerr"
)

var ErrInvalidEmail = errors.New("enter a valid email address")

func NormalizeEmailAddress(raw string) (string, bool) {
	addr := strings.TrimSpace(raw)
	local, domain, ok := strings.Cut(addr, "@")
	if !ok || local == "" || strings.IndexFunc(addr, unicode.IsSpace) >= 0 || strings.Contains(domain, "@") ||
		!strings.Contains(domain, ".") || strings.HasPrefix(domain, ".") || strings.HasSuffix(domain, ".") || strings.Contains(domain, "..") {
		return "", false
	}
	return local + "@" + strings.ToLower(domain), true
}

func LooksLikeEmail(raw string) bool {
	_, ok := NormalizeEmailAddress(raw)
	return ok
}

func (s *Service) InviteByEmail(ctx context.Context, roomID id.RoomID, email, locale string) error {
	if s.client == nil || s.client.Client == nil || roomID == "" {
		return mxerr.ErrClientUnavailable
	}
	addr, ok := NormalizeEmailAddress(email)
	if !ok {
		return ErrInvalidEmail
	}
	_, host, token, err := s.ensureReadyIdentityServer(ctx, locale)
	if err != nil {
		return err
	}
	body := map[string]string{
		"id_server":       host,
		"id_access_token": token,
		"medium":          string(ThreePIDEmail),
		"address":         addr,
	}
	_, err = s.client.Client.MakeRequest(ctx, http.MethodPost, s.client.Client.BuildClientURL("v3", "rooms", roomID, "invite"), body, nil)
	if err != nil {
		err = classifyInviteError(err)
		return threePIDError(err)
	}
	return nil
}

func (s *Service) InviteTarget(ctx context.Context, roomID id.RoomID, target, locale string) (InviteHistoryNotice, error) {
	target = strings.TrimSpace(target)
	if LooksLikeEmail(target) {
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

func (s *Service) cacheThirdPartyInviteLocked(roomID id.RoomID, ev *database.Event) {
	token := *ev.StateKey
	name, active := isActiveThirdPartyInvite(ev)
	if _, exchanged := s.exchangedThirdPartyTokens[roomID][token]; exchanged || !active {
		delete(s.thirdPartyInvites[roomID], token)
		return
	}
	if s.thirdPartyInvites == nil {
		s.thirdPartyInvites = make(map[id.RoomID]map[string]PendingThirdPartyInvite)
	}
	if s.thirdPartyInvites[roomID] == nil {
		s.thirdPartyInvites[roomID] = make(map[string]PendingThirdPartyInvite)
	}
	s.thirdPartyInvites[roomID][token] = pendingThirdPartyInvite(ev, name)
}

func (s *Service) PendingThirdPartyInviteCount(roomID id.RoomID) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.thirdPartyInvites[roomID])
}

func (s *Service) GetPendingThirdPartyInvites(ctx context.Context, roomID id.RoomID) []PendingThirdPartyInvite {
	if roomID == "" {
		return nil
	}
	var items []PendingThirdPartyInvite
	if s.client != nil && s.client.DB != nil {
		current := s.client.DB.CurrentState
		events, err := current.GetAllExceptMembers(ctx, roomID)
		if err != nil {
			return nil
		}
		members, err := current.GetMembers(ctx, roomID)
		if err != nil {
			return nil
		}
		exchanged := make(map[string]struct{})
		for _, member := range members {
			if token := exchangedThirdPartyToken(member); token != "" {
				exchanged[token] = struct{}{}
			}
		}
		for _, ev := range events {
			if ev.Type != event.StateThirdPartyInvite.Type {
				continue
			}
			name, active := isActiveThirdPartyInvite(ev)
			if !active {
				continue
			}
			if _, ok := exchanged[*ev.StateKey]; !ok {
				items = append(items, pendingThirdPartyInvite(ev, name))
			}
		}
	} else {
		s.mu.Lock()
		items = slices.Collect(maps.Values(s.thirdPartyInvites[roomID]))
		s.mu.Unlock()
	}
	for i := range items {
		if items[i].SenderName == "" {
			items[i].SenderName = s.resolveMemberName(roomID, items[i].Sender)
		}
	}
	slices.SortFunc(items, func(a, b PendingThirdPartyInvite) int {
		return cmp.Or(a.Timestamp.Compare(b.Timestamp), cmp.Compare(a.Token, b.Token))
	})
	return items
}

func (s *Service) RevokeThirdPartyInvite(ctx context.Context, roomID id.RoomID, token string) error {
	if s.client == nil || s.client.Client == nil || roomID == "" || strings.TrimSpace(token) == "" {
		return mxerr.ErrClientUnavailable
	}
	_, err := s.client.Client.SendStateEvent(ctx, roomID, event.StateThirdPartyInvite, token, map[string]any{})
	if err != nil {
		return err
	}
	s.mu.Lock()
	delete(s.thirdPartyInvites[roomID], token)
	s.mu.Unlock()
	s.notify()
	return nil
}
