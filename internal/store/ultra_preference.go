package store

import (
	"context"
	"database/sql"
)

const ultraExecutionPreferenceSchema = `CREATE TABLE IF NOT EXISTS ultra_execution_preferences (
 project_id TEXT PRIMARY KEY REFERENCES projects(project_id),
 enabled INTEGER NOT NULL CHECK(enabled IN (0,1))
 )`

func init() {
	registerCanonicalMigration(111, func(ctx context.Context, tx *sql.Tx) error {
		if err := ddlMigration(ultraExecutionPreferenceSchema)(ctx, tx); err != nil {
			return err
		}
		// Preserve preferences written before they had their own record.
		_, err := tx.ExecContext(ctx, `INSERT INTO ultra_execution_preferences(project_id,enabled)
 SELECT project_id,json_extract(data_json,'$.UltraExecution') FROM marshal_settings
 WHERE json_type(data_json,'$.UltraExecution') IN ('true','false')
 ON CONFLICT(project_id) DO NOTHING`)
		return err
	})
}
