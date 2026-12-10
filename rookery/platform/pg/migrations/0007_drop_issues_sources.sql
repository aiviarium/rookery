-- Issues and code sources are gone. The issues app kept its collections in
-- schema p_issues, with its records in the data layer; the sources kept
-- tables of their own, and the pre-collections issue tables of the first
-- schema were never read again. What both registered in tables that stay,
-- the entities with their aliases, references and access, the
-- notifications and the workflow setting, goes with them.
DROP SCHEMA IF EXISTS p_issues CASCADE;
DELETE FROM rookery.app_schemas WHERE app = 'issues';
DELETE FROM rookery.sequences WHERE app = 'issues';
DELETE FROM rookery.history WHERE app = 'issues';
DELETE FROM rookery.changes WHERE app = 'issues';
DELETE FROM rookery.space_kinds WHERE app = 'issues';

DROP TABLE rookery.source_invocations, rookery.source_actions, rookery.source_statuses, rookery.source_events,
    rookery.space_sources, rookery.change_comments, rookery.change_reviewers, rookery.change_requests,
    rookery.repositories;

DROP TABLE rookery.issue_activity, rookery.issue_assignees, rookery.issue_comments, rookery.issue_counters,
    rookery.issue_label_links, rookery.issue_labels, rookery.issue_relations, rookery.issue_subscribers,
    rookery.issue_views, rookery.issues, rookery.issue_cycles;

DELETE FROM rookery.entities WHERE scheme IN ('issue', 'repository', 'change');
DELETE FROM rookery.entity_aliases WHERE uri LIKE 'issue://%' OR target LIKE 'issue://%';
DELETE FROM rookery.refs WHERE src ~ '^(issue|repository|change)://' OR dst ~ '^(issue|repository|change)://';
DELETE FROM rookery.parents WHERE resource ~ '^(issue|repository|change)://';
DELETE FROM rookery.grants WHERE resource ~ '^(issue|repository|change)://';
DELETE FROM rookery.owners WHERE resource ~ '^(issue|repository|change)://';
DELETE FROM rookery.notifications WHERE kind LIKE 'rookery.issues.%' OR kind = 'rookery.sources.review';
DELETE FROM rookery.notification_prefs WHERE kind LIKE 'rookery.issues.%' OR kind = 'rookery.sources.review';
DELETE FROM rookery.setting_values WHERE namespace = 'rookery' AND key = 'rookery.issues.states';
DELETE FROM rookery.setting_decls WHERE namespace = 'rookery' AND key = 'rookery.issues.states';
