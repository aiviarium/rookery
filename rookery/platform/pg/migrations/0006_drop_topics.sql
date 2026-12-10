-- Durable topics are gone, and so are the tables the documents app had
-- before it kept its rows in collections: their content was Yjs state,
-- which nothing reads any more.
DROP TABLE rookery.dead_letters, rookery.topic_subscriptions, rookery.topic_messages;
DROP FUNCTION rookery.signal_topic();
DROP TABLE rookery.document_updates, rookery.document_versions, rookery.documents;
