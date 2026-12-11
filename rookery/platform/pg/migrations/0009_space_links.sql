-- A space's links to the resources that belong with it, such as hosts and
-- machines (storage.access.space_links). The resource is any address the
-- platform does not look into; ForgetLinks drops it when the thing is gone.
-- Addresses are compared by code point, as the SQLite backend does.
CREATE TABLE rookery.space_links (
    space_id uuid NOT NULL REFERENCES rookery.spaces (id) ON DELETE CASCADE,
    uri text COLLATE "C" NOT NULL,
    label text DEFAULT ''::text NOT NULL,
    created_by text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    PRIMARY KEY (space_id, uri)
);
CREATE INDEX space_links_uri ON rookery.space_links USING btree (uri, space_id);
