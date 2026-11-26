-- 0006: track recent daily Play Console sales baselines (digest + revision)
-- per app so late transactions, refunds and zero-order corrections within the
-- 14-day reconciliation window emit play.sales_update alerts.
-- play_sales_revisions records trusted, unredacted reconciliation intents
-- scoped to (project_id, package_name, report_date, revision) — matching the
-- lifetime of event_dedupe — so app delete/recreate and payload redaction
-- never lose or spoof a committed revision.
-- Additive only: preserves existing 0005 databases cleanly.

ALTER TABLE play_console_apps ADD COLUMN report_sales_state_json TEXT NOT NULL DEFAULT '{}';

CREATE TABLE play_sales_revisions (
    project_id   TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    package_name TEXT NOT NULL,
    report_date  TEXT NOT NULL,
    revision     INTEGER NOT NULL,
    digest       TEXT NOT NULL,
    dedupe_key   TEXT NOT NULL,
    PRIMARY KEY (project_id, package_name, report_date, revision)
);
CREATE INDEX play_sales_revisions_lookup ON play_sales_revisions(project_id, package_name, report_date, revision DESC);
