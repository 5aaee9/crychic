// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package sticky

import (
	"context"
	"encoding/json/v2"
	"errors"
	"time"

	"crychic/internal/hicli/jsoncmd"
	"crychic/internal/matrix/mxerr"

	"go.mau.fi/util/jsontime"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/msc"
)

var (
	// ErrUnsupported means the homeserver does not advertise MSC4354
	// sticky events.
	ErrUnsupported = errors.New("this homeserver does not support sticky events")
	// ErrInvalidDuration means a sticky event was asked to stay sticky
	// for no time at all.
	ErrInvalidDuration = errors.New("a sticky event must stay sticky for a positive duration")
)

// Send sends a message event that the homeserver keeps
// delivering to the room's joined members for duration, capped at
// event.MaxStickyDuration (an hour); keeping a value longer means sending it
// again. In an encrypted room the event is encrypted, and its sticky object
// stays outside the payload for the homeserver to read. It returns
// ErrUnsupported when the homeserver does not advertise MSC4354, which
// would otherwise send the event as a plain one.
func (t *Tracker) Send(ctx context.Context, roomID id.RoomID, evtType string, content any, duration time.Duration) (id.EventID, error) {
	if duration <= 0 {
		return "", ErrInvalidDuration
	}
	client := t.client()
	if client == nil || client.Client == nil {
		return "", mxerr.ErrClientUnavailable
	}
	if versions := client.Client.SpecVersions; versions != nil && !versions.Supports(msc.StickyEventsFeature) {
		return "", ErrUnsupported
	}
	raw, err := json.Marshal(content)
	if err != nil {
		return "", err
	}
	return client.API.SendStickyEvent(ctx, &jsoncmd.SendStickyEventParams{
		RoomID:         roomID,
		EventType:      event.Type{Type: evtType, Class: event.MessageEventType},
		Content:        raw,
		StickyDuration: jsontime.MS(min(duration, event.MaxStickyDuration)),
	})
}
