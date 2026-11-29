package store

import (
	"path/filepath"
	"testing"
)

// Version 115 was independently allocated to either table. Both histories
// must acquire the other table without losing data in the existing one.
func TestCoordinatorMigrationAdoptsEitherVersion115History(t *testing.T) {
	for _, existing := range []string{"host_command_receipts", "architecture_workspace_records"} {
		t.Run(existing, func(t *testing.T) {
			s, err := Open(t.Context(), filepath.Join(t.TempDir(), "state.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			if err := s.Migrate(t.Context()); err != nil {
				t.Fatal(err)
			}
			seed := "INSERT INTO host_command_receipts VALUES('p','r','k','digest','target',1)"
			if existing == "architecture_workspace_records" {
				seed = "INSERT INTO architecture_workspace_records VALUES('p',1,'{}')"
			}
			if _, err := s.db.Exec(seed); err != nil {
				t.Fatal(err)
			}
			missing := "host_command_receipts"
			if existing == missing {
				missing = "architecture_workspace_records"
			}
			if _, err := s.db.Exec("DROP TABLE " + missing); err != nil {
				t.Fatal(err)
			}
			if _, err := s.db.Exec("DELETE FROM schema_migrations WHERE version IN (117,118)"); err != nil {
				t.Fatal(err)
			}
			if _, err := s.db.Exec("INSERT INTO schema_migrations(version,applied_at) VALUES(115,'2026-01-01T00:00:00Z')"); err != nil {
				t.Fatal(err)
			}
			if err := s.Migrate(t.Context()); err != nil {
				t.Fatal(err)
			}
			for _, table := range []string{existing, missing} {
				var count int
				if err := s.db.QueryRow("SELECT count(*) FROM " + table).Scan(&count); err != nil {
					t.Fatal(err)
				}
				if table == existing && count != 1 {
					t.Fatalf("existing data lost in %s: %d rows", table, count)
				}
			}
		})
	}
}
