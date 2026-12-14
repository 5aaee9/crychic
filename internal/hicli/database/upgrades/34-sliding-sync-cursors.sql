-- v34 (compatible with v10+): Store sliding sync cursors
ALTER TABLE account ADD COLUMN sliding_pos TEXT NOT NULL DEFAULT '';
ALTER TABLE account ADD COLUMN sliding_to_device_since TEXT NOT NULL DEFAULT '';
