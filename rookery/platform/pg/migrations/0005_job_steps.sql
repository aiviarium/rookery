-- A job's steps, by attempt, and the step each log line belongs to.

CREATE TABLE magpie.job_steps (
    job_id uuid NOT NULL REFERENCES magpie.jobs (id) ON DELETE CASCADE,
    step_id text NOT NULL,
    ordinal integer NOT NULL,
    name text NOT NULL,
    state text NOT NULL CHECK (state IN ('pending', 'running', 'succeeded', 'failed', 'skipped')),
    summary text DEFAULT '' NOT NULL,
    started_at timestamp with time zone,
    ended_at timestamp with time zone,
    PRIMARY KEY (job_id, step_id)
);

ALTER TABLE magpie.job_log ADD COLUMN step text;
