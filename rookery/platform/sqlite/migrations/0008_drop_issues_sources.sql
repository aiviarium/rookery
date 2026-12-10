-- Issues and code sources are gone. The issues app kept its collections in
-- tables p_issues__<collection> (with a full-text table beside each),
-- with its records in the data layer; the sources kept tables of their own.
-- What both registered in tables that stay, the entities with their
-- aliases, references and access, the notifications and the workflow
-- setting, goes with them. The driver strips "rookery." from every statement,
-- literals included, so those names are written in two pieces.
DROP TABLE IF EXISTS p_issues__issues__fts;
DROP TABLE IF EXISTS p_issues__labels__fts;
DROP TABLE IF EXISTS p_issues__cycles__fts;
DROP TABLE IF EXISTS p_issues__comments__fts;
DROP TABLE IF EXISTS p_issues__relations__fts;
DROP TABLE IF EXISTS p_issues__views__fts;
DROP TABLE IF EXISTS p_issues__activity__fts;
DROP TABLE IF EXISTS p_issues__issues;
DROP TABLE IF EXISTS p_issues__labels;
DROP TABLE IF EXISTS p_issues__cycles;
DROP TABLE IF EXISTS p_issues__comments;
DROP TABLE IF EXISTS p_issues__relations;
DROP TABLE IF EXISTS p_issues__views;
DROP TABLE IF EXISTS p_issues__activity;
DELETE FROM app_schemas WHERE app = 'issues';
DELETE FROM sequences WHERE app = 'issues';
DELETE FROM history WHERE app = 'issues';
DELETE FROM changes WHERE app = 'issues';
DELETE FROM space_kinds WHERE app = 'issues';

DROP TABLE source_invocations;
DROP TABLE source_actions;
DROP TABLE source_statuses;
DROP TABLE source_events;
DROP TABLE space_sources;
DROP TABLE change_comments;
DROP TABLE change_reviewers;
DROP TABLE change_requests;
DROP TABLE repositories;

DELETE FROM entities_fts WHERE uri LIKE 'issue://%' OR uri LIKE 'repository://%' OR uri LIKE 'change://%';
DELETE FROM entities WHERE scheme IN ('issue', 'repository', 'change');
DELETE FROM entity_aliases WHERE uri LIKE 'issue://%' OR target LIKE 'issue://%';
DELETE FROM refs WHERE src LIKE 'issue://%' OR src LIKE 'repository://%' OR src LIKE 'change://%'
    OR dst LIKE 'issue://%' OR dst LIKE 'repository://%' OR dst LIKE 'change://%';
DELETE FROM parents WHERE resource LIKE 'issue://%' OR resource LIKE 'repository://%' OR resource LIKE 'change://%';
DELETE FROM grants WHERE resource LIKE 'issue://%' OR resource LIKE 'repository://%' OR resource LIKE 'change://%';
DELETE FROM owners WHERE resource LIKE 'issue://%' OR resource LIKE 'repository://%' OR resource LIKE 'change://%';
DELETE FROM notifications WHERE kind LIKE 'rookery' || '.issues.%' OR kind = 'rookery' || '.sources.review';
DELETE FROM notification_prefs WHERE kind LIKE 'rookery' || '.issues.%' OR kind = 'rookery' || '.sources.review';
DELETE FROM setting_values WHERE namespace = 'rookery' AND key = 'rookery' || '.issues.states';
DELETE FROM setting_decls WHERE namespace = 'rookery' AND key = 'rookery' || '.issues.states';
