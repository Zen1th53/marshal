package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/hostwatch"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/tui/board/console"
	"github.com/Zen1th53/marshal/internal/webboard"
)

func TestMachineWarningOnTheConsole(t *testing.T) {
	w := quitTestWorkspace(t)
	defer w.Close()
	h := newHostWatcher(nil)
	w.hostWatch.Store(h)
	w.configureHostWatcher(h)
	w.repaint = make(chan struct{}, 1)
	b := vm.Board{Top: vm.TopBar{WorkMode: string(marshal.WorkModeManual)}}
	at := time.Now()
	paint := func(hot bool) string {
		at = at.Add(time.Millisecond)
		h.ring.Push(hostwatch.Sample{At: at, CPUPackageTempC: 91, CPUPackageTempCKnown: true})
		h.mu.Lock()
		h.state.ActiveRules = map[string]bool{ruleThermal: hot}
		h.mu.Unlock()
		a := consoleAttention{w: w}
		if card := a.render(console.ThreadView{Cols: 80, Rows: 20, Plain: true}, true, b); len(card) != 0 {
			t.Fatalf("the warning is drawn as a card: %q", card)
		}
		return strings.Join(a.warning, "\n")
	}
	if got := paint(false); got != "" {
		t.Fatalf("a cool machine warns: %q", got)
	}
	got := paint(true)
	// The Web Board joins the same three texts in the same order.
	last := 0
	for _, part := range []string{"The machine is hot · CPU at 91 °C", "Consider fewer workers until it cools"} {
		i := strings.Index(got, part)
		if i < last {
			t.Fatalf("missing %q in %q", part, got)
		}
		last = i
	}
	// An idle screen is painted again when only the warning changes.
	for _, low := range []bool{true, false} {
		h.mu.Lock()
		h.state.ActiveRules = map[string]bool{ruleMemory: low}
		h.mu.Unlock()
		h.changed(false)
		select {
		case <-w.repaint:
		default:
			t.Fatalf("no repaint for low memory %t", low)
		}
	}
	b.Top.WorkMode = string(marshal.WorkModeAuto)
	if got := paint(true); got != "" {
		t.Fatalf("the warning shows in Auto mode: %q", got)
	}
	b.Top.WorkMode = string(marshal.WorkModeManual)
	if got := paint(false); got != "" {
		t.Fatalf("the warning stays: %q", got)
	}
}

func TestImportedMemoriesCard(t *testing.T) {
	w, rt := receiptTestWorkspace(t, "imported-memories")
	w.crashAsk.once.Do(func() {})
	w.v2m.running = true
	// Only this test reads the count.
	w.v2CardState().imported.readAt = time.Now().Add(time.Hour)
	read := func() (v2Decision, bool) {
		w.readImportedMemories(t.Context())
		found, _ := w.v2Candidates(nil, time.Now(), nil, nil, nil, "")
		for _, d := range found {
			if d.kind == decisionImportedMemories {
				return d, true
			}
		}
		return v2Decision{}, false
	}
	write := func(id string) {
		now := time.Now().UTC().Truncate(time.Second)
		rec := model.MemoryRecordV2{ID: id, ProjectID: rt.ProjectID(), Kind: model.MemoryKindDecision, Lifecycle: model.MemoryCandidate, Confidence: model.ConfidenceInferred, Authority: model.AuthorityAgent, Title: "Use tabs", Body: "Indent Go code with tabs.", Scope: string(model.ScopeProject), ScopeID: rt.ProjectID(), ObservedAt: now, IngestedAt: now, ValidFrom: now, CreatedAt: now, UpdatedAt: now, Source: model.MemorySource{Kind: "external"}}
		rec.ContentDigest = rec.CanonicalDigest()
		if err := w.store.WriteMemoryV2(t.Context(), rec); err != nil {
			t.Fatal(err)
		}
	}
	write("MEM-0a1b")
	if d, ok := read(); ok {
		t.Fatalf("asked without an import: %q", d.card.Title)
	}
	write("MEM-IMPORT-01")
	if d, ok := read(); !ok || d.card.Title != "1 imported memory to review" {
		t.Fatalf("one import: %q", d.card.Title)
	}
	write("MEM-IMPORT-02")
	d, ok := read()
	if !ok || d.card.Title != "2 imported memories to review" || len(decisionChoices(d)) != 2 {
		t.Fatalf("two imports: %+v", d.card)
	}
	a := consoleAttention{w: w}
	paint := func() string {
		return strings.Join(a.render(console.ThreadView{Cols: 80, Rows: 20, Plain: true}, true), "\n")
	}
	choose := func(value string) console.AttentionResult {
		t.Helper()
		if card := paint(); !strings.Contains(card, "2 imported memories to review") {
			t.Fatalf("no card:\n%s", card)
		}
		q := w.attentionQueue()
		for id, item := range q.decisions {
			for _, c := range item.card.Choices {
				if item.kind == decisionImportedMemories && c.Value == value {
					return a.submit(console.AttentionAnswer{ID: id, Choice: c})
				}
			}
		}
		t.Fatalf("no choice %s", value)
		return console.AttentionResult{}
	}
	if got := choose("allow"); got.Sent || got.Stale || !w.memView.Load() {
		t.Fatalf("Review must open Memory and leave the card usable: %+v", got)
	}
	w.closeMemoryView()
	if got := choose("deny"); !got.Sent {
		t.Fatalf("Not now after Review: %+v", got)
	}
	if _, ok := read(); ok {
		t.Fatal("the card stays after Not now")
	}
	write("MEM-IMPORT-03")
	if d, ok := read(); !ok || d.card.Title != "3 imported memories to review" {
		t.Fatalf("a new import: %q", d.card.Title)
	}
}

func TestWebClaudeSwitchAndPin(t *testing.T) {
	t.Setenv("MARSHAL_NO_USAGE_PROBES", "")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	w, rt := receiptTestWorkspace(t, "web-owner-settings")
	act := func(id, key, value string) webboard.Result {
		t.Helper()
		state := w.webSettingsStateContext(t.Context())
		for _, c := range state.Capabilities {
			if c.Target.ID != key {
				continue
			}
			i := store.WebIntent{ProjectID: state.ProjectID, ProjectEpoch: webboard.SettingsEpoch(state.Fence), Owner: "owner", Session: "browser", RequestID: id, Digest: key + value, Op: c.Op, Key: key, TargetKind: c.Target.Kind, Value: value, Revision: c.Revision}
			if _, err := w.store.AdmitWebSetting(t.Context(), i); err != nil {
				t.Fatal(err)
			}
			return w.webSetting(webboard.Action{Kind: "cmd", Command: &i, Commit: func(effect func() webboard.Result) webboard.Result { return effect() }})
		}
		t.Fatalf("%s is not offered", key)
		return webboard.Result{}
	}
	if got := act("00112233445566778899aabbccddee31", settingscatalog.ReadClaudeLimitsKey, "off"); got.Status != "done" || !strings.Contains(got.Text, "within a few seconds") {
		t.Fatalf("switch: %+v", got)
	}
	path, err := settingscatalog.PreferencesPath()
	if err != nil {
		t.Fatal(err)
	}
	if p, err := settingscatalog.ReadPreferences(path); err != nil || settingscatalog.Preference(p, settingscatalog.ReadClaudeLimitsKey) != "off" {
		t.Fatalf("the switch was not saved: %v", err)
	}
	rows := pinnableRows()
	if len(rows) == 0 {
		t.Fatal("no setting can be pinned")
	}
	if got := act("00112233445566778899aabbccddee32", settingPinKey, rows[0]); got.Status != "done" {
		t.Fatalf("pin %s: %+v", rows[0], got)
	}
	intents, err := w.store.SettingIntents(t.Context(), rt.ProjectID())
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range pinnedKeys(rows[0]) {
		if i, ok := intents.Find(key); !ok || i.Reason != store.SettingIntentKept {
			t.Fatalf("%s is not pinned: %+v", key, i)
		}
	}
	if got := act("00112233445566778899aabbccddee33", settingPinKey, "work-mode"); got.Status != "refused" {
		t.Fatalf("a setting of the owner was pinned: %+v", got)
	}
}
