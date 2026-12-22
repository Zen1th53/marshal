package store

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/statepath"
)

// While another handle holds the SQLite writer lock, a Console journal write
// waits for it without keeping the store's only connection from the Board's
// reads, and it still completes once the lock is released.
func TestConsoleJournalWritesLeaveTheConnectionToReaders(t *testing.T) {
	// The second directory name selects the per-store identity VFS on Linux.
	for _, dir := range []string{"plain", statepath.DirName} {
		t.Run(dir, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), dir, "state.db")
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, migratedTemplate(t), 0o600); err != nil {
				t.Fatal(err)
			}
			st := openStoreFile(t, path)
			marshalTestProject(t, st)
			ctx := t.Context()
			i := webTestIntent()
			i.Key = settingscatalog.ConsolePreferenceKey
			writes := []struct {
				name string
				run  func() error
			}{
				{"admit", func() error { _, err := st.AdmitWebSetting(ctx, i); return err }},
				{"claim", func() error { return st.StartWebRequest(ctx, i, i.Key) }},
				{"receipt", func() error {
					return st.FinishWebRequest(ctx, i, WebReceipt{RequestID: i.RequestID, Status: "applied", Code: "applied", Effects: []string{i.Key}})
				}},
			}
			for _, write := range writes {
				release := holdSQLiteWriter(t, path)
				done := make(chan error, 1)
				go func() { done <- write.run() }()
				time.Sleep(100 * time.Millisecond)
				read := make(chan error, 1)
				go func() {
					_, err := st.UnfinishedWebRequests(ctx, i.ProjectID)
					read <- err
				}()
				select {
				case err := <-read:
					if err != nil {
						t.Fatalf("%s: read: %v", write.name, err)
					}
				case <-time.After(time.Second):
					t.Fatalf("%s: a read waited for the pending write", write.name)
				}
				select {
				case err := <-done:
					t.Fatalf("%s returned while the writer lock was held: %v", write.name, err)
				default:
				}
				release()
				select {
				case err := <-done:
					if err != nil {
						t.Fatalf("%s: %v", write.name, err)
					}
				case <-time.After(5 * time.Second):
					t.Fatalf("%s did not finish after the lock was released", write.name)
				}
			}
			got, err := st.WebReceipt(ctx, i.ProjectID, i.Owner, i.RequestID, i.Digest)
			if err != nil || got.Status != "applied" {
				t.Fatal(got, err)
			}
			// The pooled connection keeps its busy timeout for every other writer.
			var timeout int
			if err := st.db.QueryRowContext(ctx, "PRAGMA busy_timeout").Scan(&timeout); err != nil || timeout != 5000 {
				t.Fatalf("busy_timeout = %d, %v", timeout, err)
			}
		})
	}
}

// holdSQLiteWriter takes the writer lock from another handle until release.
func holdSQLiteWriter(t *testing.T, path string) (release func()) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := db.Conn(context.Background())
	if err != nil {
		db.Close()
		t.Fatal(err)
	}
	if _, err := conn.ExecContext(context.Background(), "BEGIN IMMEDIATE"); err != nil {
		conn.Close()
		db.Close()
		t.Fatal(err)
	}
	released := false
	release = func() {
		if released {
			return
		}
		released = true
		if _, err := conn.ExecContext(context.Background(), "ROLLBACK"); err != nil {
			t.Error(err)
		}
		conn.Close()
		db.Close()
	}
	t.Cleanup(release)
	return release
}

func TestConsoleJournalReplacementLeavesBoardResponsive(t *testing.T) {
	for _, claim := range []bool{false, true} {
		status, code := "refused", "authority_changed"
		if claim {
			status, code = "interrupted", "outcome_unknown"
		}
		t.Run(status, func(t *testing.T) {
			ctx := t.Context()
			path := filepath.Join(t.TempDir(), "state.db")
			if err := os.WriteFile(path, migratedTemplate(t), 0o600); err != nil {
				t.Fatal(err)
			}
			old := openStoreFile(t, path)
			marshalTestProject(t, old)
			i := webTestIntent()
			i.Key = settingscatalog.ConsolePreferenceKey
			if _, err := old.AdmitWebSetting(ctx, i); err != nil {
				t.Fatal(err)
			}
			if claim {
				if err := old.StartWebRequest(ctx, i, i.Key); err != nil {
					t.Fatal(err)
				}
			}
			if err := old.Close(); err != nil {
				t.Fatal(err)
			}
			st := openStoreFile(t, path)
			checkJournalWait(t, st, path, i.ProjectID, func() error {
				return st.FenceWebSettings(ctx, i.ProjectID, i.Session)
			})
			checkJournalWait(t, st, path, i.ProjectID, func() error {
				return st.RecoverConsoleJournal(ctx, i.ProjectID, i.Session, old)
			})
			got, err := st.WebReceipt(ctx, i.ProjectID, i.Owner, i.RequestID, i.Digest)
			if err != nil || got.Status != status || got.Code != code {
				t.Fatal(got, err)
			}
		})
	}
}

func TestWebSettingWritesLeaveBoardResponsive(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "state.db")
	if err := os.WriteFile(path, migratedTemplate(t), 0o600); err != nil {
		t.Fatal(err)
	}
	st := openStoreFile(t, path)
	marshalTestProject(t, st)
	i := webTestIntent()
	checkJournalWait(t, st, path, i.ProjectID, func() error {
		_, err := st.AdmitWebSetting(ctx, i)
		return err
	})
	checkJournalWait(t, st, path, i.ProjectID, func() error {
		_, err := st.ApplyWebSetting(ctx, i)
		return err
	})
	got, err := st.WebReceipt(ctx, i.ProjectID, i.Owner, i.RequestID, i.Digest)
	if err != nil || got.Status != "applied" || got.Revision != 1 {
		t.Fatal(got, err)
	}
}

func checkJournalWait(t *testing.T, st *Store, path, project string, write func() error) {
	t.Helper()
	release := holdSQLiteWriter(t, path)
	defer release()
	// Hand the only connection directly to the waiting writer before
	// starting the Board read. A fast read cannot win the race to the pool.
	conn, err := st.db.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	before := st.db.Stats().WaitCount
	done := make(chan error, 1)
	go func() { done <- write() }()
	deadline := time.Now().Add(time.Second)
	for st.db.Stats().WaitCount == before {
		if time.Now().After(deadline) {
			conn.Close()
			t.Fatal("journal writer never requested the connection")
		}
		time.Sleep(time.Millisecond)
	}
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	read := make(chan error, 1)
	go func() {
		_, err := st.GetMarshalSettings(t.Context(), project)
		read <- err
	}()
	select {
	case err := <-read:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("Board settings read blocked behind journal writer")
	}
	select {
	case err := <-done:
		t.Fatalf("write returned before release: %v", err)
	default:
	}
	release()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("journal write did not settle after release")
	}
}
