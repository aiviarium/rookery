-- A group holds members by principal, not only people by id: a person, a
-- guest from a peer hub, another group or a group the identity provider
-- holds. Memberships stay: each person's row now names their principal.
CREATE TABLE group_members_by_principal (
    group_id BLOB NOT NULL REFERENCES groups (id) ON DELETE CASCADE,
    member   TEXT NOT NULL,
    PRIMARY KEY (group_id, member)
);
INSERT INTO group_members_by_principal (group_id, member)
    SELECT m.group_id, u.principal FROM group_members m JOIN users u ON u.id = m.user_id;
DROP TABLE group_members;
ALTER TABLE group_members_by_principal RENAME TO group_members;
CREATE INDEX group_members_member ON group_members (member);

-- Teams are groups now, never a kind of space. A space that has the kind
-- keeps it and everything in it; no new one is made.
DELETE FROM space_kinds WHERE app = 'rookery' AND kind = 'team';
