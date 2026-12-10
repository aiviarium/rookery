-- The messages app keeps its rows in collections now. A database that still
-- holds rows in its old tables waits for pg/messagesmove at start, which
-- moves them and drops the tables; an empty one drops them here.

DO $$
BEGIN
  IF to_regclass('rookery.conversations') IS NOT NULL
     AND NOT EXISTS (SELECT 1 FROM rookery.conversations)
     AND NOT EXISTS (SELECT 1 FROM rookery.messages) THEN
    DROP TABLE rookery.message_changes, rookery.message_reactions, rookery.message_reads,
      rookery.messages, rookery.conversation_members, rookery.conversations;
    DROP SEQUENCE IF EXISTS rookery.message_change_seq;
  END IF;
END $$;
