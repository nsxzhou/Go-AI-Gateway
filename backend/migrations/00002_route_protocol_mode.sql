-- +goose Up
ALTER TABLE routes
    ADD COLUMN protocol_mode TEXT NOT NULL DEFAULT 'dual'
    CHECK (protocol_mode IN ('chat_completions_only', 'responses_only', 'dual'));

UPDATE routes AS r
SET protocol_mode = c.protocol_mode
FROM channels AS c
WHERE r.channel_id = c.id;

ALTER TABLE channels
    DROP COLUMN protocol_mode;

-- +goose Down
ALTER TABLE channels
    ADD COLUMN protocol_mode TEXT NOT NULL DEFAULT 'dual'
    CHECK (protocol_mode IN ('chat_completions_only', 'responses_only', 'dual'));

UPDATE channels AS c
SET protocol_mode = COALESCE(
    (SELECT r.protocol_mode
     FROM routes AS r
     WHERE r.channel_id = c.id
     ORDER BY r.created_at ASC, r.id ASC
     LIMIT 1),
    'dual'
);

ALTER TABLE routes
    DROP COLUMN protocol_mode;
