-- The sources: repositories, their spaces' source lists, statuses, actions
-- and runs, the timeline, and change requests with their reviews and
-- comments (package sqlite/sources). Arrays and JSON are TEXT.

CREATE TABLE repositories (
    id          BLOB PRIMARY KEY,
    name        TEXT NOT NULL,
    space_id    BLOB,
    provider    TEXT NOT NULL,
    locator     TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    created_at  INTEGER NOT NULL,
    created_by  TEXT NOT NULL,
    last_change INTEGER NOT NULL DEFAULT 0,
    UNIQUE (provider, locator)
);
CREATE INDEX repositories_space ON repositories (space_id);

CREATE TABLE change_requests (
    id              BLOB PRIMARY KEY,
    repository      BLOB NOT NULL REFERENCES repositories (id) ON DELETE CASCADE,
    number          INTEGER NOT NULL,
    title           TEXT NOT NULL,
    description     TEXT NOT NULL DEFAULT '',
    author          TEXT NOT NULL,
    source          TEXT NOT NULL,
    target          TEXT NOT NULL,
    source_revision TEXT,
    state           TEXT NOT NULL,
    category        TEXT NOT NULL CHECK (category IN ('open', 'merged', 'closed')),
    draft           INTEGER NOT NULL DEFAULT 0,
    external_system TEXT,
    external_id     TEXT,
    external_url    TEXT,
    merged_revision TEXT,
    created_at      INTEGER NOT NULL,
    updated_at      INTEGER NOT NULL,
    closed_at       INTEGER,
    UNIQUE (repository, number),
    UNIQUE (repository, external_system, external_id)
);
CREATE INDEX change_requests_by_update ON change_requests (repository, updated_at DESC, id);

CREATE TABLE change_reviewers (
    change    BLOB NOT NULL REFERENCES change_requests (id) ON DELETE CASCADE,
    principal TEXT NOT NULL,
    requested INTEGER NOT NULL DEFAULT 0,
    verdict   TEXT CHECK (verdict IS NULL OR verdict IN ('approved', 'changesRequested', 'commented')),
    at        INTEGER,
    PRIMARY KEY (change, principal)
);
CREATE INDEX change_reviewers_principal ON change_reviewers (principal);

CREATE TABLE change_comments (
    id         BLOB PRIMARY KEY,
    change     BLOB NOT NULL REFERENCES change_requests (id) ON DELETE CASCADE,
    author     TEXT NOT NULL,
    body       TEXT NOT NULL,
    path       TEXT,
    line       INTEGER,
    revision   TEXT,
    verdict    TEXT,
    created_at INTEGER NOT NULL
);
CREATE INDEX change_comments_change ON change_comments (change, created_at);

CREATE TABLE space_sources (
    id            BLOB PRIMARY KEY,
    space_id      BLOB NOT NULL REFERENCES spaces (id) ON DELETE CASCADE,
    kind          TEXT NOT NULL CHECK (kind IN ('repository', 'folder', 'document')),
    label         TEXT CHECK (label IS NULL OR label <> ''),
    repository_id BLOB REFERENCES repositories (id) ON DELETE CASCADE,
    facet         TEXT,
    path          TEXT,
    uri           TEXT,
    position      INTEGER NOT NULL,
    created_at    INTEGER NOT NULL,
    created_by    TEXT NOT NULL,
    CHECK ((kind = 'repository') = (repository_id IS NOT NULL)),
    CHECK ((kind = 'folder') = (facet IS NOT NULL AND path IS NOT NULL)),
    CHECK ((kind = 'document') = (uri IS NOT NULL))
);
CREATE UNIQUE INDEX space_sources_document ON space_sources (space_id, uri) WHERE uri IS NOT NULL;
CREATE UNIQUE INDEX space_sources_folder ON space_sources (space_id, facet, path) WHERE facet IS NOT NULL;
CREATE INDEX space_sources_order ON space_sources (space_id, position);
CREATE UNIQUE INDEX space_sources_repository ON space_sources (space_id, repository_id) WHERE repository_id IS NOT NULL;

CREATE TABLE source_statuses (
    repository BLOB NOT NULL REFERENCES repositories (id) ON DELETE CASCADE,
    target_key TEXT NOT NULL,
    kind       TEXT NOT NULL,
    ref        TEXT,
    change     BLOB REFERENCES change_requests (id) ON DELETE CASCADE,
    namespace  TEXT NOT NULL,
    name       TEXT NOT NULL,
    state      TEXT NOT NULL,
    summary    TEXT NOT NULL,
    details_url TEXT,
    log        TEXT,
    data       TEXT,
    by         TEXT NOT NULL,
    at         INTEGER NOT NULL,
    PRIMARY KEY (repository, target_key, namespace, name)
);

CREATE TABLE source_actions (
    namespace    TEXT NOT NULL,
    id           TEXT NOT NULL,
    label        TEXT NOT NULL,
    help         TEXT,
    applies_to   TEXT NOT NULL,
    repositories TEXT NOT NULL DEFAULT '[]',
    categories   TEXT NOT NULL DEFAULT '[]',
    abilities    TEXT NOT NULL DEFAULT '[]',
    form         TEXT NOT NULL DEFAULT '[]',
    confirm      TEXT,
    grp          TEXT,
    updated_at   INTEGER NOT NULL,
    PRIMARY KEY (namespace, id)
);

CREATE TABLE source_invocations (
    id         BLOB PRIMARY KEY,
    namespace  TEXT NOT NULL,
    action     TEXT NOT NULL,
    repository BLOB NOT NULL REFERENCES repositories (id) ON DELETE CASCADE,
    kind       TEXT NOT NULL,
    ref        TEXT,
    change     BLOB REFERENCES change_requests (id) ON DELETE CASCADE,
    input      TEXT NOT NULL,
    by         TEXT NOT NULL,
    state      TEXT NOT NULL DEFAULT 'pending' CHECK (state IN ('pending', 'succeeded', 'failed')),
    message    TEXT,
    at         INTEGER NOT NULL,
    resolved_at INTEGER
);
CREATE INDEX source_invocations_pending ON source_invocations (namespace, at) WHERE state = 'pending';

CREATE TABLE source_events (
    seq        INTEGER PRIMARY KEY AUTOINCREMENT,
    repository BLOB NOT NULL REFERENCES repositories (id) ON DELETE CASCADE,
    kind       TEXT NOT NULL,
    ref        TEXT,
    change     BLOB REFERENCES change_requests (id) ON DELETE CASCADE,
    event      TEXT NOT NULL,
    namespace  TEXT NOT NULL,
    actor      TEXT NOT NULL,
    summary    TEXT NOT NULL,
    link       TEXT,
    data       TEXT,
    at         INTEGER NOT NULL
);
CREATE INDEX source_events_change ON source_events (change, seq) WHERE change IS NOT NULL;
CREATE INDEX source_events_repository ON source_events (repository, seq);
