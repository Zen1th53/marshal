package webboard

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/store"
)

const testMemoryDigest = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

// fakeMemorySource records the queries it was asked and serves one record.
type fakeMemorySource struct {
	mu      sync.Mutex
	queries []MemoryQuery
}

func (f *fakeMemorySource) source() MemorySource {
	return MemorySource{
		List: func(_ context.Context, q MemoryQuery) (MemoryList, error) {
			f.mu.Lock()
			f.queries = append(f.queries, q)
			f.mu.Unlock()
			return MemoryList{
				Entries: []MemoryEntry{{ID: "MEM-0a1b", Title: "Use tabs", Category: "decision", Lifecycle: "durable", Authority: "agent", Revision: 3, ContentDigest: testMemoryDigest, Snippet: "token sk-ant-api03-abcdefghijklmnopqrstuvwxyz0123456789", Actions: []string{"confirm", "edit", "tombstone"}}},
				Next:    "cursor-1",
				Counts:  MemoryCounts{Confirmed: 2, AwaitingConfirmation: 1, Candidates: 4, Mandatory: MemoryMandatory{Percent: 12}},
			}, nil
		},
		Record: func(_ context.Context, id string) (MemoryRecord, error) {
			if id != "MEM-0a1b" {
				return MemoryRecord{}, model.ErrNotFound
			}
			return MemoryRecord{MemoryEntry: MemoryEntry{ID: id, Title: "Use tabs", Category: "decision"}, Body: "Indent with tabs.\nNever spaces.", CreatedAt: time.Unix(1, 0).UTC()}, nil
		},
	}
}

func readBody(t *testing.T, r *http.Response) string {
	t.Helper()
	b, err := io.ReadAll(r.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestMemoryListAndRecordRequireBearer(t *testing.T) {
	s := startTest(t, nil)
	for _, path := range []string{"/api/memory", "/api/memory/record?id=MEM-0a1b"} {
		if r := get(t, s, http.MethodGet, path, "", ""); r.StatusCode != http.StatusUnauthorized {
			t.Fatalf("%s without bearer: %d", path, r.StatusCode)
		}
		if r := get(t, s, http.MethodGet, path, "", "wrong"); r.StatusCode != http.StatusUnauthorized {
			t.Fatalf("%s with a wrong bearer: %d", path, r.StatusCode)
		}
		// Not configured: unavailable, never empty data.
		if r := get(t, s, http.MethodGet, path, "", s.token); r.StatusCode != http.StatusServiceUnavailable {
			t.Fatalf("%s before ConfigureMemory: %d", path, r.StatusCode)
		}
		if r := get(t, s, http.MethodGet, path, "evil.example:80", s.token); r.StatusCode != http.StatusMisdirectedRequest {
			t.Fatalf("%s with a foreign Host: %d", path, r.StatusCode)
		}
		if r := get(t, s, http.MethodPost, path, "", s.token); r.StatusCode != http.StatusMethodNotAllowed {
			t.Fatalf("%s by POST: %d", path, r.StatusCode)
		}
	}
	f := &fakeMemorySource{}
	s.ConfigureMemory(f.source())
	r := get(t, s, http.MethodGet, "/api/memory?view=awaiting&category=decision&q=tabs&limit=10&after=cursor-0", "", s.token)
	checkHeaders(t, "memory list", r)
	if r.StatusCode != 200 {
		t.Fatalf("memory list: %d %s", r.StatusCode, readBody(t, r))
	}
	var list map[string]any
	body := readBody(t, r)
	if err := json.Unmarshal([]byte(body), &list); err != nil {
		t.Fatal(err)
	}
	counts, _ := list["counts"].(map[string]any)
	if list["next"] != "cursor-1" || counts["awaiting_confirmation"] != float64(1) || counts["confirmed"] != float64(2) {
		t.Fatalf("memory list JSON names: %s", body)
	}
	entry := list["entries"].([]any)[0].(map[string]any)
	for _, key := range []string{"id", "title", "category", "lifecycle", "authority", "revision", "contentDigest", "snippet", "actions", "mandatory"} {
		if _, ok := entry[key]; !ok {
			t.Fatalf("entry lacks %q: %s", key, body)
		}
	}
	if strings.Contains(body, "sk-ant-api03") {
		t.Fatalf("snippet not redacted: %s", body)
	}
	f.mu.Lock()
	got := f.queries[len(f.queries)-1]
	f.mu.Unlock()
	if got != (MemoryQuery{View: "awaiting", Category: "decision", Query: "tabs", After: "cursor-0", Limit: 10}) {
		t.Fatalf("query passed on as %+v", got)
	}
	if r := get(t, s, http.MethodGet, "/api/memory", "", s.token); r.StatusCode != 200 {
		t.Fatal(r.StatusCode)
	}
	f.mu.Lock()
	got = f.queries[len(f.queries)-1]
	f.mu.Unlock()
	if got.View != "active" || got.Limit != 25 {
		t.Fatalf("defaults: %+v", got)
	}
	r = get(t, s, http.MethodGet, "/api/memory/record?id=MEM-0a1b", "", s.token)
	if r.StatusCode != 200 {
		t.Fatal(r.StatusCode)
	}
	var rec MemoryRecord
	if err := json.Unmarshal([]byte(readBody(t, r)), &rec); err != nil || rec.Body != "Indent with tabs.\nNever spaces." {
		t.Fatalf("record: %+v %v", rec, err)
	}
	if r := get(t, s, http.MethodGet, "/api/memory/record?id=MEM-ffff", "", s.token); r.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown record: %d", r.StatusCode)
	}
	q, _ := http.NewRequest(http.MethodGet, "http://"+s.Addr()+"/api/memory", nil)
	q.Header.Set("Authorization", "Bearer "+s.token)
	q.Header.Set("Origin", "https://other.invalid")
	resp, err := noRedirect.Do(q)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("cross-origin read: %d", resp.StatusCode)
	}
}

func TestMemoryEndpointsRejectBadParams(t *testing.T) {
	s := startTest(t, nil)
	f := &fakeMemorySource{}
	s.ConfigureMemory(f.source())
	for _, path := range []string{
		"/api/memory?view=everything",
		"/api/memory?category=gossip",
		"/api/memory?category=Decision",
		"/api/memory?limit=0",
		"/api/memory?limit=51",
		"/api/memory?limit=ten",
		"/api/memory?q=" + strings.Repeat("a", 257),
		"/api/memory?q=a%00b",
		"/api/memory?q=%ff",
		"/api/memory?view=all&view=active",
		"/api/memory?unknown=1",
		"/api/memory/record",
		"/api/memory/record?id=",
		"/api/memory/record?id=mem-0a1b",
		"/api/memory/record?id=MEM-0a1b%2F..",
		"/api/memory/record?id=MEM-" + strings.Repeat("a", 260),
		"/api/memory/record?id=MEM-0a1b&id=MEM-0a1c",
		"/api/memory/record?id=MEM-0a1b&extra=1",
	} {
		if r := get(t, s, http.MethodGet, path, "", s.token); r.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: %d, want 400", path, r.StatusCode)
		}
	}
	f.mu.Lock()
	n := len(f.queries)
	f.mu.Unlock()
	if n != 0 {
		t.Fatalf("an invalid query reached the source %d times", n)
	}
	for _, path := range []string{"/api/memory?q=" + strings.Repeat("a", 256), "/api/memory?limit=50&view=all", "/api/memory?category="} {
		if r := get(t, s, http.MethodGet, path, "", s.token); r.StatusCode != 200 {
			t.Errorf("%s: %d, want 200", path, r.StatusCode)
		}
	}
}

func memoryCommand(op string, p SettingPayload) Command {
	return Command{RequestID: "00112233445566778899aabbccddeeff", Target: Target{Kind: "memory", ID: "project"}, Op: op, ProjectID: "project", Payload: p}
}

func TestMemoryCommandPayloadValidation(t *testing.T) {
	base := SettingPayload{Key: "MEM-0a1b", MemoryRevision: 7, MemoryDigest: testMemoryDigest}
	with := func(change func(*SettingPayload)) SettingPayload {
		p := base
		change(&p)
		return p
	}
	good := []Command{
		memoryCommand("memory/confirm", base),
		memoryCommand("memory/confirm", with(func(p *SettingPayload) { p.Category = "requirement"; p.Reason = "agreed in review" })),
		memoryCommand("memory/edit", with(func(p *SettingPayload) {
			p.Title, p.Body, p.Category = "Use tabs", strings.Repeat("é", 8192), "preference"
		})),
		memoryCommand("memory/reject", base),
		memoryCommand("memory/reject", with(func(p *SettingPayload) { p.Reason = "duplicate" })),
		memoryCommand("memory/tombstone", with(func(p *SettingPayload) { p.Reason = "superseded by the new style guide" })),
	}
	for _, c := range good {
		if !validCommandTarget(c) || !validMemoryPayload(c) {
			t.Errorf("valid %s refused: %+v", c.Op, c.Payload)
		}
	}
	bad := map[string]Command{
		"wrong target id":       func() Command { c := memoryCommand("memory/confirm", base); c.Target.ID = "MEM-0a1b"; return c }(),
		"capability revision":   func() Command { c := memoryCommand("memory/confirm", base); c.Revision = 7; return c }(),
		"run binding":           func() Command { c := memoryCommand("memory/confirm", base); c.RunID = "run"; return c }(),
		"unknown op":            memoryCommand("memory/promote", base),
		"bad id":                memoryCommand("memory/confirm", with(func(p *SettingPayload) { p.Key = "../MEM" })),
		"negative revision":     memoryCommand("memory/confirm", with(func(p *SettingPayload) { p.MemoryRevision = -1 })),
		"short digest":          memoryCommand("memory/confirm", with(func(p *SettingPayload) { p.MemoryDigest = "abc" })),
		"upper digest":          memoryCommand("memory/confirm", with(func(p *SettingPayload) { p.MemoryDigest = strings.ToUpper(testMemoryDigest) })),
		"bad category":          memoryCommand("memory/confirm", with(func(p *SettingPayload) { p.Category = "gossip" })),
		"confirm with body":     memoryCommand("memory/confirm", with(func(p *SettingPayload) { p.Body = "x" })),
		"confirm with value":    memoryCommand("memory/confirm", with(func(p *SettingPayload) { p.Value = "x" })),
		"confirm with provider": memoryCommand("memory/confirm", with(func(p *SettingPayload) { p.Provider = "codex" })),
		"edit without title":    memoryCommand("memory/edit", with(func(p *SettingPayload) { p.Body = "b" })),
		"edit without body":     memoryCommand("memory/edit", with(func(p *SettingPayload) { p.Title = "t" })),
		"edit long title":       memoryCommand("memory/edit", with(func(p *SettingPayload) { p.Title, p.Body = strings.Repeat("t", 257), "b" })),
		"edit two-line title":   memoryCommand("memory/edit", with(func(p *SettingPayload) { p.Title, p.Body = "a\nb", "b" })),
		"edit long body":        memoryCommand("memory/edit", with(func(p *SettingPayload) { p.Title, p.Body = "t", strings.Repeat("b", 16<<10+1) })),
		"edit invalid utf8":     memoryCommand("memory/edit", with(func(p *SettingPayload) { p.Title, p.Body = "t", "b\xff" })),
		"reject with category":  memoryCommand("memory/reject", with(func(p *SettingPayload) { p.Category = "note" })),
		"tombstone no reason":   memoryCommand("memory/tombstone", base),
		"tombstone long reason": memoryCommand("memory/tombstone", with(func(p *SettingPayload) { p.Reason = strings.Repeat("r", 2001) })),
	}
	for name, c := range bad {
		if validCommandTarget(c) && validMemoryPayload(c) {
			t.Errorf("%s admitted: %+v", name, c)
		}
	}
	// Memory fields on a work op are refused, as on team, architecture and
	// settings ops.
	work := Command{Op: "task/retry", Target: Target{Kind: "task", ID: "t"}, RunID: "run", AttemptID: "a", Payload: SettingPayload{MemoryDigest: testMemoryDigest}}
	if validWorkPayload(work) {
		t.Error("memory fields on a work op are admitted")
	}
	chat := Command{Op: "run/chat.send", Target: Target{Kind: "run", ID: "run"}, RunID: "run", AttemptID: "a", Payload: SettingPayload{Text: "hi", Body: "smuggled"}}
	if validWorkPayload(chat) {
		t.Error("memory fields on a chat message are admitted")
	}
	team := Command{Op: "team/architecture.open", Target: Target{Kind: "team", ID: "x"}, AttemptID: "a", Payload: SettingPayload{Category: "decision"}}
	if validTeamPayload(team) {
		t.Error("memory fields on a team op are admitted")
	}
	if validFindingStatusPayload(SettingPayload{Value: "open", Title: "x"}) {
		t.Error("memory fields on a finding status are admitted")
	}
	// Through the HTTP door: memory fields on a setting are refused before
	// any token is read.
	h := newSettingsHarness(t)
	req := h.command("00112233445566778899aabbccddee01")
	req.Payload.MemoryRevision = 3
	req.Preview = true
	if w := h.send(req, "http://"+h.s.addr); w.Code != 400 {
		t.Fatalf("memory fields on settings/set: %d %s", w.Code, w.Body.String())
	}
}

func TestMemoryCommandsAdmittedAndReceipted(t *testing.T) {
	h := newSettingsHarness(t)
	var caps []SettingCapability
	for _, op := range MemoryOps {
		caps = append(caps, SettingCapability{Op: op, Target: Target{Kind: "memory", ID: "project"}})
	}
	h.s.settings.Load().Source = func() SettingsState {
		return SettingsState{ProjectID: "project", Fence: "session", Capabilities: append([]SettingCapability(nil), caps...)}
	}
	var mu sync.Mutex
	var seen []store.WebIntent
	var admitted []SettingPayload
	h.s.sink = func(_ context.Context, a Action) Result {
		return a.Commit(func() Result {
			i := *a.Command
			p, err := AdmittedMemoryPayload(i.Value, a.Memory)
			if err != nil {
				return Result{Status: "refused"}
			}
			mu.Lock()
			admitted = append(admitted, p)
			mu.Unlock()
			if err := h.st.StartWebRequest(context.Background(), i, i.Key); err != nil {
				return Result{Status: "refused"}
			}
			mu.Lock()
			seen = append(seen, i)
			mu.Unlock()
			_ = h.st.FinishWebRequest(context.Background(), i, store.WebReceipt{RequestID: i.RequestID, Status: "applied", Code: "applied", Result: "Confirmed " + i.Key + " as owner memory."})
			return Result{Status: "done", Text: "Confirmed " + i.Key + " as owner memory."}
		})
	}
	capFor := func(op string) SettingCapability {
		for _, c := range h.s.settingsForFrame().Capabilities {
			if c.Op == op {
				return c
			}
		}
		t.Fatalf("no capability for %s", op)
		return SettingCapability{}
	}
	send := func(req actRequest) actRequest {
		t.Helper()
		req.Preview = true
		req.Token = capFor(req.Op).Token
		w := h.send(req, "http://"+h.s.addr)
		if w.Code != 200 {
			t.Fatalf("%s preview: %d %s", req.Op, w.Code, w.Body.String())
		}
		var res struct {
			Confirmation Confirmation `json:"confirmation"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
			t.Fatal(err)
		}
		req.Preview, req.Confirmation, req.Token = false, &res.Confirmation, capFor(req.Op).Token
		return req
	}
	payload := SettingPayload{Key: "MEM-0a1b", MemoryRevision: 7, MemoryDigest: testMemoryDigest, Category: "decision", Reason: "agreed"}
	req := send(actRequest{Action: "cmd", Command: memoryCommand("memory/confirm", payload)})
	// The confirmation binds the record's revision and digest.
	changed := req
	changed.Payload.MemoryRevision = 8
	if w := h.send(changed, "http://"+h.s.addr); w.Code != 409 {
		t.Fatalf("confirmation accepted another memory revision: %d", w.Code)
	}
	w := h.send(req, "http://"+h.s.addr)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	var receipt store.WebReceipt
	if err := json.Unmarshal(w.Body.Bytes(), &receipt); err != nil {
		t.Fatal(err)
	}
	if receipt.Status != "applied" || receipt.Result != "Confirmed MEM-0a1b as owner memory." {
		t.Fatalf("receipt %+v", receipt)
	}
	mu.Lock()
	got := seen[0]
	mu.Unlock()
	// The journal keeps the binding and a digest; the text reaches the
	// command in memory only.
	mu.Lock()
	carried := admitted[0]
	mu.Unlock()
	if got.Key != "MEM-0a1b" || got.TargetKind != "memory" || got.Revision != 0 || carried != payload || got.Value != MemoryJournalValue(payload) || strings.Contains(got.Value, "agreed") {
		t.Fatalf("intent %+v carried %+v", got, carried)
	}
	// The same request again recovers its receipt.
	if w := h.send(req, "http://"+h.s.addr); w.Code != 200 {
		t.Fatalf("receipt replay: %d", w.Code)
	}
	// Edit carries a 16 KiB body through the act body limit.
	edit := payload
	edit.Category, edit.Reason, edit.Title, edit.Body = "", "", "Use tabs", strings.Repeat("\"", 16<<10-64)+"token=sk-test-0123456789abcdefghijklmn"
	cmd := memoryCommand("memory/edit", edit)
	cmd.RequestID = "00112233445566778899aabbccddee02"
	req = send(actRequest{Action: "cmd", Command: cmd})
	if w := h.send(req, "http://"+h.s.addr); w.Code != 200 {
		t.Fatalf("edit: %d %s", w.Code, w.Body.String())
	}
	tomb := SettingPayload{Key: "MEM-0a1c", MemoryRevision: 1, MemoryDigest: testMemoryDigest, Reason: "obsolete"}
	cmd = memoryCommand("memory/tombstone", tomb)
	cmd.RequestID = "00112233445566778899aabbccddee03"
	req = send(actRequest{Action: "cmd", Command: cmd})
	if w := h.send(req, "http://"+h.s.addr); w.Code != 200 {
		t.Fatalf("tombstone: %d %s", w.Code, w.Body.String())
	}
	mu.Lock()
	n := len(seen)
	journaled, editAdmitted := seen[1].Value, admitted[1]
	tombJournaled := ""
	if n > 2 {
		tombJournaled = seen[2].Value
	}
	mu.Unlock()
	if n != 3 {
		t.Fatalf("%d memory ops reached the sink, want 3", n)
	}
	// No field of any stored intent carries the owner's text.
	mu.Lock()
	for _, i := range seen {
		raw, err := json.Marshal(i)
		if err != nil {
			t.Fatal(err)
		}
		for _, text := range []string{"agreed", "obsolete", "sk-test-", "Use tabs"} {
			if strings.Contains(string(raw)+i.Owner+i.Session+i.Digest, text) {
				t.Errorf("%s intent carries %q", i.Op, text)
			}
		}
	}
	mu.Unlock()
	// A tombstone's reason is owner text too: the journal keeps its digest.
	if strings.Contains(tombJournaled, "obsolete") || tombJournaled != MemoryJournalValue(tomb) {
		t.Fatalf("tombstone journal value %q", tombJournaled)
	}
	// The edited body, and the secret-like text in it, never reaches the
	// settings journal row; the command still gets the whole body.
	if strings.Contains(journaled, "sk-test-") || strings.Contains(journaled, "Use tabs") || len(journaled) > 512 || editAdmitted.Body != edit.Body {
		t.Fatalf("edit journal value %d bytes %.200q", len(journaled), journaled)
	}
	// A payload that differs from what the journal recorded is refused.
	tampered := edit
	tampered.Body = "something else"
	if _, err := AdmittedMemoryPayload(journaled, &tampered); err == nil {
		t.Fatal("a payload unlike its journal value was admitted")
	}
	if _, err := AdmittedMemoryPayload(journaled, nil); err == nil {
		t.Fatal("a journal value without its payload was admitted")
	}
	// A memory payload under a token minted for another op is refused.
	bad := memoryCommand("memory/reject", SettingPayload{Key: "MEM-0a1b", MemoryRevision: 7, MemoryDigest: testMemoryDigest})
	bad.RequestID = "00112233445566778899aabbccddee04"
	breq := actRequest{Action: "cmd", Command: bad, Token: capFor("memory/confirm").Token}
	breq.Preview = true
	if w := h.send(breq, "http://"+h.s.addr); w.Code != 409 {
		t.Fatalf("token crossed ops: %d", w.Code)
	}
}

func TestPageHasMemoryRouteAndNoTerminalOnlyMemoryLine(t *testing.T) {
	html, err := pageFS.ReadFile("page/index.html")
	if err != nil {
		t.Fatal(err)
	}
	script, err := pageFS.ReadFile("page/app.js")
	if err != nil {
		t.Fatal(err)
	}
	page, js := string(html), string(script)
	for _, want := range []string{`href="#memory"`, `id="n-memory"`, `id="s-memory"`, `id="memory-confirm"`, `<li>The Security and Verify views (open from <kbd>Ctrl+K</kbd>)</li>`} {
		if !strings.Contains(page, want) {
			t.Errorf("index.html lacks %s", want)
		}
	}
	if strings.Contains(page, "The security, verify and memory views") {
		t.Error("the page still says memory is terminal-only")
	}
	if strings.Index(page, `id="n-memory"`) < strings.Index(page, `id="n-architecture"`) {
		t.Error("Memory is not listed after Architecture")
	}
	for _, want := range []string{`"memory"`, `memory: "Memory"`, "function renderMemory(", "function memoryConfirm(", `"/api/memory`, `"memory-confirm"`} {
		if !strings.Contains(js, want) {
			t.Errorf("app.js lacks %s", want)
		}
	}
	// Record text is never parsed as HTML.
	start := strings.Index(js, "// ---- Memory")
	end := strings.Index(js, "// ---- end Memory")
	if start < 0 || end < start {
		t.Fatal("app.js has no delimited Memory section")
	}
	if section := js[start:end]; strings.Contains(section, "innerHTML") || strings.Contains(section, "insertAdjacentHTML") || strings.Contains(section, "outerHTML") {
		t.Error("the Memory section writes HTML")
	}
}

func TestMemoryPageBindsRecordRevisionAndDigest(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is needed for page interaction checks")
	}
	if out, err := exec.Command(node, "testdata/memory.cjs").CombinedOutput(); err != nil {
		t.Fatalf("memory page: %v\n%s", err, out)
	}
}

// A cursor the owner list refuses is a bad request, not an outage.
func TestMemoryListRefusedCursorIsBadRequest(t *testing.T) {
	s := startTest(t, nil)
	s.ConfigureMemory(MemorySource{
		List: func(context.Context, MemoryQuery) (MemoryList, error) {
			return MemoryList{}, fmt.Errorf("%w: invalid list cursor", model.ErrInvalid)
		},
		Record: func(context.Context, string) (MemoryRecord, error) { return MemoryRecord{}, model.ErrNotFound },
	})
	if r := get(t, s, http.MethodGet, "/api/memory?after=stale-cursor", "", s.token); r.StatusCode != http.StatusBadRequest {
		t.Fatalf("refused cursor: %d, want 400", r.StatusCode)
	}
}
