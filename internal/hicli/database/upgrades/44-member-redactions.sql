-- v44 (compatible with v44+): Redact events by the kick or ban that ended the sender's stay
CREATE INDEX IF NOT EXISTS event_member_idx ON event (room_id, state_key, timestamp) WHERE type = 'm.room.member';

UPDATE event
SET redacted_by = unsigned -> 'redacted_because' ->> 'event_id'
WHERE redacted_by IS NULL
  AND unsigned -> 'redacted_because' ->> 'type' = 'm.room.member';
