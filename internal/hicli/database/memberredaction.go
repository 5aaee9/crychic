// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package database

import (
	"context"

	"go.mau.fi/util/jsontime"
	"maunium.net/go/mautrix/id"

	"crychic/internal/msc"
)

const (
	// stayEndQuery finds the membership event that ended the stay in which the
	// row named event was sent. A profile change is a join and ends nothing.
	// An event later than every removal is a late delivery if the sender is
	// still out of the room, so it falls back to their latest membership.
	// $1 is the soft failure flag.
	stayEndQuery = `(
		SELECT member.rowid
		FROM event member
		WHERE member.room_id = event.room_id
		  AND member.type = 'm.room.member'
		  AND member.state_key = event.sender
		  AND NOT COALESCE(member.unsigned ->> $1, false)
		ORDER BY
		  CASE WHEN member.timestamp >= event.timestamp AND member.content ->> 'membership' <> 'join' THEN member.timestamp END ASC NULLS LAST,
		  member.timestamp DESC
		LIMIT 1
	)`
	getStayEndQuery = getEventBaseQuery + `
		WHERE rowid = (SELECT ` + stayEndQuery + ` FROM (SELECT $2 AS room_id, $3 AS sender, $4 AS timestamp) event)
	`
	redactStayQuery = `
		UPDATE event
		SET redacted_by = $4
		WHERE room_id = $2
		  AND sender = $3
		  AND redacted_by IS NULL
		  AND type NOT IN ('m.room.member', 'm.room.create')
		  AND event_id NOT LIKE '~%'
		  AND ` + stayEndQuery + ` = $5
	`
	getRedactedByQuery = getEventBaseQuery + `WHERE room_id = $1 AND redacted_by = $2`
)

// GetStayEnd returns the membership event that ended the stay in which sender
// sent an event at timestamp, or their latest one if none did.
func (eq *EventQuery) GetStayEnd(ctx context.Context, roomID id.RoomID, sender id.UserID, timestamp jsontime.UnixMilli) (*Event, error) {
	return eq.QueryOne(ctx, getStayEndQuery, msc.SoftFailed.Unstable, roomID, sender, timestamp.UnixMilli())
}

// RedactStay marks what the target of removal, a kick or ban, sent during the
// stay it ended as redacted by it.
func (eq *EventQuery) RedactStay(ctx context.Context, removal *Event) error {
	return eq.Exec(ctx, redactStayQuery, msc.SoftFailed.Unstable, removal.RoomID, *removal.StateKey, removal.ID, removal.RowID)
}

// GetRedactedBy returns the stored events that redaction redacted.
func (eq *EventQuery) GetRedactedBy(ctx context.Context, roomID id.RoomID, redaction id.EventID) ([]*Event, error) {
	return eq.QueryMany(ctx, getRedactedByQuery, roomID, redaction)
}
