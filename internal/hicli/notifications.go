// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package hicli

import (
	"context"
	"fmt"
	"net/http"
	"strconv"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli/database"
	"crychic/internal/hicli/jsoncmd"
)

type serverNotification struct {
	Event  *event.Event `json:"event"`
	RoomID id.RoomID    `json:"room_id"`
	Read   bool         `json:"read"`
}

type respServerNotifications struct {
	NextToken     string               `json:"next_token,omitempty"`
	Notifications []serverNotification `json:"notifications"`
}

// fetchServerNotifications reads one page of GET /notifications, newest
// first. With highlights only the events that highlighted the user under
// their push rules are listed.
func fetchServerNotifications(ctx context.Context, cli *mautrix.Client, from string, limit int, highlights bool) ([]*event.Event, string, error) {
	query := map[string]string{}
	if from != "" {
		query["from"] = from
	}
	if limit > 0 {
		query["limit"] = strconv.Itoa(limit)
	}
	if highlights {
		query["only"] = "highlight"
	}
	var resp respServerNotifications
	u := cli.BuildURLWithQuery(mautrix.ClientURLPath{"v3", "notifications"}, query)
	if _, err := cli.MakeRequest(ctx, http.MethodGet, u, nil, &resp); err != nil {
		return nil, "", err
	}
	evts := make([]*event.Event, 0, len(resp.Notifications))
	for _, n := range resp.Notifications {
		if n.Event == nil || n.Event.ID == "" {
			continue
		}
		// The spec does not promise room_id on the event itself.
		if n.Event.RoomID == "" {
			n.Event.RoomID = n.RoomID
		}
		evts = append(evts, n.Event)
	}
	// A server that repeats the token it was given would page forever.
	next := resp.NextToken
	if next == from {
		next = ""
	}
	return evts, next, nil
}

// GetServerNotifications lists the homeserver's notifications for the
// user, newest first, continuing from from. Unlike GetMentions it also
// covers rooms whose history was never synced to this device.
func (h *HiClient) GetServerNotifications(ctx context.Context, from string, limit int, highlights bool) (*jsoncmd.ManualPaginationResponse, error) {
	evts, next, err := fetchServerNotifications(ctx, h.Client, from, limit, highlights)
	if err != nil {
		return nil, err
	}
	resp := &jsoncmd.ManualPaginationResponse{
		Events:    make([]*database.Event, len(evts)),
		NextBatch: next,
	}
	for i, evt := range evts {
		if resp.Events[i], err = h.processEvent(ctx, evt, nil, nil, true); err != nil {
			return nil, fmt.Errorf("failed to process event #%d: %w", i+1, err)
		}
	}
	resp.RelatedEvents, err = h.collectRelatedEvents(ctx, resp.Events)
	if err != nil {
		return nil, err
	}
	return resp, nil
}
