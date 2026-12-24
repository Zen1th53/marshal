//go:build unix

package project

import (
	"os"
	"path/filepath"
	"reflect"
	"syscall"
	"testing"
	"time"
)

func TestEarlierKnown(t *testing.T) {
	o := newOldPlace(t)
	p := openIn(t, t.TempDir(), o.folder)
	if k := p.EarlierKnown(); !reflect.DeepEqual(k, EarlierKnown{}) || p.EarlierRunning() {
		t.Errorf("never used, and yet %+v", k)
	}

	db := o.base(o.state("state.db"), o.sample("state.sql")+o.sample("known.sql"))
	before := o.files()
	k := p.EarlierKnown()
	at := func(day int) time.Time { return time.Date(2026, 1, day, 0, 0, 0, 0, time.UTC) }
	same(t, "memories", k.Memories, []EarlierMemory{
		{"MEM-1", "Tabs", "Indent with tabs", "preference", true, at(1)},
		{"MEM-2", "", "The shop closes at six", "note", false, at(2)},
		{"MEM-3", "Port", "Use 8080", "decision", true, at(3)},
	})
	same(t, "map", k.Map, &EarlierMap{
		Purpose: "A shop", Revision: 2, Accepted: at(5), Rules: []string{"Prices are never negative", "The price list"},
		Parts: []EarlierPart{
			{"shop", "Sells", "", []string{"shop"}},
			{"price", "Knows prices", "shop", []string{"shop/price/*"}},
			{"mail", "Writes letters", "", []string{"mail.go"}},
		},
		Lines: []EarlierLine{
			{From: "mail", To: "shop", Label: "asks for the bill", Stated: true},
			{From: "shop", To: "mail", Planned: true},
			{From: "shop", To: "price", Label: "Price"},
		},
	})
	same(t, "start", k.Start, EarlierStart{"codex", "best", "high"})
	same(t, "files", o.files(), before)
	if _, err := db.Exec(`UPDATE marshal_settings SET data_json = '{"marshal_model_provider":"codex"}'`); err != nil {
		t.Fatal(err)
	}
	same(t, "start without a choice", p.EarlierKnown().Start, EarlierStart{})
	if lines, err := p.LastLines(9); err != nil || len(lines) != 0 {
		t.Errorf("journal: %v, %v", lines, err)
	}

	lock := o.state("runtime-owner.lock")
	o.write(lock, "")
	if p.EarlierRunning() {
		t.Error("running without a holder")
	}
	f, err := os.Open(lock)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	if !p.EarlierRunning() {
		t.Error("not running although the lock is held")
	}
	f.Close()
}

func TestEarlierSettings(t *testing.T) {
	o := newOldPlace(t)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(o.home, "config"))
	h := New()
	if s, err := h.EarlierSettings(); err != nil || s != (EarlierSettings{}) {
		t.Errorf("without a file: %+v, %v", s, err)
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "marshal", "preferences.json")
	o.write(file, `{"revision":3,"values":{"crash-reports":"never","web-auto-open":"on","display-theme":"high-contrast"},"changes":[]}`)
	if s, err := h.EarlierSettings(); err != nil || s != (EarlierSettings{CrashReports: "never", OpenWeb: "on"}) {
		t.Errorf("%+v, %v", s, err)
	}
	o.write(file, "{")
	if _, err := h.EarlierSettings(); err == nil {
		t.Error("a damaged file was read")
	}
}
