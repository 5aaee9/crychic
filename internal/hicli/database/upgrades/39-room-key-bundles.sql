-- v39 (compatible with v39+): Pending room history and accepted invitations
CREATE TABLE IF NOT EXISTS pending_room_key_bundle (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    room_id TEXT NOT NULL,
    sender TEXT NOT NULL,
    sender_key TEXT NOT NULL,
    file BLOB NOT NULL,
    received_at INTEGER NOT NULL,
    UNIQUE (room_id, sender)
) STRICT;

CREATE TABLE IF NOT EXISTS accepted_room_invite (
    room_id TEXT PRIMARY KEY,
    sender TEXT NOT NULL,
    joined_at INTEGER NOT NULL
) STRICT;
