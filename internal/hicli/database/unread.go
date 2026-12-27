// Copyright (c) 2024 Tulir Asokan
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this
// file, You can obtain one at http://mozilla.org/MPL/2.0/.

package database

import (
	"context"

	"maunium.net/go/mautrix/id"
)

const (
	// TODO find out if this needs to be wrapped in another query that limits the number of events it evaluates
	//      (or maybe the timeline store just shouldn't be allowed to grow that big?)
	calculateUnreadsQuery = `
		WITH last_read AS (
			SELECT c.sort_rank AS r, ti.seq AS s
			FROM receipt r
			JOIN event e ON e.room_id = r.room_id AND e.event_id = r.event_id
			JOIN timeline_item ti ON ti.room_id = r.room_id AND ti.event_rowid = e.rowid
			JOIN timeline_chunk c ON c.id = ti.chunk_id
			WHERE r.room_id = $1 AND r.user_id = $2
			ORDER BY c.sort_rank DESC, ti.seq DESC
			LIMIT 1
		)
		SELECT
			COALESCE(SUM(CASE WHEN event.unread_type & 0100 THEN 1 ELSE 0 END), 0) AS highlights,
			COALESCE(SUM(CASE WHEN event.unread_type & 0010 THEN 1 ELSE 0 END), 0) AS notifications,
			COALESCE(SUM(CASE WHEN event.unread_type & 0001 THEN 1 ELSE 0 END), 0) AS messages
		FROM last_read lr
		JOIN timeline_chunk c ON c.room_id = $1 AND c.kind = 0 AND c.sort_rank >= lr.r
		CROSS JOIN timeline_item ti ON ti.chunk_id = c.id
		JOIN event ON event.rowid = ti.event_rowid
		WHERE $1 NOT IN (SELECT room_id FROM left_room)
		  AND (c.sort_rank, ti.seq) > (lr.r, lr.s)
		  AND event.unread_type > 0
		  AND event.redacted_by IS NULL
	`
)

func (rq *RoomQuery) CalculateUnreads(ctx context.Context, roomID id.RoomID, userID id.UserID) (uc UnreadCounts, err error) {
	err = rq.GetDB().QueryRow(ctx, calculateUnreadsQuery, roomID, userID).
		Scan(&uc.UnreadHighlights, &uc.UnreadNotifications, &uc.UnreadMessages)
	return
}

type UnreadType int

func (ut UnreadType) Is(flag UnreadType) bool {
	return ut&flag != 0
}

const (
	UnreadTypeNone      UnreadType = 0b0000
	UnreadTypeNormal    UnreadType = 0b0001
	UnreadTypeNotify    UnreadType = 0b0010
	UnreadTypeHighlight UnreadType = 0b0100
	UnreadTypeSound     UnreadType = 0b1000
	// UnreadTypeMention marks a message that mentions or replies to the user,
	// independent of whether notification rules choose to highlight it.
	UnreadTypeMention UnreadType = 0b10000
)

type UnreadCounts struct {
	UnreadHighlights    int `json:"unread_highlights"`
	UnreadNotifications int `json:"unread_notifications"`
	UnreadMessages      int `json:"unread_messages"`
}

func (uc *UnreadCounts) IsZero() bool {
	return uc.UnreadHighlights == 0 && uc.UnreadNotifications == 0 && uc.UnreadMessages == 0
}

func (uc *UnreadCounts) Add(other UnreadCounts) {
	uc.UnreadHighlights += other.UnreadHighlights
	uc.UnreadNotifications += other.UnreadNotifications
	uc.UnreadMessages += other.UnreadMessages
}

func (uc *UnreadCounts) AddOne(ut UnreadType) {
	if ut.Is(UnreadTypeNormal) {
		uc.UnreadMessages++
	}
	if ut.Is(UnreadTypeNotify) {
		uc.UnreadNotifications++
	}
	if ut.Is(UnreadTypeHighlight) {
		uc.UnreadHighlights++
	}
}
