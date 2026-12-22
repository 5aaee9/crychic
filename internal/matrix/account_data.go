// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"slices"
	"strings"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli/database"
	"crychic/internal/matrix/mxerr"
)

// accountDataBuilder turns the server's current content (nil when the event
// does not exist) into the content to write. write false skips the write.
type accountDataBuilder func(existing jsontext.Value) (content any, write bool, err error)

// AccountDataSource is account data as stored on this device, sorted by event
// type.
type AccountDataSource struct {
	Entries []AccountDataEntry
}

// AccountDataEntry is one account data event. Content is the event content as
// pretty-printed JSON.
type AccountDataEntry struct {
	Type    string
	Content string
}

// GetAccountDataSource lists the current account's global account data from
// the local sync cache, with each event's content pretty-printed.
func (s *Service) GetAccountDataSource(ctx context.Context) (*AccountDataSource, error) {
	uid, err := s.accountDataUserID()
	if err != nil {
		return nil, err
	}
	rows, err := s.client.DB.AccountData.GetAllGlobal(ctx, uid)
	if err != nil {
		return nil, err
	}
	return accountDataSourceFrom(rows), nil
}

// GetRoomAccountDataSource lists the current account's account data for roomID
// from the local sync cache, with each event's content pretty-printed.
func (s *Service) GetRoomAccountDataSource(ctx context.Context, roomID id.RoomID) (*AccountDataSource, error) {
	if roomID == "" {
		return nil, mxerr.ErrClientUnavailable
	}
	uid, err := s.accountDataUserID()
	if err != nil {
		return nil, err
	}
	rows, err := s.client.DB.AccountData.GetAllRoom(ctx, uid, roomID)
	if err != nil {
		return nil, err
	}
	return accountDataSourceFrom(rows), nil
}

func (s *Service) accountDataUserID() (id.UserID, error) {
	if s == nil || s.client == nil || s.client.DB == nil {
		return "", mxerr.ErrClientUnavailable
	}
	var uid id.UserID
	if s.store != nil {
		uid = s.selfUserID()
	}
	if uid == "" && s.client.Account != nil {
		uid = s.client.Account.UserID
	}
	if uid == "" {
		return "", mxerr.ErrClientUnavailable
	}
	return uid, nil
}

func accountDataSourceFrom(rows []*database.AccountData) *AccountDataSource {
	src := &AccountDataSource{Entries: make([]AccountDataEntry, 0, len(rows))}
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
	return src
}

// updateAccountData reads global account data from the server rather than
// the sync cache, so keys written by other clients are preserved.
func (s *Service) updateAccountData(ctx context.Context, typ string, build accountDataBuilder) error {
	cli := s.client.Client
	var existing jsontext.Value
	if err := cli.GetAccountData(ctx, typ, &existing); err != nil && !errors.Is(err, mautrix.MNotFound) {
		return err
	}
	content, write, err := build(existing)
	if err != nil || !write {
		return err
	}
	return cli.SetAccountData(ctx, typ, content)
}

// updateRoomAccountData is updateAccountData for room account data.
func (s *Service) updateRoomAccountData(ctx context.Context, roomID id.RoomID, typ string, build accountDataBuilder) error {
	cli := s.client.Client
	var existing jsontext.Value
	if err := cli.GetRoomAccountData(ctx, roomID, typ, &existing); err != nil && !errors.Is(err, mautrix.MNotFound) {
		return err
	}
	content, write, err := build(existing)
	if err != nil || !write {
		return err
	}
	return cli.SetRoomAccountData(ctx, roomID, typ, content)
}
