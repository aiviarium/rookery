-- The data layer's own records: the declared collections, the change feed,
-- history, sequences, idempotency, space kinds, and the entity index.
CREATE TABLE app_schemas (
    app         TEXT PRIMARY KEY,
    collections TEXT NOT NULL,
    installed   INTEGER NOT NULL DEFAULT 1,
    updated_at  INTEGER NOT NULL
);
CREATE TABLE change_counter (
    singleton     INTEGER PRIMARY KEY CHECK (singleton = 1),
    seq           INTEGER NOT NULL DEFAULT 0,
    trimmed_through INTEGER NOT NULL DEFAULT 0
);
INSERT INTO change_counter (singleton, seq, trimmed_through) VALUES (1, 0, 0);
CREATE TABLE changes (
    seq        INTEGER PRIMARY KEY,
    app        TEXT NOT NULL,
    collection TEXT NOT NULL,
    id         BLOB NOT NULL,
    op         TEXT NOT NULL,
    rev        INTEGER NOT NULL,
    space_id   BLOB,
    user_id    BLOB,
    by         TEXT NOT NULL,
    at         INTEGER NOT NULL DEFAULT (CAST(unixepoch('subsec') * 1000000 AS INTEGER))
);
CREATE INDEX changes_app ON changes (app, collection, seq);
CREATE TABLE history (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    app        TEXT NOT NULL,
    collection TEXT NOT NULL,
    row_id     BLOB NOT NULL,
    rev        INTEGER NOT NULL,
    op         TEXT NOT NULL,
    changes    TEXT NOT NULL,
    principal  TEXT NOT NULL,
    at         INTEGER NOT NULL DEFAULT (CAST(unixepoch('subsec') * 1000000 AS INTEGER))
);
CREATE INDEX history_row ON history (app, collection, row_id, id DESC);
CREATE TABLE idempotency (
    scope        TEXT NOT NULL,
    key          TEXT NOT NULL,
    request_hash TEXT NOT NULL,
    response     TEXT NOT NULL,
    created_at   INTEGER NOT NULL DEFAULT (CAST(unixepoch('subsec') * 1000000 AS INTEGER)),
    expires_at   INTEGER NOT NULL,
    PRIMARY KEY (scope, key)
);
CREATE TABLE sequences (
    app        TEXT NOT NULL,
    collection TEXT NOT NULL,
    field      TEXT NOT NULL,
    scope_key  TEXT NOT NULL DEFAULT '',
    value      INTEGER NOT NULL,
    PRIMARY KEY (app, collection, field, scope_key)
);
CREATE TABLE space_kinds (
    app         TEXT NOT NULL,
    kind        TEXT NOT NULL,
    label       TEXT NOT NULL,
    description TEXT,
    PRIMARY KEY (app, kind)
);
CREATE TABLE entities (
    scheme     TEXT NOT NULL,
    id         TEXT NOT NULL,
    uri        TEXT NOT NULL UNIQUE,
    namespace  TEXT NOT NULL,
    title      TEXT NOT NULL DEFAULT '',
    subtitle   TEXT,
    icon       TEXT,
    space_id   BLOB,
    parent     TEXT,
    private    INTEGER NOT NULL DEFAULT 0,
    owner      TEXT,
    search_text TEXT NOT NULL DEFAULT '',
    updated_at INTEGER NOT NULL,
    PRIMARY KEY (scheme, id)
);
CREATE TABLE refs (
    src        TEXT NOT NULL,
    field      TEXT NOT NULL,
    dst        TEXT NOT NULL,
    created_at INTEGER NOT NULL DEFAULT (CAST(unixepoch('subsec') * 1000000 AS INTEGER)),
    PRIMARY KEY (src, field, dst)
);
CREATE INDEX refs_dst ON refs (dst);
CREATE TABLE entity_aliases (
    uri        TEXT PRIMARY KEY,
    target     TEXT NOT NULL,
    namespace  TEXT NOT NULL,
    created_at INTEGER NOT NULL DEFAULT (CAST(unixepoch('subsec') * 1000000 AS INTEGER))
);
INSERT INTO space_kinds (app, kind, label, description) VALUES
  ('rookery', 'team', 'Team', 'People who work together, and the projects they share.'),
  ('rookery', 'project', 'Project', 'A piece of work with its own members, settings and data.');
CREATE VIRTUAL TABLE entities_fts USING fts5(uri UNINDEXED, title, subtitle, text, tokenize='unicode61');
