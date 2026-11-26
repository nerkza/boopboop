-- 0005: Google Play Console integration. One row per Android app (package)
-- routed into a Boop project. Credentials are never stored here: the service
-- account and webhook secrets come from the environment only.
-- Additive only: a new table, so an existing boop.db migrates unchanged.

CREATE TABLE play_console_apps (
    id                    TEXT PRIMARY KEY,
    project_id            TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    package_name          TEXT NOT NULL UNIQUE,
    app_name              TEXT NOT NULL,
    enabled               INTEGER NOT NULL DEFAULT 1,
    rtdn_enabled          INTEGER NOT NULL DEFAULT 1,
    reviews_enabled       INTEGER NOT NULL DEFAULT 1,
    -- Off by default: reading tracks opens an edit, and Google Play allows one
    -- active edit per app per API user, so a shared CI service account would
    -- lose its open publishing edit.
    tracks_enabled        INTEGER NOT NULL DEFAULT 0,
    reports_enabled       INTEGER NOT NULL DEFAULT 1,
    gcs_bucket            TEXT NOT NULL DEFAULT '',
    poll_interval_minutes INTEGER NOT NULL DEFAULT 15,
    reviews_state_json    TEXT NOT NULL DEFAULT '{}',
    tracks_snapshot_json  TEXT NOT NULL DEFAULT '',
    -- Incremented on every track transition; paired with tracks_baseline_id in
    -- the release event dedupe key so repeated states alert again and a
    -- recreated or retargeted app never collides with retained events.
    tracks_snapshot_rev   INTEGER NOT NULL DEFAULT 0,
    tracks_baseline_id    TEXT NOT NULL DEFAULT '',
    last_report_date      TEXT NOT NULL DEFAULT '',
    last_polled_at        TEXT,
    last_error            TEXT NOT NULL DEFAULT '',
    created_at            TEXT NOT NULL,
    updated_at            TEXT NOT NULL
);
CREATE INDEX play_console_apps_project_id ON play_console_apps(project_id);
