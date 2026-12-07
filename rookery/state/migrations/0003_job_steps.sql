-- A job's steps, by attempt, and the step each log line belongs to.

CREATE TABLE job_steps (
    job_id     BLOB NOT NULL REFERENCES jobs (id) ON DELETE CASCADE,
    step_id    TEXT NOT NULL,
    ordinal    INTEGER NOT NULL,
    name       TEXT NOT NULL,
    state      TEXT NOT NULL CHECK (state IN ('pending', 'running', 'succeeded', 'failed', 'skipped')),
    summary    TEXT NOT NULL DEFAULT '',
    started_at INTEGER,
    ended_at   INTEGER,
    PRIMARY KEY (job_id, step_id)
) STRICT;

ALTER TABLE job_log ADD COLUMN step TEXT;
