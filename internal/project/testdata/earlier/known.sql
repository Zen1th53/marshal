-- What an earlier Marshal remembered, and the map it had. The tables as its migrations made them.
CREATE TABLE memory_records_v2 (
	memory_id    TEXT PRIMARY KEY,
	project_id   TEXT NOT NULL REFERENCES projects(project_id),
	kind         TEXT NOT NULL,
	lifecycle    TEXT NOT NULL,
	confidence   TEXT NOT NULL DEFAULT '',
	authority    TEXT NOT NULL,
	title        TEXT NOT NULL DEFAULT '',
	body         TEXT NOT NULL,
	content_digest TEXT NOT NULL DEFAULT '',
	scope        TEXT NOT NULL,
	scope_id     TEXT NOT NULL,
	source_json  TEXT NOT NULL DEFAULT '{}',
	evidence_ids TEXT NOT NULL DEFAULT '',
	head_commit  TEXT NOT NULL DEFAULT '',
	branch_name  TEXT NOT NULL DEFAULT '',
	worktree_id  TEXT NOT NULL DEFAULT '',
	session_id   TEXT NOT NULL DEFAULT '',
	run_id       TEXT NOT NULL DEFAULT '',
	observed_at  TEXT NOT NULL,
	ingested_at  TEXT NOT NULL,
	valid_from   TEXT NOT NULL,
	valid_to     TEXT,
	last_verified_at TEXT,
	revision     INTEGER NOT NULL DEFAULT 0,
	superseded_by TEXT NOT NULL DEFAULT '',
	supersedes   TEXT NOT NULL DEFAULT '',
	conflict_ids TEXT NOT NULL DEFAULT '',
	acl_scope    TEXT NOT NULL DEFAULT '',
	created_at   TEXT NOT NULL,
	updated_at   TEXT NOT NULL,
	ext_meta_json TEXT NOT NULL DEFAULT '{}'
);
INSERT INTO memory_records_v2(memory_id, project_id, kind, lifecycle, authority, title, body, scope, scope_id, source_json, superseded_by, acl_scope, ext_meta_json, observed_at, ingested_at, valid_from, valid_to, created_at, updated_at)
SELECT column1, 'PROJECT-local', column2, column3, column4, column5, column6, column7, 'PROJECT-local', column8, column9, column10, column11, '', '', '', column12, column13, '' FROM (VALUES
	('MEM-2', 'semantic', 'durable', 'agent', '', 'The shop closes at six', 'project', '{}', '', '', '{}', NULL, '2026-01-02T00:00:00Z'),
	('MEM-1', 'semantic', 'durable', 'operator', 'Tabs', 'Indent with tabs', 'project', '{"kind":"user"}', '', '', '{"category":"preference"}', NULL, '2026-01-01T00:00:00Z'),
	('MEM-3', 'decision', 'verified', 'operator', 'Port', 'Use 8080', 'project', '{}', '', '', 'damaged', NULL, '2026-01-03T00:00:00Z'),
	('MEM-old', 'decision', 'durable', 'operator', 'Port', 'Use 80', 'project', '{}', 'MEM-3', '', '{}', NULL, '2026-01-01T00:00:00Z'),
	('MEM-gone', 'decision', 'tombstoned', 'operator', 'x', 'x', 'project', '{}', '', '', '{}', NULL, '2026-01-01T00:00:00Z'),
	('MEM-over', 'decision', 'durable', 'operator', 'x', 'x', 'project', '{}', '', '', '{}', '2026-01-02T00:00:00Z', '2026-01-01T00:00:00Z'),
	('MEM-RUN-1', 'episodic', 'durable', 'policy', 'System record', 'x', 'project', '{}', '', '', '{}', NULL, '2026-01-01T00:00:00Z'),
	('MEM-IMPORT-1', 'semantic', 'durable', 'operator', 'x', 'x', 'project', '{}', '', '', '{}', NULL, '2026-01-01T00:00:00Z'),
	('MEM-private', 'semantic', 'durable', 'operator', 'x', 'x', 'operator_private', '{}', '', '', '{}', NULL, '2026-01-01T00:00:00Z'),
	('MEM-talk', 'semantic', 'durable', 'agent', 'x', 'x', 'project', '{"kind":"external"}', '', '', '{}', NULL, '2026-01-01T00:00:00Z'));
CREATE TABLE extreme_project_contract_revisions (
	project_id TEXT NOT NULL,contract_id TEXT NOT NULL,
	revision INTEGER NOT NULL CHECK(revision>0),digest TEXT NOT NULL,
	contract_json TEXT NOT NULL CHECK(json_valid(contract_json)),
	acceptance_occurrence TEXT NOT NULL,created_at TEXT NOT NULL,
	PRIMARY KEY(project_id,contract_id,revision),
	UNIQUE(project_id,contract_id,revision,digest)
);
CREATE TABLE extreme_project_contract_active (
	project_id TEXT PRIMARY KEY,storage_project_id TEXT NOT NULL,
	contract_id TEXT,revision INTEGER,digest TEXT,
	cas_version INTEGER NOT NULL CHECK(cas_version>=0),
	bootstrap_state TEXT NOT NULL CHECK(bootstrap_state IN ('review_pending','accepted'))
);
INSERT INTO extreme_project_contract_revisions VALUES
	('u-1', 'C', 1, 'd1', '{"purpose":"An old shop","components":[{"id":"all","responsibility":"all","paths":["."]}]}', 'o1', '2026-01-01T00:00:00Z'),
	('u-1', 'C', 2, 'd2', '{"purpose":"A shop","compiled":{"engine":1},"invariants":["Prices are never negative"],"prohibited_changes":["The price list"],
		"components":[{"id":"shop","responsibility":"Sells","paths":["shop"],"dependencies":["price"],"planned_dependencies":["mail"]},
			{"id":"price","responsibility":"Knows prices","paths":["shop/price/*"],"parent":"shop"},
			{"id":"mail","responsibility":"Writes letters","paths":["mail.go"]},
			{"id":"old","responsibility":"Gone","paths":["old"],"removed":true,"dependencies":["shop"]}],
		"connections":[{"from":"shop","to":"price","carries":"Price","kind":"import"},{"from":"mail","to":"shop","carries":"asks for the bill"}]}', 'o2', '2026-01-05T00:00:00Z');
INSERT INTO extreme_project_contract_active VALUES ('u-1', 'PROJECT-local', 'C', 2, 'd2', 2, 'accepted');
UPDATE marshal_settings SET data_json = '{"work_mode":"auto","marshal_model":"best","marshal_effort":"high","marshal_model_provider":"codex"}';
