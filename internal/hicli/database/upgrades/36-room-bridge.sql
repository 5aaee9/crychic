-- v36 (compatible with v36+): Store room bridge info
ALTER TABLE room ADD COLUMN bridge TEXT;
UPDATE room SET bridge = (
	SELECT event.content
	FROM current_state
	INNER JOIN event ON event.rowid = current_state.event_rowid
	WHERE current_state.room_id = room.room_id
	  AND current_state.event_type IN ('m.bridge', 'uk.half-shot.bridge')
	ORDER BY current_state.event_type = 'm.bridge' DESC
	LIMIT 1
);
