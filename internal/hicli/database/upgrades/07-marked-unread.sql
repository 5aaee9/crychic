-- v7 (compatible with v7+): Add room column for marking unread
ALTER TABLE room ADD COLUMN marked_unread INTEGER NOT NULL DEFAULT false;
