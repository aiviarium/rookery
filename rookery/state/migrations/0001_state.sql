-- Rookery's own state: hosts, what the hub's document is computed from
-- (hub links and grants), the Nebula mesh, jobs and their log, stored
-- values, sealed secrets, grants on resources, the audit record and the
-- installed plugins. Times are UTC Unix microseconds, ids are 16 bytes,
-- values are JSON text (internal/dyn) and booleans are 0 or 1.

CREATE TABLE hosts (
    id               BLOB NOT NULL PRIMARY KEY CHECK (length(id) = 16),
    name             TEXT NOT NULL UNIQUE CHECK (name <> ''),
    type             TEXT NOT NULL CHECK (type IN ('managed', 'nest', 'workstation')),
    labels           TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(labels)),
    profile_revision INTEGER NOT NULL DEFAULT 0,
    created_at       INTEGER NOT NULL DEFAULT (CAST(unixepoch('subsec') * 1000000 AS INTEGER)),
    last_seen_at     INTEGER
) STRICT;

CREATE TABLE hub_links (
    node        TEXT NOT NULL PRIMARY KEY,
    secret_name TEXT NOT NULL UNIQUE,
    credential  BLOB NOT NULL,
    created_at  INTEGER NOT NULL DEFAULT (CAST(unixepoch('subsec') * 1000000 AS INTEGER))
) STRICT;

CREATE TABLE hub_grants (
    principal TEXT NOT NULL,
    facet     TEXT NOT NULL,
    level     TEXT NOT NULL CHECK (level IN ('view', 'use', 'manage')),
    PRIMARY KEY (principal, facet)
) STRICT;

-- The Nebula mesh: overlay addresses Rookery allocated, the certificates
-- it signed and revoked, and one-time invites. An address is the bytes of
-- its netip.Addr, so it sorts numerically within a family.

CREATE TABLE mesh_addresses (
    address    BLOB NOT NULL PRIMARY KEY CHECK (length(address) IN (4, 16)),
    owner_kind TEXT NOT NULL CHECK (owner_kind IN ('infra', 'host', 'machine', 'invite')),
    owner_id   TEXT NOT NULL CHECK (owner_id <> ''),
    created_at INTEGER NOT NULL DEFAULT (CAST(unixepoch('subsec') * 1000000 AS INTEGER)),
    UNIQUE (owner_kind, owner_id)
) STRICT;

CREATE TABLE mesh_certificates (
    fingerprint TEXT NOT NULL PRIMARY KEY,
    owner_kind  TEXT NOT NULL CHECK (owner_kind IN ('infra', 'host', 'machine', 'invite')),
    owner_id    TEXT NOT NULL,
    principal   TEXT NOT NULL DEFAULT '',
    name        TEXT NOT NULL DEFAULT '',
    address     BLOB NOT NULL CHECK (length(address) IN (4, 16)),
    groups      TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(groups)),
    ca          TEXT NOT NULL DEFAULT '',
    not_before  INTEGER NOT NULL,
    not_after   INTEGER NOT NULL,
    revoked_at  INTEGER,
    revoked_by  TEXT NOT NULL DEFAULT '',
    reason      TEXT NOT NULL DEFAULT ''
) STRICT;
CREATE INDEX mesh_certificates_owner ON mesh_certificates (owner_kind, owner_id, not_before DESC);
CREATE INDEX mesh_certificates_principal ON mesh_certificates (principal) WHERE principal <> '';
CREATE INDEX mesh_certificates_revoked ON mesh_certificates (not_after) WHERE revoked_at IS NOT NULL;

CREATE TABLE mesh_invites (
    id          BLOB NOT NULL PRIMARY KEY CHECK (length(id) = 16),
    token_hash  BLOB NOT NULL UNIQUE,
    kind        TEXT NOT NULL CHECK (kind IN ('person', 'host')),
    label       TEXT NOT NULL DEFAULT '',
    host        BLOB CHECK (host IS NULL OR length(host) = 16),
    created_at  INTEGER NOT NULL DEFAULT (CAST(unixepoch('subsec') * 1000000 AS INTEGER)),
    created_by  TEXT NOT NULL DEFAULT '',
    expires_at  INTEGER NOT NULL,
    uses        INTEGER NOT NULL CHECK (uses >= 0),
    fingerprint TEXT NOT NULL DEFAULT ''
) STRICT;

-- Jobs and their log.

CREATE TABLE jobs (
    id               BLOB NOT NULL PRIMARY KEY CHECK (length(id) = 16),
    kind             TEXT NOT NULL,
    subject          TEXT,
    params           TEXT NOT NULL DEFAULT '{}',
    state            TEXT NOT NULL CHECK (state IN ('queued', 'running', 'succeeded', 'failed', 'cancelled')),
    attempt          INTEGER NOT NULL DEFAULT 0,
    max_attempts     INTEGER NOT NULL CHECK (max_attempts BETWEEN 1 AND 100),
    run_after        INTEGER NOT NULL DEFAULT (CAST(unixepoch('subsec') * 1000000 AS INTEGER)),
    -- Goes up with each claim; a worker's every write names it.
    fence            INTEGER NOT NULL DEFAULT 0,
    claimed_by       TEXT,
    claimed_until    INTEGER,
    cancel_requested INTEGER NOT NULL DEFAULT 0 CHECK (cancel_requested IN (0, 1)),
    progress         TEXT,
    result           TEXT,
    failure          TEXT,
    log_size         INTEGER NOT NULL DEFAULT 0,
    idempotency_key  TEXT,
    created_by       TEXT NOT NULL,
    parent           BLOB CHECK (parent IS NULL OR length(parent) = 16),
    created_at       INTEGER NOT NULL DEFAULT (CAST(unixepoch('subsec') * 1000000 AS INTEGER)),
    started_at       INTEGER,
    finished_at      INTEGER
) STRICT;

CREATE UNIQUE INDEX jobs_idempotency ON jobs (kind, idempotency_key) WHERE idempotency_key IS NOT NULL;
CREATE INDEX jobs_ready ON jobs (run_after, id) WHERE state = 'queued';
CREATE INDEX jobs_running ON jobs (claimed_until) WHERE state = 'running';
CREATE INDEX jobs_subject ON jobs (subject, id DESC) WHERE subject IS NOT NULL;
CREATE INDEX jobs_parent ON jobs (parent) WHERE parent IS NOT NULL;

CREATE TABLE job_log (
    job_id  BLOB NOT NULL REFERENCES jobs (id) ON DELETE CASCADE,
    seq     INTEGER NOT NULL,
    at      INTEGER NOT NULL DEFAULT (CAST(unixepoch('subsec') * 1000000 AS INTEGER)),
    attempt INTEGER NOT NULL,
    level   TEXT NOT NULL CHECK (level IN ('debug', 'info', 'warn', 'error')),
    text    TEXT NOT NULL,
    fields  TEXT,
    PRIMARY KEY (job_id, seq)
) STRICT;

-- Stored values. Rookery keeps global ones alone: the owner is always ''.
CREATE TABLE storage (
    namespace  TEXT NOT NULL,
    scope      TEXT NOT NULL CHECK (scope = 'global'),
    owner      TEXT NOT NULL,
    key        TEXT NOT NULL,
    value      TEXT NOT NULL,
    revision   INTEGER NOT NULL,
    updated_at INTEGER NOT NULL DEFAULT (CAST(unixepoch('subsec') * 1000000 AS INTEGER)),
    PRIMARY KEY (namespace, scope, owner, key)
) STRICT;

-- A namespace's secrets: owner '' for the namespace's own, a principal for
-- a person's.
CREATE TABLE secrets (
    namespace  TEXT NOT NULL CHECK (namespace <> ''),
    owner      TEXT NOT NULL,
    name       TEXT NOT NULL CHECK (name <> ''),
    sealed     BLOB NOT NULL,
    updated_by TEXT NOT NULL,
    updated_at INTEGER NOT NULL DEFAULT (CAST(unixepoch('subsec') * 1000000 AS INTEGER)),
    PRIMARY KEY (namespace, owner, name)
) STRICT;

-- Grants on resource URIs. Levels: 1 view, 2 use, 3 manage. Rookery's
-- resources are not inside one another: there is no table of parents.
CREATE TABLE grants (
    resource   TEXT NOT NULL,
    principal  TEXT NOT NULL,
    level      INTEGER NOT NULL CHECK (level BETWEEN 1 AND 3),
    created_by TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL DEFAULT (CAST(unixepoch('subsec') * 1000000 AS INTEGER)),
    PRIMARY KEY (resource, principal)
) STRICT;
CREATE INDEX grants_principal ON grants (principal);

CREATE TABLE owners (
    resource  TEXT NOT NULL PRIMARY KEY,
    principal TEXT NOT NULL
) STRICT;

-- The audit record. AUTOINCREMENT keeps a seq from ever being used twice.
CREATE TABLE audit (
    seq     INTEGER PRIMARY KEY AUTOINCREMENT,
    at      INTEGER NOT NULL DEFAULT (CAST(unixepoch('subsec') * 1000000 AS INTEGER)),
    actor   TEXT NOT NULL,
    via     TEXT,
    action  TEXT NOT NULL,
    subject TEXT,
    details TEXT NOT NULL DEFAULT '{}',
    outcome TEXT
) STRICT;
CREATE INDEX audit_action ON audit (action, seq DESC);
CREATE INDEX audit_subject ON audit (subject, seq DESC) WHERE subject IS NOT NULL;

-- Installed plugins: one record each, with the manifest and the definition
-- it was evaluated to and accepted with.
CREATE TABLE plugins (
    id            TEXT NOT NULL PRIMARY KEY,
    source        TEXT NOT NULL DEFAULT '',
    source_commit TEXT NOT NULL DEFAULT '',
    version       TEXT NOT NULL,
    manifest      BLOB NOT NULL,
    definition    BLOB NOT NULL,
    dir           TEXT NOT NULL DEFAULT '',
    enabled       INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
    problem       TEXT NOT NULL DEFAULT '',
    installed_at  INTEGER NOT NULL DEFAULT (CAST(unixepoch('subsec') * 1000000 AS INTEGER)),
    updated_at    INTEGER NOT NULL DEFAULT (CAST(unixepoch('subsec') * 1000000 AS INTEGER))
) STRICT;

-- Every canonical interface document an installed plugin has brought
-- across its versions, kept until it is uninstalled. seq is the order they
-- came in, taken as the greatest plus one inside the transaction.
CREATE TABLE plugin_interfaces (
    plugin   TEXT NOT NULL REFERENCES plugins (id) ON DELETE CASCADE,
    digest   BLOB NOT NULL,
    document BLOB NOT NULL,
    seq      INTEGER NOT NULL UNIQUE,
    added_at INTEGER NOT NULL DEFAULT (CAST(unixepoch('subsec') * 1000000 AS INTEGER)),
    PRIMARY KEY (plugin, digest)
) STRICT;

-- Ed25519 keys of the Web Profile, sealed: "root", made at the first
-- start, and "plugin:<id>", each plugin's publisher key.
CREATE TABLE web_keys (
    name       TEXT NOT NULL PRIMARY KEY,
    sealed     BLOB NOT NULL,
    created_at INTEGER NOT NULL DEFAULT (CAST(unixepoch('subsec') * 1000000 AS INTEGER))
) STRICT;
