-- The platform's own sign-in on SQLite: accounts, credentials, invites, browser
-- sessions, OAuth state and signing keys (package sqlite/signin). Secrets
-- are kept only as SHA-256 hashes; keys are sealed. Arrays are JSON.

CREATE TABLE accounts (
    id           BLOB PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    login        TEXT UNIQUE,
    role         TEXT NOT NULL CHECK (role IN ('admin', 'member')),
    active       INTEGER NOT NULL DEFAULT 0,
    created_at   INTEGER NOT NULL,
    last_sign_in INTEGER,
    failures     INTEGER NOT NULL DEFAULT 0,
    locked_until INTEGER
);

CREATE TABLE passwords (
    account    BLOB PRIMARY KEY REFERENCES accounts (id) ON DELETE CASCADE,
    hash       TEXT NOT NULL,
    created_at INTEGER NOT NULL,
    last_used  INTEGER
);

CREATE TABLE passkeys (
    id         BLOB PRIMARY KEY,
    account    BLOB NOT NULL REFERENCES accounts (id) ON DELETE CASCADE,
    name       TEXT NOT NULL,
    credential TEXT NOT NULL,
    created_at INTEGER NOT NULL,
    last_used  INTEGER
);
CREATE INDEX passkeys_account ON passkeys (account);

CREATE TABLE invites (
    hash       BLOB PRIMARY KEY,
    account    BLOB NOT NULL REFERENCES accounts (id) ON DELETE CASCADE,
    kind       TEXT NOT NULL CHECK (kind IN ('invite', 'reset', 'credential')),
    created_by TEXT NOT NULL,
    created_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL
);
CREATE INDEX invites_account ON invites (account);

CREATE TABLE signin_sessions (
    hash       BLOB PRIMARY KEY,
    account    BLOB NOT NULL REFERENCES accounts (id) ON DELETE CASCADE,
    created_at INTEGER NOT NULL,
    seen_at    INTEGER NOT NULL,
    expires_at INTEGER NOT NULL
);
CREATE INDEX signin_sessions_account ON signin_sessions (account);

CREATE TABLE auth_requests (
    id         BLOB PRIMARY KEY,
    request    TEXT NOT NULL,
    account    BLOB REFERENCES accounts (id) ON DELETE CASCADE,
    auth_time  INTEGER,
    amr        TEXT NOT NULL DEFAULT '[]',
    code_hash  BLOB UNIQUE,
    expires_at INTEGER NOT NULL
);

CREATE TABLE refresh_tokens (
    hash        BLOB PRIMARY KEY,
    family      BLOB NOT NULL,
    account     BLOB NOT NULL REFERENCES accounts (id) ON DELETE CASCADE,
    client_id   TEXT NOT NULL,
    scopes      TEXT NOT NULL,
    amr         TEXT NOT NULL DEFAULT '[]',
    auth_time   INTEGER NOT NULL,
    created_at  INTEGER NOT NULL,
    expires_at  INTEGER NOT NULL,
    replaced_at INTEGER
);
CREATE INDEX refresh_tokens_family ON refresh_tokens (family);
CREATE INDEX refresh_tokens_account ON refresh_tokens (account);

CREATE TABLE device_codes (
    hash       BLOB PRIMARY KEY,
    user_code  TEXT NOT NULL UNIQUE,
    client_id  TEXT NOT NULL,
    scopes     TEXT NOT NULL,
    expires_at INTEGER NOT NULL,
    polled_at  INTEGER,
    account    BLOB REFERENCES accounts (id) ON DELETE CASCADE,
    auth_time  INTEGER,
    denied     INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE signing_keys (
    id         TEXT PRIMARY KEY,
    sealed     BLOB NOT NULL,
    created_at INTEGER NOT NULL
);
