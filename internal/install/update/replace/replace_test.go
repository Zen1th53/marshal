package replace

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestReplacementDuringDownload(t *testing.T) {
	path := filepath.Join(t.TempDir(), "marshal")
	if err := os.WriteFile(path, []byte("first"), 0755); err != nil {
		t.Fatal(err)
	}
	a, b := Capture(path, nil), Capture(path, nil)
	p, err := a.Prepare()
	if err != nil {
		t.Fatal(err)
	}
	defer p.Discard()
	if other, err := b.Prepare(); err == nil {
		other.Discard()
		t.Fatal("two updates hold the same program")
	}
	if err := os.WriteFile(path, []byte("changed"), 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Put(t.Context(), []byte("stale"), time.Now()); err == nil {
		t.Fatal("changed program replaced")
	}
}

func TestRestartDuringWrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "marshal")
	if err := os.WriteFile(path, []byte("old"), 0755); err != nil {
		t.Fatal(err)
	}
	target := Capture(path, nil)
	p, err := target.Prepare()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.new.WriteString("partial"); err != nil {
		t.Fatal(err)
	}
	p.new.Close()
	p.old.Close()
	now := time.Now()
	kept := path + "." + now.Format("20060102-150405")
	if err := os.Link(path, kept); err != nil {
		t.Fatal(err)
	}
	fresh := Capture(path, nil)
	q, err := fresh.Prepare()
	if err != nil {
		t.Fatal(err)
	}
	defer q.Discard()
	if _, err := q.Put(t.Context(), []byte("whole"), now); err != nil {
		t.Fatal(err)
	}
	for file, want := range map[string]string{path: "whole", kept: "old"} {
		if data, err := os.ReadFile(file); err != nil || string(data) != want {
			t.Fatal(file, err)
		}
	}
	if _, err := os.Stat(p.new.Name()); !os.IsNotExist(err) {
		t.Error("orphan update remains")
	}
}

func TestStagingFileMustStillBelongToUpdate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "marshal")
	if err := os.WriteFile(path, []byte("old"), 0755); err != nil {
		t.Fatal(err)
	}
	target := Capture(path, nil)
	p, err := target.Prepare()
	if err != nil {
		t.Fatal(err)
	}
	name := p.new.Name()
	if err := os.Rename(name, name+".moved"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte("replacement"), 0600); err != nil {
		t.Fatal(err)
	}
	_, err = p.Put(t.Context(), []byte("new"), time.Now())
	p.Discard()
	if err == nil || !target.Unchanged() {
		t.Fatal("substituted file installed")
	}
	if data, _ := os.ReadFile(name); string(data) != "replacement" {
		t.Fatal("removed an unrelated file")
	}
}

func TestFailedWriteAndBackupCopy(t *testing.T) {
	path := filepath.Join(t.TempDir(), "marshal")
	if err := os.WriteFile(path, []byte("old"), 0755); err != nil {
		t.Fatal(err)
	}
	target := Capture(path, nil)
	p, err := target.Prepare()
	if err != nil {
		t.Fatal(err)
	}
	defer p.Discard()
	copy := path + ".copy"
	if err := p.copyBackup(copy); err != nil {
		t.Fatal(err)
	}
	if err := p.copyBackup(copy); err == nil {
		t.Fatal("overwrote backup")
	}
	if data, _ := os.ReadFile(copy); string(data) != "old" {
		t.Fatal("incomplete backup")
	}
	p.new.Close()
	if _, err := p.Put(t.Context(), []byte("new"), time.Now()); err == nil || !target.Unchanged() {
		t.Fatal("failed write changed installation")
	}
}
