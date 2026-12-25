package earlier

import (
	"bytes"
	"database/sql"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

var errBusy = errors.New("the file is being changed")

// readBase lets do read a SQLite file that another program may be using. The
// file itself is never opened in a way that writes or locks: without a
// write-ahead log it is read as a file that cannot change, and with one the two
// are copied and the copy is read. do may run more than once.
func readBase(path string, do func(*sql.DB) error) error {
	err := errBusy
	for try := 0; try < 5 && errors.Is(err, errBusy); try++ {
		if try > 0 {
			time.Sleep(100 * time.Millisecond)
		}
		err = readOnce(path, do)
	}
	return err
}

func readOnce(path string, do func(*sql.DB) error) error {
	before, err := stampOf(path)
	if err != nil {
		return err
	}
	if !holds(path+"-wal") && !holds(path+"-journal") {
		err := query(path, "mode=ro&immutable=1", do)
		if after, statErr := stampOf(path); statErr != nil || !after.same(before) {
			return errBusy
		}
		return err
	}
	dir, err := os.MkdirTemp("", "marshal-earlier-*") // mode 0700; see Clear
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	copied := filepath.Join(dir, "copy.db")
	// The file comes first. While it and the head of its log stay the same,
	// nothing was moved from the log into it, and what was added to the log
	// meanwhile is whole or is left out by SQLite.
	for _, end := range []string{"", "-wal", "-journal"} {
		if err := copyFile(copied+end, path+end); err != nil && (end == "" || !missing(err)) {
			return err
		}
	}
	if after, err := stampOf(path); err != nil || !after.same(before) {
		return errBusy
	}
	return query(copied, "mode=rw", do)
}

func query(path, how string, do func(*sql.DB) error) error {
	u := url.URL{Scheme: "file", Path: path, RawQuery: how}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	return do(db)
}

type stamp struct {
	size    int64
	changed time.Time
	log     []byte // the head of the write-ahead log
}

func (s stamp) same(o stamp) bool {
	return s.size == o.size && s.changed.Equal(o.changed) && bytes.Equal(s.log, o.log)
}

func stampOf(path string) (stamp, error) {
	info, err := os.Stat(path)
	if err != nil {
		return stamp{}, err
	}
	if !info.Mode().IsRegular() {
		return stamp{}, errors.New("not a file")
	}
	s := stamp{size: info.Size(), changed: info.ModTime()}
	if f, err := os.Open(path + "-wal"); err == nil {
		s.log, _ = io.ReadAll(io.LimitReader(f, 32))
		f.Close()
	}
	return s, nil
}

func holds(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Size() > 0
}

func copyFile(to, from string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	return errors.Join(err, out.Close())
}

// hasTable tells an older file, which lacks a table, from a damaged one.
func hasTable(db *sql.DB, name string) (bool, error) {
	var n int
	err := db.QueryRow("SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?", name).Scan(&n)
	return n > 0, err
}

// each calls do for every row of a query.
func each(db *sql.DB, do func(scan func(...any) error) error, text string, args ...any) error {
	rows, err := db.Query(text, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := do(rows.Scan); err != nil {
			return err
		}
	}
	return rows.Err()
}
