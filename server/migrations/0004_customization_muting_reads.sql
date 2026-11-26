-- 0004: project customisation, timed/scoped silences, read state, event tags,
-- explicit de-duplication keys, durable push delivery, per-fingerprint push
-- cooldowns and tag styles.
-- Additive only: every new column has a default or is nullable, so an existing
-- populated boop.db migrates without rewriting or rejecting its rows.

ALTER TABLE projects ADD COLUMN color TEXT NOT NULL DEFAULT '';
ALTER TABLE projects ADD COLUMN tags_json TEXT NOT NULL DEFAULT '[]';
ALTER TABLE projects ADD COLUMN push_sound TEXT NOT NULL DEFAULT 'default';
ALTER TABLE projects ADD COLUMN interruption_level TEXT NOT NULL DEFAULT 'auto';
ALTER TABLE projects ADD COLUMN cooldown_seconds INTEGER NOT NULL DEFAULT 0;

ALTER TABLE silences ADD COLUMN match_mode TEXT NOT NULL DEFAULT 'exact';
ALTER TABLE silences ADD COLUMN expires_at TEXT;
CREATE INDEX silences_expires_at ON silences(expires_at);

ALTER TABLE events ADD COLUMN read_at TEXT;
ALTER TABLE events ADD COLUMN tags_json TEXT NOT NULL DEFAULT '{}';
ALTER TABLE events ADD COLUMN suppressed_reason TEXT NOT NULL DEFAULT '';
-- 1 while a stored event still waits for its push decision or delivery. It is
-- set in the same transaction as the insert and cleared once the push is done
-- or suppressed, so a restart resumes pushes that were cut short.
ALTER TABLE events ADD COLUMN delivery_pending INTEGER NOT NULL DEFAULT 0;
CREATE INDEX events_delivery_pending ON events(created_at) WHERE delivery_pending = 1;
CREATE INDEX events_read_at ON events(read_at);
CREATE INDEX events_type ON events(type);
-- Non-unique on purpose: v1.3 databases may already hold repeated external_ids.
CREATE INDEX events_project_external_id ON events(project_id, external_id) WHERE external_id IS NOT NULL;

-- Events stored before read state existed were already seen (and pushed);
-- mark them read so upgrading does not light up a badge with the whole history.
UPDATE events SET read_at = created_at WHERE read_at IS NULL;

-- Silenced events record their reason in the new column too.
UPDATE events SET suppressed_reason = 'silence' WHERE silence_id IS NOT NULL;

-- Explicit de-duplication keys only: Sentry event ids (sentry:...), Play
-- Console keys (play:...) and native events that opt in with "dedupe": true or
-- an Idempotency-Key header. A bare external_id is a reference, not a key, so
-- historical external_ids are not copied here.
CREATE TABLE event_dedupe (
    project_id  TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    dedupe_key  TEXT NOT NULL,
    event_id    TEXT NOT NULL REFERENCES events(id) ON DELETE CASCADE,
    created_at  TEXT NOT NULL,
    PRIMARY KEY (project_id, dedupe_key)
);
CREATE INDEX event_dedupe_event_id ON event_dedupe(event_id);

CREATE TABLE push_cooldowns (
    project_id     TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    fingerprint    TEXT NOT NULL,
    last_pushed_at TEXT NOT NULL,
    last_level     TEXT NOT NULL DEFAULT '',
    -- The event that claimed the slot: a resumed delivery of the same event
    -- re-claims it instead of being cooled down by itself.
    last_event_id  TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (project_id, fingerprint)
);

CREATE TABLE tag_styles (
    id         TEXT PRIMARY KEY,
    tag_key    TEXT NOT NULL,
    tag_value  TEXT NOT NULL DEFAULT '',
    color      TEXT NOT NULL,
    label      TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    UNIQUE (tag_key, tag_value)
);
