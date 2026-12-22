// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"cmp"
	"context"
	"strings"

	"maunium.net/go/mautrix"

	"crychic/internal/matrix/mxerr"
)

// Email notifications are pushers of kind email the homeserver keeps for an
// address on the account, which it mails about messages left unread.

// EmailNotificationAddresses lists the email addresses the homeserver
// mails notifications to, from the account's pushers.
func (s *Service) EmailNotificationAddresses(ctx context.Context) ([]string, error) {
	if s.client == nil || s.client.Client == nil {
		return nil, mxerr.ErrClientUnavailable
	}
	return emailNotificationAddresses(ctx, s.client.Client)
}

func emailNotificationAddresses(ctx context.Context, cli *mautrix.Client) ([]string, error) {
	resp, err := cli.GetPushers(ctx)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, p := range resp.Pushers {
		if p.Kind != nil && *p.Kind == mautrix.PusherKindEmail && p.AppID == mautrix.PusherAppEmail {
			out = append(out, p.PushKey)
		}
	}
	return out, nil
}

// SetEmailNotifications starts or stops mailing notifications to address,
// which must be an email address on the account. lang is the language of
// the mails, as a BCP 47 tag.
func (s *Service) SetEmailNotifications(ctx context.Context, address string, on bool, lang string) error {
	if s.client == nil || s.client.Client == nil {
		return mxerr.ErrClientUnavailable
	}
	return setEmailNotifications(ctx, s.client.Client, address, on, lang)
}

func setEmailNotifications(ctx context.Context, cli *mautrix.Client, address string, on bool, lang string) error {
	p := &mautrix.Pusher{AppID: mautrix.PusherAppEmail, PushKey: address}
	if on {
		kind := mautrix.PusherKindEmail
		p.Kind = &kind
		p.AppDisplayName = "Email Notifications"
		p.DeviceDisplayName = address
		p.Language = cmp.Or(strings.TrimSpace(lang), "en")
		p.Data = mautrix.PusherData{"brand": "Crychic"}
		// Keep the pushers other clients set for the same address.
		p.Append = true
	}
	return cli.SetPusher(ctx, p)
}
