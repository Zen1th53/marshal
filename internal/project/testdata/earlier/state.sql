-- The tables of an earlier Marshal's state.db that are read, as its migrations made them.
PRAGMA journal_mode = WAL;
CREATE TABLE projects (
	project_id TEXT PRIMARY KEY,
	repository TEXT NOT NULL UNIQUE,
	default_branch TEXT NOT NULL,
	pack_version TEXT NOT NULL,
	created_at TEXT NOT NULL
);
CREATE TABLE execution_plans (
	plan_id               TEXT NOT NULL,
	version               INTEGER NOT NULL,
	project_id            TEXT NOT NULL,
	goal_id               TEXT NOT NULL,
	goal_revision         INTEGER NOT NULL,
	state                 TEXT NOT NULL CHECK(state IN (
		'DRAFT','NEEDS_INPUT','READY','APPROVED','STALE','BLOCKED','CANCELLED'
	)),
	mode                  TEXT NOT NULL CHECK(mode IN ('standard','ultra')),
	constitution_version  TEXT NOT NULL,
	graph_digest          TEXT NOT NULL DEFAULT '',
	supersedes            INTEGER NOT NULL DEFAULT 0,
	revision_reason       TEXT NOT NULL DEFAULT '',
	plan_json             TEXT NOT NULL DEFAULT '{}',
	created_at            TEXT NOT NULL,
	PRIMARY KEY (plan_id, version)
);
CREATE TABLE execution_plan_active (
	project_id            TEXT PRIMARY KEY,
	plan_id               TEXT NOT NULL,
	version               INTEGER NOT NULL,
	updated_at            TEXT NOT NULL
);
CREATE TABLE marshal_runs (run_id TEXT PRIMARY KEY, project_id TEXT NOT NULL REFERENCES projects(project_id), revision INTEGER NOT NULL CHECK(revision >= 1), data_json TEXT NOT NULL);
CREATE TABLE marshal_settings (project_id TEXT PRIMARY KEY REFERENCES projects(project_id), revision INTEGER NOT NULL CHECK(revision >= 1), data_json TEXT NOT NULL);
CREATE TABLE operator_read_grants (
	project_identity TEXT NOT NULL,
	folder TEXT NOT NULL,
	allowed INTEGER NOT NULL CHECK(allowed IN (0,1)),
	updated_at TEXT NOT NULL,
	PRIMARY KEY(project_identity, folder)
);
INSERT INTO projects VALUES ('PROJECT-local', '/sample', 'main', '1', '2026-01-01T00:00:00Z');
INSERT INTO marshal_settings VALUES ('PROJECT-local', 2, '{"work_mode":"auto","AcceptanceMode":"marshal","ReworkLimit":3}');
INSERT INTO execution_plans(plan_id, version, project_id, goal_id, goal_revision, state, mode, constitution_version, created_at) VALUES
	('P1', 1, 'PROJECT-local', 'G1', 1, 'STALE', 'standard', '1', '2026-01-01T00:00:00Z'),
	('P1', 2, 'PROJECT-local', 'G1', 1, 'READY', 'standard', '1', '2026-01-01T00:00:00Z');
INSERT INTO execution_plans(plan_id, version, project_id, goal_id, goal_revision, state, mode, constitution_version, created_at) VALUES
	('P2', 1, 'PROJECT-local', 'G2', 1, 'READY', 'standard', '1', '2026-01-01T00:00:00Z'),
	('P3', 1, 'PROJECT-local', 'G3', 1, 'CANCELLED', 'standard', '1', '2026-01-01T00:00:00Z');
INSERT INTO execution_plan_active VALUES ('PROJECT-local', 'P1', 2, '2026-01-01T00:00:00Z');
INSERT INTO marshal_runs VALUES
	('run-closed', 'PROJECT-local', 1, '{"State":"closed","Settings":{"work_mode":"auto"},"Tasks":[{"Branch":"marshal/run-closed/a"}]}'),
	('run-manual', 'PROJECT-local', 1, '{"State":"dispatching","Settings":{"work_mode":"manual"},"Tasks":[{"Branch":"marshal/run-manual/a","State":"handed_in","Title":"Sweep the\nfloor","ResultCommit":"c1"},{"Branch":"marshal/run-manual/b","State":"merged","ResultCommit":"c2"},{"Branch":"marshal/run-manual/c","State":"accepted","PlanTaskID":"c","ResultCommit":"c3"},{"Branch":"marshal/run-manual/d","State":"queued","PlanTaskID":"d","Title":"Wash the car","Instructions":"Use soap","Criteria":["It shines","It is dry"],"DependsOn":["c"],"Files":["car.txt"]},{"PlanTaskID":"e","State":"returned","Branch":"marshal/run-manual/e","ResultCommit":"c5"}]}'),
	('run-later', 'PROJECT-local', 1, '{"State":"drafting","PlanID":"P2","PlanVersion":1,"Settings":{"work_mode":"manual"},"Tasks":[{"PlanTaskID":"l","State":"queued","Title":"Mend the gate"}]}'),
	('run-cancelled', 'PROJECT-local', 1, '{"State":"drafting","PlanID":"P3","PlanVersion":1,"Settings":{"work_mode":"manual"},"Tasks":[{"PlanTaskID":"n","State":"queued","Title":"Not this"}]}'),
	('run-old', 'PROJECT-local', 1, '{"State":"reviewing","Settings":{},"Tasks":[{"Branch":"marshal-extreme/run-old/a"}]}'),
	('run-replaced', 'PROJECT-local', 1, '{"State":"drafting","PlanID":"P1","PlanVersion":1,"Settings":{"work_mode":"auto"}}'),
	('run-draft', 'PROJECT-local', 1, '{"State":"drafting","PlanID":"P1","PlanVersion":2,"Tasks":[{"PlanTaskID":"x","State":"queued","Title":"Buy milk","ExpectedOutput":"milk"}],"Settings":{"work_mode":"auto"}}'),
	('run-open', 'PROJECT-local', 4, '{"State":"awaiting_user","ArtifactRevision":2,"Settings":{"work_mode":"auto"},"GoalBinding":"Make a shop","Tasks":[{"Branch":"marshal/run-open/r2/a","State":"merged"},{"Branch":"marshal/run-open/r2/b"}]}'),
	('run-broken', 'PROJECT-local', 1, '{"State":');
