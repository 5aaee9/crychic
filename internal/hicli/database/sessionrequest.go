// Copyright (c) 2024 Tulir Asokan
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this
// file, You can obtain one at http://mozilla.org/MPL/2.0/.

package database

import (
	"context"
	"database/sql"
	"time"

	"go.mau.fi/util/dbutil"
	"maunium.net/go/mautrix/id"
)

const (
	putSessionRequestQueueEntry = `
		INSERT INTO session_request (room_id, session_id, sender, min_index, backup_checked, request_sent)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (session_id) DO UPDATE
			SET min_index = MIN(excluded.min_index, session_request.min_index),
			    backup_checked = excluded.backup_checked OR session_request.backup_checked,
			    request_sent = excluded.request_sent OR session_request.request_sent,
			    -- finishing the backup check, or needing an earlier index than the
			    -- request asked for, starts the current step with no backoff
			    attempts = CASE WHEN (excluded.backup_checked AND NOT session_request.backup_checked)
			            OR excluded.min_index < session_request.min_index
			        THEN 0 ELSE session_request.attempts END,
			    next_attempt_at = CASE WHEN (excluded.backup_checked AND NOT session_request.backup_checked)
			            OR excluded.min_index < session_request.min_index
			        THEN 0 ELSE session_request.next_attempt_at END
	`
	overwriteSessionRequestQueueEntry = `
		INSERT INTO session_request (room_id, session_id, sender, min_index, backup_checked, request_sent)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (session_id) DO UPDATE
			SET min_index = MIN(excluded.min_index, session_request.min_index),
			    backup_checked = excluded.backup_checked,
			    request_sent = excluded.request_sent,
			    attempts = 0,
			    next_attempt_at = 0
	`
	removeSessionRequestQuery = `
		DELETE FROM session_request WHERE session_id = $1 AND min_index >= $2
	`
	getNextSessionsToRequestQuery = `
		SELECT room_id, session_id, sender, min_index, backup_checked, request_sent, attempts, next_attempt_at
		FROM session_request
		WHERE (request_sent = false OR backup_checked = false) AND next_attempt_at <= $2
		ORDER BY backup_checked, rowid
		LIMIT $1
	`
	getNextSessionRequestAttemptQuery = `
		SELECT MIN(next_attempt_at) FROM session_request WHERE request_sent = false OR backup_checked = false
	`
	postponeSessionRequestQuery = `
		UPDATE session_request SET attempts = $2, next_attempt_at = $3 WHERE session_id = $1
	`
)

type SessionRequestQuery struct {
	*dbutil.QueryHelper[*SessionRequest]
}

// Next returns up to count requests that still need work and are not
// waiting out a backoff at now.
func (srq *SessionRequestQuery) Next(ctx context.Context, count int, now time.Time) ([]*SessionRequest, error) {
	return srq.QueryMany(ctx, getNextSessionsToRequestQuery, count, now.UnixMilli())
}

// NextAttemptAt returns when the earliest unfinished request may be tried
// again, and false when no request needs work.
func (srq *SessionRequestQuery) NextAttemptAt(ctx context.Context) (time.Time, bool, error) {
	var at sql.NullInt64
	err := srq.GetDB().QueryRow(ctx, getNextSessionRequestAttemptQuery).Scan(&at)
	if err != nil || !at.Valid {
		return time.Time{}, false, err
	}
	return time.UnixMilli(at.Int64), true, nil
}

// Postpone records a failed attempt so the request is not tried again
// before nextAttemptAt.
func (srq *SessionRequestQuery) Postpone(ctx context.Context, sessionID id.SessionID, attempts int, nextAttemptAt time.Time) error {
	return srq.Exec(ctx, postponeSessionRequestQuery, sessionID, attempts, nextAttemptAt.UnixMilli())
}

func (srq *SessionRequestQuery) Remove(ctx context.Context, sessionID id.SessionID, minIndex uint32) error {
	return srq.Exec(ctx, removeSessionRequestQuery, sessionID, minIndex)
}

func (srq *SessionRequestQuery) Put(ctx context.Context, sr *SessionRequest) error {
	return srq.Exec(ctx, putSessionRequestQueueEntry, sr.sqlVariables()...)
}

func (srq *SessionRequestQuery) Overwrite(ctx context.Context, sr *SessionRequest) error {
	return srq.Exec(ctx, overwriteSessionRequestQueueEntry, sr.sqlVariables()...)
}

type SessionRequest struct {
	RoomID        id.RoomID
	SessionID     id.SessionID
	Sender        id.UserID
	MinIndex      uint32
	BackupChecked bool
	RequestSent   bool
	// Attempts counts failed tries at the current step, and NextAttemptAt
	// is when the queue may try again. Put leaves both unchanged unless it
	// finishes the backup check or lowers MinIndex.
	Attempts      int
	NextAttemptAt int64
}

func (s *SessionRequest) Scan(row dbutil.Scannable) (*SessionRequest, error) {
	return dbutil.ValueOrErr(s, row.Scan(
		&s.RoomID, &s.SessionID, &s.Sender, &s.MinIndex, &s.BackupChecked, &s.RequestSent, &s.Attempts, &s.NextAttemptAt,
	))
}

func (s *SessionRequest) sqlVariables() []any {
	return []any{s.RoomID, s.SessionID, s.Sender, s.MinIndex, s.BackupChecked, s.RequestSent}
}
