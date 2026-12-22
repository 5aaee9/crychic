// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"slices"
	"strings"

	"maunium.net/go/mautrix/id"

	"crychic/internal/matrix/mxerr"
)

// RoomAccountDataSource is the current account's account data for one room as
// stored on this device, sorted by event type.
type RoomAccountDataSource struct {
	Entries []AccountDataEntry
}

// GetRoomAccountDataSource lists the current account's account data for roomID
// from the local sync cache, with each event's content pretty-printed.
func (s *Service) GetRoomAccountDataSource(ctx context.Context, roomID id.RoomID) (*RoomAccountDataSource, error) {
	if s == nil || s.client == nil || s.client.DB == nil || roomID == "" {
		return nil, mxerr.ErrClientUnavailable
	}
	var uid id.UserID
	if s.store != nil {
		uid = s.selfUserID()
	}
	if uid == "" && s.client.Account != nil {
		uid = s.client.Account.UserID
	}
	if uid == "" {
		return nil, mxerr.ErrClientUnavailable
	}
	rows, err := s.client.DB.AccountData.GetAllRoom(ctx, uid, roomID)
	if err != nil {
		return nil, err
	}
	src := &RoomAccountDataSource{Entries: make([]AccountDataEntry, 0, len(rows))}
	for _, row := range rows {
		if row == nil {
			continue
		}
		src.Entries = append(src.Entries, AccountDataEntry{
			Type:    row.Type,
			Content: marshalPrettyJSON(decodeJSONForDisplay(row.Content)),
		})
	}
	slices.SortFunc(src.Entries, func(a, b AccountDataEntry) int {
		return strings.Compare(a.Type, b.Type)
	})
	return src, nil
}
