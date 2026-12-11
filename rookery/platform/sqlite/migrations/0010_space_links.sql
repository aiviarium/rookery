-- A space's links to the resources that belong with it, such as hosts and
-- machines (storage.access.space_links). The resource is any address the
-- platform does not look into; ForgetLinks drops it when the thing is gone.
CREATE TABLE space_links (
    space_id   BLOB NOT NULL REFERENCES spaces (id) ON DELETE CASCADE,
    uri        TEXT NOT NULL,
    label      TEXT NOT NULL DEFAULT '',
    created_by TEXT NOT NULL,
    created_at INTEGER NOT NULL DEFAULT (CAST(unixepoch('subsec') * 1000000 AS INTEGER)),
    PRIMARY KEY (space_id, uri)
);
CREATE INDEX space_links_uri ON space_links (uri, space_id);
