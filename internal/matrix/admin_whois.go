// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"time"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/id"

	"crychic/internal/matrix/mxerr"
)

// WhoisSession is one device of an account as its homeserver last saw it:
// the latest connection of any of the device's sessions.
type WhoisSession struct {
	DeviceID  id.DeviceID
	IP        string
	LastSeen  time.Time
	UserAgent string
}

// AdminWhois lists userID's devices with where and when the homeserver last
// saw each, newest first. ok is false when the homeserver does not let the
// signed-in user look, which it allows server administrators.
func (s *Service) AdminWhois(ctx context.Context, userID id.UserID) (sessions []WhoisSession, ok bool, err error) {
	if s.client == nil || s.client.Client == nil {
		return nil, false, mxerr.ErrClientUnavailable
	}
	return adminWhois(ctx, s.client.Client, userID)
}

func adminWhois(ctx context.Context, cli *mautrix.Client, userID id.UserID) ([]WhoisSession, bool, error) {
	resp, err := cli.AdminWhoIs(ctx, userID)
	if err != nil {
		if mxerr.IsEndpointUnsupported(err) || errors.Is(err, mautrix.MForbidden) ||
			errors.Is(err, mautrix.MNotFound) || errors.Is(err, mautrix.MInvalidParam) {
			return nil, false, nil
		}
		return nil, false, err
	}
	return whoisSessions(resp), true, nil
}

func whoisSessions(resp mautrix.RespWhoIs) []WhoisSession {
	out := make([]WhoisSession, 0, len(resp.Devices))
	for deviceID, dev := range resp.Devices {
		ws := WhoisSession{DeviceID: deviceID}
		for _, sess := range dev.Sessions {
			for _, conn := range sess.Connections {
				if seen := conn.LastSeen.Time; ws.LastSeen.IsZero() || seen.After(ws.LastSeen) {
					ws.IP, ws.LastSeen, ws.UserAgent = conn.IP, seen, conn.UserAgent
				}
			}
		}
		out = append(out, ws)
	}
	slices.SortFunc(out, func(a, b WhoisSession) int {
		return cmp.Or(b.LastSeen.Compare(a.LastSeen), cmp.Compare(a.DeviceID, b.DeviceID))
	})
	return out
}
