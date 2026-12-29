-- 0007: v2.1 grouping and project logos.
-- events.group_key is what grouped listings collapse on. The server sets it on
-- insert to the first non-empty of: the sender's group_key, the fingerprint,
-- or source|type|title. Existing rows are backfilled with the last two rules.
-- project_logos holds one uploaded PNG or JPEG per project.
-- Additive only: preserves existing 0006 databases cleanly.

ALTER TABLE events ADD COLUMN group_key TEXT NOT NULL DEFAULT '';
UPDATE events SET group_key = CASE WHEN fingerprint <> '' THEN fingerprint ELSE source || '|' || type || '|' || title END;
CREATE INDEX events_group_key ON events(project_id, group_key, created_at);

CREATE TABLE project_logos (
    project_id   TEXT PRIMARY KEY REFERENCES projects(id) ON DELETE CASCADE,
    content_type TEXT NOT NULL,
    data         BLOB NOT NULL,
    version      TEXT NOT NULL,
    updated_at   TEXT NOT NULL
);
