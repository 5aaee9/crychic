// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package upgrades

import (
	"context"

	"go.mau.fi/util/dbutil"
)

var upgradeV35 = dbutil.WrapUpgrade(-1, 35, 35, "Migrate Crychic client tables", dbutil.TxnModeOn, func(ctx context.Context, db *dbutil.Database) error {
	var resetCache bool
	if err := db.QueryRow(ctx, `
SELECT EXISTS (SELECT 1 FROM pragma_table_list WHERE name='crychic_url_previews' AND NOT strict)
    OR EXISTS (SELECT 1 FROM pragma_table_info('crychic_url_previews') WHERE name='preview')`).Scan(&resetCache); err != nil {
		return err
	}
	if resetCache {
		if _, err := db.Exec(ctx, "DROP TABLE crychic_url_previews"); err != nil {
			return err
		}
	}
	if _, err := db.Exec(ctx, `
CREATE TABLE crychic_read_positions_new (
	room_id              TEXT PRIMARY KEY,
	last_read_event      TEXT NOT NULL,
	last_read_ts         INTEGER NOT NULL,
	scroll_anchor_event  TEXT NOT NULL DEFAULT '',
	scroll_anchor_offset REAL NOT NULL DEFAULT 0,
	updated_at           INTEGER NOT NULL
) STRICT;

CREATE TABLE crychic_revealed_media_new (
	event_id    TEXT PRIMARY KEY,
	room_id     TEXT NOT NULL,
	revealed_at INTEGER NOT NULL
) STRICT;

CREATE TABLE IF NOT EXISTS crychic_url_previews (
	url           TEXT PRIMARY KEY,
	has_preview   INTEGER NOT NULL CHECK (has_preview IN (0, 1)),
	title         TEXT NOT NULL,
	description   TEXT NOT NULL,
	site_name     TEXT NOT NULL,
	image_mxc     TEXT NOT NULL,
	image_mime    TEXT NOT NULL,
	image_width   INTEGER NOT NULL,
	image_height  INTEGER NOT NULL,
	fetched_at    INTEGER NOT NULL
) STRICT;

CREATE TABLE crychic_scheduled_messages_new (
	delay_id     TEXT PRIMARY KEY,
	room_id      TEXT NOT NULL,
	text         TEXT NOT NULL,
	formatted    INTEGER NOT NULL,
	thread_root  TEXT NOT NULL DEFAULT '',
	reply_to     TEXT NOT NULL DEFAULT '',
	send_at      INTEGER NOT NULL,
	failed       INTEGER NOT NULL DEFAULT 0
) STRICT;

CREATE TABLE IF NOT EXISTS crychic_search_version (version INTEGER NOT NULL);
`); err != nil {
		return err
	}
	for _, table := range []struct{ name, columns string }{
		{"crychic_read_positions", "room_id, last_read_event, last_read_ts, scroll_anchor_event, scroll_anchor_offset, updated_at"},
		{"crychic_revealed_media", "event_id, room_id, revealed_at"},
		{"crychic_scheduled_messages", "delay_id, room_id, text, formatted, thread_root, reply_to, send_at, failed"},
	} {
		name := table.name
		exists, err := db.TableExists(ctx, name)
		if err != nil {
			return err
		}
		if exists {
			if _, err = db.Exec(ctx, "INSERT INTO "+name+"_new ("+table.columns+") SELECT "+table.columns+" FROM "+name+"; DROP TABLE "+name); err != nil {
				return err
			}
		}
		if _, err = db.Exec(ctx, "ALTER TABLE "+name+"_new RENAME TO "+name); err != nil {
			return err
		}
	}
	// Older clients built the index outside migrations. Reuse it unless an
	// event table rebuild dropped a trigger or the tokenizer was different.
	var current bool
	if err := db.QueryRow(ctx, `
SELECT COALESCE(MAX(version), 0) = 1 AND
	(SELECT count(*) FROM sqlite_master WHERE name IN
		('crychic_search', 'crychic_search_insert', 'crychic_search_decrypted', 'crychic_search_delete')) = 4
FROM crychic_search_version`).Scan(&current); err != nil {
		return err
	}
	if !current {
		if _, err := db.Exec(ctx, `
DROP TRIGGER IF EXISTS crychic_search_insert;
DROP TRIGGER IF EXISTS crychic_search_decrypted;
DROP TRIGGER IF EXISTS crychic_search_delete;
DROP TABLE IF EXISTS crychic_search;
CREATE VIRTUAL TABLE IF NOT EXISTS crychic_search USING fts5 (
	body,
	tokenize='porter unicode61 remove_diacritics 2',
	content='',
	contentless_delete=1,
	detail=full
);

CREATE TRIGGER IF NOT EXISTS crychic_search_insert
	AFTER INSERT ON event
	WHEN COALESCE(NEW.decrypted_type, NEW.type) IN ('m.room.message', 'm.sticker')
		AND NEW.state_key IS NULL
		AND crychic_search_text(COALESCE(NEW.decrypted, NEW.content) ->> '$.body') <> ''
BEGIN
	INSERT INTO crychic_search(rowid, body)
	VALUES (NEW.rowid, crychic_search_text(COALESCE(NEW.decrypted, NEW.content) ->> '$.body'));
END;

CREATE TRIGGER IF NOT EXISTS crychic_search_decrypted
	AFTER UPDATE ON event
	WHEN NEW.type = 'm.room.encrypted'
		AND OLD.decrypted IS NULL
		AND OLD.decrypted_type IS NULL
		AND NEW.decrypted_type IN ('m.room.message', 'm.sticker')
		AND NEW.state_key IS NULL
		AND crychic_search_text(NEW.decrypted ->> '$.body') <> ''
BEGIN
	INSERT INTO crychic_search(rowid, body)
	VALUES (NEW.rowid, crychic_search_text(NEW.decrypted ->> '$.body'));
END;

CREATE TRIGGER IF NOT EXISTS crychic_search_delete
	AFTER DELETE ON event
	WHEN COALESCE(OLD.decrypted_type, OLD.type) IN ('m.room.message', 'm.sticker')
		AND OLD.state_key IS NULL
BEGIN
	DELETE FROM crychic_search WHERE rowid = OLD.rowid;
END;
INSERT INTO crychic_search(rowid, body)
SELECT rowid, text FROM (
	SELECT rowid, crychic_search_text(COALESCE(decrypted, content) ->> '$.body') AS text
	FROM event
	WHERE COALESCE(decrypted_type, type) IN ('m.room.message', 'm.sticker')
		AND state_key IS NULL
) WHERE text <> '';`); err != nil {
			return err
		}
	}
	_, err := db.Exec(ctx, "DROP TABLE IF EXISTS crychic_search_version")
	return err
})
