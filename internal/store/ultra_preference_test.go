package store

import "testing"

func TestUltraPreferenceMigrationPreservesStoredChoice(t *testing.T) {
	for _, enabled := range []bool{true, false} {
		t.Run(map[bool]string{true: "on", false: "off"}[enabled], func(t *testing.T) {
			s := openTestStore(t)
			marshalTestProject(t, s)
			if _, err := s.db.ExecContext(t.Context(), `INSERT INTO marshal_settings(project_id,revision,data_json) VALUES('p',1,json_object('UltraExecution',json(?)))`, map[bool]string{true: "true", false: "false"}[enabled]); err != nil {
				t.Fatal(err)
			}
			if _, err := s.db.ExecContext(t.Context(), `DELETE FROM schema_migrations WHERE version=111`); err != nil {
				t.Fatal(err)
			}
			if err := s.Migrate(t.Context()); err != nil {
				t.Fatal(err)
			}
			var preference bool
			err := s.db.QueryRowContext(t.Context(), `SELECT enabled FROM ultra_execution_preferences WHERE project_id='p'`).Scan(&preference)
			if err != nil || preference != enabled {
				t.Fatalf("migrated preference: %v %v", preference, err)
			}
			if _, err := s.db.ExecContext(t.Context(), `UPDATE ultra_execution_preferences SET enabled=? WHERE project_id='p'`, !enabled); err != nil {
				t.Fatal(err)
			}
			if err := s.Migrate(t.Context()); err != nil {
				t.Fatal(err)
			}
			err = s.db.QueryRowContext(t.Context(), `SELECT enabled FROM ultra_execution_preferences WHERE project_id='p'`).Scan(&preference)
			if err != nil || preference == enabled {
				t.Fatalf("migration replaced newer preference: %v %v", preference, err)
			}
		})
	}
}
