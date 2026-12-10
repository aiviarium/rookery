-- The apps' own records and declarations, and the spaces settings resolve
-- through (package sqlite/apps and sqlite/settings).

CREATE TABLE apps (
    namespace   TEXT PRIMARY KEY,
    version     TEXT NOT NULL,
    declared_by TEXT NOT NULL,
    declared_at INTEGER NOT NULL
);

CREATE TABLE spaces (
    id          BLOB PRIMARY KEY,
    slug        TEXT NOT NULL,
    name        TEXT NOT NULL,
    kind        TEXT NOT NULL,
    owner       TEXT NOT NULL,
    personal    INTEGER NOT NULL DEFAULT 0,
    created_at  INTEGER NOT NULL DEFAULT (CAST(unixepoch('subsec') * 1000000 AS INTEGER)),
    updated_at  INTEGER NOT NULL DEFAULT (CAST(unixepoch('subsec') * 1000000 AS INTEGER)),
    parent      BLOB,
    description TEXT NOT NULL DEFAULT '',
    archived    INTEGER NOT NULL DEFAULT 0,
    key         TEXT,
    CHECK (slug <> ''),
    CHECK (parent IS NULL OR parent <> id)
);
CREATE UNIQUE INDEX spaces_personal ON spaces (owner) WHERE personal;
CREATE UNIQUE INDEX spaces_slug ON spaces (slug);
CREATE UNIQUE INDEX spaces_key ON spaces (key) WHERE key IS NOT NULL;

CREATE TABLE setting_decls (
    namespace TEXT NOT NULL,
    key       TEXT NOT NULL,
    decl      BLOB NOT NULL,
    PRIMARY KEY (namespace, key)
);

CREATE TABLE setting_values (
    namespace  TEXT NOT NULL,
    key        TEXT NOT NULL,
    scope      TEXT NOT NULL CHECK (scope IN ('default', 'global', 'space', 'user', 'member')),
    subject    TEXT NOT NULL DEFAULT '',
    value      BLOB,
    sealed     BLOB,
    locked     INTEGER NOT NULL DEFAULT 0,
    updated_by TEXT NOT NULL,
    updated_at INTEGER NOT NULL,
    PRIMARY KEY (namespace, key, scope, subject),
    CHECK ((value IS NULL) <> (sealed IS NULL)),
    CHECK ((NOT locked) OR scope IN ('default', 'global', 'space')),
    CHECK ((scope IN ('default', 'global')) = (subject = ''))
);
