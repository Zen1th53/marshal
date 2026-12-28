package lookup

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// version changes when files are read differently; an index of another version
// is built again.
const version = 2

// batch is how many changed files one transaction holds. A cancelled run goes on
// from the last one.
const batch = 500

// ErrNone says that nobody asked for an index yet.
var ErrNone = errors.New("the project is not indexed yet; index it first")

// File is a file that the index may read.
type File struct {
	Path        string
	Size, Stamp int64
}

// Needs is what the index gets from its father.
type Needs struct {
	Files   func(context.Context) ([]File, error)
	Read    func(path string) ([]byte, error)
	Imports func(ctx context.Context, file string, paths []string, emit func(from, to string, line int)) error
	Guard   func(Tool) Tool
	Tools   func() []Tool // the father's own, offered after those of the index
}

// Index is the SQLite index of one project.
type Index struct {
	file  string
	needs Needs

	mu sync.Mutex // one refresh at a time
	db *sql.DB
}

// At returns the index kept in a folder. It does not touch the disk.
func At(folder string, n Needs) *Index {
	return &Index{file: filepath.Join(folder, "index.db"), needs: n}
}

// Counts is what an index holds.
type Counts struct{ Files, Names int }

const tables = `
CREATE TABLE IF NOT EXISTS files(id INTEGER PRIMARY KEY, path TEXT NOT NULL UNIQUE, size INTEGER NOT NULL, stamp INTEGER NOT NULL,
  hash TEXT NOT NULL, language TEXT NOT NULL, package TEXT NOT NULL, lines INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS entries(file_id INTEGER NOT NULL, name TEXT NOT NULL, kind TEXT NOT NULL, receiver TEXT NOT NULL,
  target TEXT NOT NULL, line INTEGER NOT NULL, end_line INTEGER NOT NULL, places TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS entry_name ON entries(name, kind);
CREATE INDEX IF NOT EXISTS entry_file ON entries(file_id, kind);
CREATE INDEX IF NOT EXISTS entry_kind ON entries(kind, target);`

// open returns the database. Without build, an index that was never finished is
// ErrNone.
func (x *Index) open(ctx context.Context, build bool) (*sql.DB, error) {
	if x.db == nil {
		if _, err := os.Stat(x.file); err != nil {
			if !os.IsNotExist(err) {
				return nil, err
			}
			if !build {
				return nil, ErrNone
			}
			if err := os.MkdirAll(filepath.Dir(x.file), 0o700); err != nil {
				return nil, err
			}
			f, err := os.OpenFile(x.file, os.O_CREATE|os.O_RDWR, 0o600)
			if err != nil {
				return nil, err
			}
			f.Close()
		}
		place := url.URL{Scheme: "file", Path: filepath.ToSlash(x.file), RawQuery: url.Values{
			"_pragma": {"busy_timeout(10000)", "journal_mode(WAL)", "synchronous(NORMAL)"}, "_txlock": {"immediate"},
		}.Encode()}
		db, err := sql.Open("sqlite", place.String())
		if err != nil {
			return nil, err
		}
		x.db = db
	}
	var kept, finished int
	if err := x.db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&kept); err != nil {
		return nil, err
	}
	if kept == version {
		if err := x.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM finished").Scan(&finished); err != nil {
			return nil, err
		}
	}
	if !build {
		if finished == 0 {
			return nil, ErrNone
		}
		return x.db, nil
	}
	if kept == version {
		return x.db, nil
	}
	tx, err := x.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	// Another Marshal may have made the tables since the first look.
	if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&kept); err != nil || kept == version {
		return x.db, err
	}
	_, err = tx.ExecContext(ctx, fmt.Sprintf(`DROP TABLE IF EXISTS files; DROP TABLE IF EXISTS entries; DROP TABLE IF EXISTS finished;
CREATE TABLE finished(at INTEGER NOT NULL); %s PRAGMA user_version=%d;`, tables, version))
	if err != nil {
		return nil, err
	}
	return x.db, tx.Commit()
}

// Ready reports whether there is a finished index. It builds nothing, and it looks
// through a connection of its own, so that it never waits for a refresh. SQLite may
// leave its two side files beside the database.
func (x *Index) Ready() bool {
	if _, err := os.Stat(x.file); err != nil {
		return false
	}
	place := url.URL{Scheme: "file", Path: filepath.ToSlash(x.file), RawQuery: url.Values{
		"mode": {"ro"}, "_pragma": {"busy_timeout(200)"},
	}.Encode()}
	db, err := sql.Open("sqlite", place.String())
	if err != nil {
		return false
	}
	defer db.Close()
	var kept, finished int
	if db.QueryRow("PRAGMA user_version").Scan(&kept) != nil || kept != version {
		return false
	}
	return db.QueryRow("SELECT COUNT(*) FROM finished").Scan(&finished) == nil && finished > 0
}

// Close gives the database back.
func (x *Index) Close() error {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.db == nil {
		return nil
	}
	db := x.db
	x.db = nil
	return db.Close()
}

// Refresh builds the index, or reads again only the files that changed. It calls
// progress with the number of files done.
func (x *Index) Refresh(ctx context.Context, progress func(done, total int)) (Counts, error) {
	return x.refresh(ctx, progress, nil)
}

// Verify refreshes selected files even when an edit preserved timestamps.
func (x *Index) Verify(ctx context.Context, hashes map[string]string) error {
	_, err := x.refresh(ctx, nil, hashes)
	return err
}

func (x *Index) refresh(ctx context.Context, progress func(done, total int), hashes map[string]string) (Counts, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if progress == nil {
		progress = func(int, int) {}
	}
	c, err := x.build(ctx, progress, hashes)
	if err == nil || !damaged(err) {
		return c, err
	}
	// Everything in the index comes from the project's files: make a new one.
	if x.db != nil {
		x.db.Close()
		x.db = nil
	}
	for _, ending := range []string{"", "-wal", "-shm"} {
		if err := os.Remove(x.file + ending); err != nil && !os.IsNotExist(err) {
			return c, err
		}
	}
	return x.build(ctx, progress, hashes)
}

func (x *Index) build(ctx context.Context, progress func(done, total int), hashes map[string]string) (Counts, error) {
	db, err := x.open(ctx, true)
	if err != nil {
		return Counts{}, err
	}
	return x.update(ctx, db, progress, hashes)
}

func damaged(err error) bool {
	var e *sqlite.Error
	if !errors.As(err, &e) {
		return false
	}
	code := e.Code() & 0xff
	return code == sqlite3.SQLITE_CORRUPT || code == sqlite3.SQLITE_NOTADB
}

// fresh returns the database after taking in what changed since the last time,
// so that an answer never shows an old line. It builds no index by itself.
func (x *Index) fresh(ctx context.Context) (*sql.DB, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	db, err := x.open(ctx, false)
	if err != nil {
		return nil, err
	}
	_, err = x.update(ctx, db, nil, nil)
	return db, err
}

type kept struct {
	id, size, stamp int64
	hash            string
}

func (x *Index) update(ctx context.Context, db *sql.DB, progress func(done, total int), hashes map[string]string) (Counts, error) {
	var c Counts
	files, err := x.needs.Files(ctx)
	if err != nil {
		return c, err
	}
	old := map[string]kept{}
	rows, err := db.QueryContext(ctx, "SELECT id, path, size, stamp, hash FROM files")
	if err != nil {
		return c, err
	}
	for rows.Next() {
		var k kept
		var p string
		if err := rows.Scan(&k.id, &p, &k.size, &k.stamp, &k.hash); err != nil {
			rows.Close()
			return c, err
		}
		old[p] = k
	}
	if err := rows.Err(); err != nil {
		return c, err
	}
	var changed []File
	for _, f := range files {
		if k, ok := old[f.Path]; !ok || k.size != f.Size || k.stamp != f.Stamp || hashes[f.Path] != "" && hashes[f.Path] != k.hash {
			changed = append(changed, f)
		}
		delete(old, f.Path)
	}
	c.Files = len(files)
	if progress != nil {
		progress(0, len(changed))
	}
	for done := 0; done < len(changed); {
		end := min(done+batch, len(changed))
		err := inTx(ctx, db, func(tx *sql.Tx) error {
			for ; done < end; done++ {
				if err := ctx.Err(); err != nil {
					return err
				}
				if err := x.store(ctx, tx, changed[done]); err != nil {
					return err
				}
				if progress != nil && (done+1)%50 == 0 {
					progress(done+1, len(changed))
				}
			}
			return nil
		})
		if err != nil {
			return c, err
		}
	}
	if progress != nil {
		progress(len(changed), len(changed))
	}
	if len(old) > 0 {
		err := inTx(ctx, db, func(tx *sql.Tx) error {
			for _, k := range old {
				if _, err := tx.ExecContext(ctx, "DELETE FROM entries WHERE file_id=?", k.id); err != nil {
					return err
				}
				if _, err := tx.ExecContext(ctx, "DELETE FROM files WHERE id=?", k.id); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return c, err
		}
	}
	if progress == nil { // an answer is waiting, nobody asked for the counts
		return c, nil
	}
	// In one step: nobody may see the index as unfinished in between.
	err = inTx(ctx, db, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "DELETE FROM finished; INSERT INTO finished VALUES(?)", time.Now().Unix())
		return err
	})
	if err != nil {
		return c, err
	}
	err = db.QueryRowContext(ctx, "SELECT COUNT(*) FROM entries WHERE kind IN "+definitions).Scan(&c.Names)
	return c, err
}

func inTx(ctx context.Context, db *sql.DB, do func(*sql.Tx) error) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := do(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// store reads one file into its rows. A file that cannot be read, or is no text,
// keeps a row without a language, so that it is not read again until it changes.
func (x *Index) store(ctx context.Context, tx *sql.Tx, f File) error {
	var p parsed
	hash := ""
	if data, err := x.needs.Read(f.Path); err == nil && isText(data) {
		p, hash = parse(f.Path, string(data)), digest(data)
	}
	var id int64
	err := tx.QueryRowContext(ctx, `INSERT INTO files(path,size,stamp,hash,language,package,lines) VALUES(?,?,?,?,?,?,?)
ON CONFLICT(path) DO UPDATE SET size=excluded.size, stamp=excluded.stamp, hash=excluded.hash, language=excluded.language,
package=excluded.package, lines=excluded.lines RETURNING id`, f.Path, f.Size, f.Stamp, hash, p.language, p.pkg, p.lines).Scan(&id)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM entries WHERE file_id=?", id); err != nil {
		return err
	}
	insert, err := tx.PrepareContext(ctx, "INSERT INTO entries VALUES(?,?,?,?,?,?,?,?)")
	if err != nil {
		return err
	}
	defer insert.Close()
	for _, e := range p.entries {
		if _, err := insert.ExecContext(ctx, id, e.name, e.kind, e.receiver, e.target, e.line, e.end, joinInts(e.places)); err != nil {
			return err
		}
	}
	return nil
}

func isText(data []byte) bool { return utf8.Valid(data) && !strings.ContainsRune(string(data), 0) }

func digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func language(p string) string {
	if e := strings.TrimPrefix(strings.ToLower(path.Ext(p)), "."); e != "" {
		return e
	}
	return "text"
}
