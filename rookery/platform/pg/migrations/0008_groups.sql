-- A group holds members by principal, not only people by id: a person, a
-- guest from a peer hub, another group or a group the identity provider
-- holds. Memberships stay: each person's row now names their principal.
ALTER TABLE rookery.group_members ADD COLUMN member text;
UPDATE rookery.group_members m SET member = u.principal FROM rookery.users u WHERE u.id = m.user_id;
ALTER TABLE rookery.group_members ALTER COLUMN member SET NOT NULL;
ALTER TABLE rookery.group_members DROP CONSTRAINT group_members_pkey, DROP COLUMN user_id;
ALTER TABLE rookery.group_members ADD CONSTRAINT group_members_pkey PRIMARY KEY (group_id, member);
CREATE INDEX group_members_member ON rookery.group_members USING btree (member);

-- Making or removing a group changes who may be granted, so it signals as
-- its members do.
CREATE TRIGGER groups_signal AFTER INSERT OR DELETE OR UPDATE ON rookery.groups FOR EACH STATEMENT EXECUTE FUNCTION rookery.signal_access();

-- Teams are groups now, never a kind of space. A space that has the kind
-- keeps it and everything in it; no new one is made.
DELETE FROM rookery.space_kinds WHERE app = 'rookery' AND kind = 'team';
