//go:build unix

package project

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"syscall"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/project/state"
)

func TestEarlierKnown(t *testing.T) {
	o := newOldPlace(t)
	p := openIn(t, t.TempDir(), o.folder)
	if k := p.EarlierKnown(); !reflect.DeepEqual(k, EarlierKnown{}) {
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
		Purpose: "A shop", Accepted: at(5), Rules: []string{"Prices are never negative", "The price list"},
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

	set := func(data string) EarlierKnown {
		t.Helper()
		if _, err := db.Exec(`UPDATE marshal_settings SET data_json = ?`, data); err != nil {
			t.Fatal(err)
		}
		return p.EarlierKnown()
	}
	usual := `"AcceptanceMode":"marshal","ReworkLimit":2,"Control":"free","review_provider":"any","ReviewPolicy":{"finalProvider":"any","finalModel":"required","crossReview":"required","design":"on-demand","conformance":"enforce"},"ProviderLimits":{}`
	same(t, "work with nothing chosen", set(`{"WorkerStallMinutes":15,`+usual+`}`).Work, EarlierWork{})
	same(t, "work", set(`{"worker_stall_off":true,"manual_build_minutes":45,"GlobalCap":5,"ProviderLimits":{"codex":3},"disabled_providers":"agy,codex",
		"worker_models":"claude=big,codex=none","worker_efforts":"claude=high","worker_test_command":"make","AcceptanceMode":"user","ReworkLimit":0,"infra_retry_limit":1}`).Work, EarlierWork{
		AtOnce: 5, Minutes: 45, OfEngine: map[string]int{"codex": 3}, NeverSilent: true, Models: map[string]EarlierStart{"claude": {"", "big", "high"}},
		Off: []string{"agy", "codex"}, TestCommand: true,
		Other: []string{"who accepts finished work", "how often work can be sent back", "what happens when an engine fails"}})
	if w := set(`{"WorkerStallMinutes":30}`).Work; w.Silent != 30 {
		t.Errorf("silence: %+v", w)
	}
	o.write(o.state("notify"), "off\n") // as the first versions wrote it
	o.write(o.state("inject-channel"), `{"revision":1,"values":{"memory-channel":"off"}}`)
	o.write(o.state("marshal-provider"), "opencode\n")
	o.write(o.state("default-provider"), "claude\n")
	if k := set(`{`); k.Leads != "claude" || k.Memory != "off" || k.Notices != "off" || !k.Unread || len(k.Memories) != 3 {
		t.Errorf("damaged settings: %+v", k)
	}

	lock := o.state("runtime-owner.lock")
	o.write(lock, "")
	runs := func(ctx context.Context) <-chan bool { return state.Earlier(p.Folder).Runs(ctx, 5*time.Millisecond) }
	free, stop := context.WithCancel(t.Context())
	defer stop()
	if <-runs(free) {
		t.Error("running without a holder")
	}
	stop()
	f, err := os.Open(lock)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	news := runs(ctx)
	changes := p.EarlierRuns(ctx)
	if !<-changes {
		t.Fatal("the earlier Marshal was not seen")
	}
	if !<-news {
		t.Error("not running although the lock is held")
	}
	f.Close()
	select {
	case held, ok := <-changes:
		if !ok || held {
			t.Fatal("the earlier Marshal did not leave")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("still waiting for the earlier Marshal to leave")
	}
	if <-news {
		t.Error("still running although the lock is free")
	}
	if f, err = os.Open(lock); err != nil { // as one that is started after this one
		t.Fatal(err)
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	if !<-news {
		t.Error("nobody noticed the one that was started later")
	}
	cancel()
	for range news { // until it is closed
	}
}

func TestEarlierSettings(t *testing.T) {
	o := newOldPlace(t)
	h := New()
	if s, err := h.EarlierSettings(); err != nil || !reflect.DeepEqual(s, EarlierSettings{}) {
		t.Errorf("without a file: %+v, %v", s, err)
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "marshal", "preferences.json")
	o.write(file, `{"revision":3,"values":{"crash-reports":"never","web-auto-open":"on","display-theme":"high-contrast","update-check":"off","display-animation":"off","thermal-trigger":"80","thermal-window":"30",
		"codex-home:~/.codex-2":"on","codex-home:~/.codex-3":"on"},"changes":[{"key":"codex-home:~/.codex-3","new":"on"}]}`)
	if s, err := h.EarlierSettings(); err != nil || !reflect.DeepEqual(s, EarlierSettings{CrashReports: "never", OpenWeb: "on", Updates: "off", Movement: "off",
		CodexHome: "~/.codex-3", Other: []string{"the look for high contrast"}}) {
		t.Errorf("%+v, %v", s, err)
	}

	// The choice about heat counts by itself, unless a saved record takes precedence.
	h.KeepIn(t.TempDir())
	guard := func(what string, want HeatGuard) {
		t.Helper()
		if g, err := h.HeatGuard(); err != nil || g != want {
			t.Errorf("%s: %+v, %v", what, g, err)
		}
	}
	guard("of the earlier Marshal", HeatGuard{From: 80, Until: 75, Over: 30 * time.Second})
	o.write(file, `{"values":{"thermal-enabled":"off","thermal-trigger":"70","thermal-release":"60","thermal-window":"5"}}`)
	guard("switched off there", HeatGuard{Off: true, From: 70, Until: 60, Over: 5 * time.Second})
	o.write(file, `{"values":{"thermal-trigger":"300","thermal-release":"200"}}`)
	guard("what makes no sense here", UsualHeatGuard)
	if s, err := h.EarlierSettings(); err != nil || !slices.Equal(s.Other, []string{"the temperatures for a hot computer"}) {
		t.Errorf("%+v, %v", s, err)
	}
	o.write(file, `{"values":{"thermal-enabled":"off"}}`)
	if err := h.PutUser(Record{Kind: "computer", Key: "heat", Bytes: []byte(`{"From":80}`)}); err != nil {
		t.Fatal(err)
	}
	guard("saved here", HeatGuard{From: 80, Until: 75, Over: 30 * time.Second})
	o.write(file, "{")
	if _, err := h.EarlierSettings(); err == nil {
		t.Error("a damaged file was read")
	}
}
