package bugreport

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestSigGoldenVectors(t *testing.T) {
	ten := make([]string, 10)
	for i := range ten {
		ten[i] = fmt.Sprintf("github.com/Zen1th53/marshal/internal/x.F%d", i)
	}
	for _, tc := range []struct {
		kind, class string
		stack       []string
		want        string
	}{
		{"panic", "runtime.nil_deref", nil, "5bfb7ac97850bc43"},
		{"panic", "runtime.nil_deref", []string{}, "5bfb7ac97850bc43"},
		{"panic", "runtime.nil_deref", []string{"github.com/Zen1th53/marshal/internal/cli.(*command).tui", "github.com/Zen1th53/marshal/internal/cli.Execute"}, "1dfdee75003cd87a"},
		// Only the top 8 entries count.
		{"tui_exit", "exit_2", ten, "797a1afdc47a14e5"},
		{"tui_exit", "exit_2", ten[:8], "797a1afdc47a14e5"},
	} {
		if got := Sig(tc.kind, tc.class, tc.stack); got != tc.want {
			t.Errorf("Sig(%q, %q, %d frames) = %s, want %s", tc.kind, tc.class, len(tc.stack), got, tc.want)
		}
	}
}

func TestNewReportIDFormat(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 200; i++ {
		id := NewReportID()
		if !ValidReportID(id) {
			t.Fatalf("invalid id %q", id)
		}
		seen[id] = true
	}
	if len(seen) < 199 {
		t.Fatalf("ids repeat: %d distinct of 200", len(seen))
	}
	for _, bad := range []string{"MR-abcdefgh", "MR-ABCDEFG", "MR-ABCDEFG1", "XX-ABCDEFGH", "MR-ABCDEFGHI"} {
		if ValidReportID(bad) {
			t.Fatalf("accepted %q", bad)
		}
	}
}

func samplePayload() Payload {
	stack := []string{"github.com/Zen1th53/marshal/internal/tui.(*Workspace).Update", "github.com/Zen1th53/marshal/internal/tui.(*Workspace).Run.func1"}
	return Payload{
		Schema: 1, ReportID: "MR-ABCD2345", Sig: Sig("panic", "runtime.nil_deref", stack), Kind: "panic",
		ErrorClass: "runtime.nil_deref", Version: "v0.6.2", Commit: "77ab4434c323f7ca5146b4ee737a8436670457aa",
		BuildDate: "2026-12-01T10:00:00Z", Edition: "default", SchemaVersion: "57", OS: "darwin", Arch: "arm64",
		GoVersion: "go1.26.11", TmuxVersion: "3.5a", TermProgram: "ghostty",
		Providers:  []Provider{{Name: "claude", Version: "2.1.0", Login: "logged_in"}},
		Stack:      stack,
		OccurredAt: "2026-12-07T10:11:00Z",
	}
}

func TestPayloadKeysAreExactlyTheContract(t *testing.T) {
	data, err := samplePayload().Marshal()
	if err != nil {
		t.Fatal(err)
	}
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(data, &keys); err != nil {
		t.Fatal(err)
	}
	var got []string
	for key := range keys {
		got = append(got, key)
	}
	if len(got) != len(PayloadKeys) {
		t.Fatalf("keys %v, want %v", got, PayloadKeys)
	}
	for _, key := range PayloadKeys {
		if _, ok := keys[key]; !ok {
			t.Fatalf("missing %s in %s", key, data)
		}
	}
	// Field order follows the contract.
	last := -1
	for _, key := range PayloadKeys {
		i := strings.Index(string(data), `"`+key+`":`)
		if i < last {
			t.Fatalf("key %s out of order in %s", key, data)
		}
		last = i
	}
}

func TestEmptyListsEncodeAsArrays(t *testing.T) {
	p := samplePayload()
	p.Providers = []Provider{}
	p.Stack = []string{}
	p.Sig = Sig(p.Kind, p.ErrorClass, p.Stack)
	data, err := p.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"providers":[]`) || !strings.Contains(string(data), `"stack":[]`) {
		t.Fatalf("empty lists not arrays: %s", data)
	}
	p.Stack = nil
	if err := p.Validate(); err == nil {
		t.Fatal("nil stack would encode as null and was accepted")
	}
}

func TestPayloadValidationRejects(t *testing.T) {
	for name, mutate := range map[string]func(*Payload){
		"schema":        func(p *Payload) { p.Schema = 2 },
		"report id":     func(p *Payload) { p.ReportID = "MR-abc" },
		"kind":          func(p *Payload) { p.Kind = "oops" },
		"class text":    func(p *Payload) { p.ErrorClass = "open /Users/alice/x: denied" },
		"class long":    func(p *Payload) { p.ErrorClass = strings.Repeat("a", 49) },
		"version":       func(p *Payload) { p.Version = strings.Repeat("1", 33) },
		"commit":        func(p *Payload) { p.Commit = "head" },
		"build date":    func(p *Payload) { p.BuildDate = "unknown" },
		"edition":       func(p *Payload) { p.Edition = "Marshal" },
		"os":            func(p *Payload) { p.OS = "freebsd" },
		"arch":          func(p *Payload) { p.Arch = "386" },
		"term":          func(p *Payload) { p.TermProgram = "my-secret-term" },
		"provider name": func(p *Payload) { p.Providers = []Provider{{Name: "gpt", Login: "unknown"}} },
		"provider auth": func(p *Payload) { p.Providers = []Provider{{Name: "codex", Login: "yes"}} },
		"providers max": func(p *Payload) {
			p.Providers = []Provider{{"claude", "", "unknown"}, {"codex", "", "unknown"}, {"agy", "", "unknown"}, {"opencode", "", "unknown"}, {"claude", "", "unknown"}}
		},
		"stack path":   func(p *Payload) { p.Stack = []string{"/Users/alice/marshal/internal/cli/cli.go:12"} },
		"stack other":  func(p *Payload) { p.Stack = []string{"main.main"} },
		"stack max":    func(p *Payload) { p.Stack = make([]string, 41) },
		"occurred sec": func(p *Payload) { p.OccurredAt = "2026-12-07T10:11:05Z" },
		"occurred tz":  func(p *Payload) { p.OccurredAt = "2026-12-07T12:11:00+02:00" },
		"sig":          func(p *Payload) { p.Sig = "0000000000000000" },
	} {
		p := samplePayload()
		mutate(&p)
		if err := p.Validate(); !errors.Is(err, ErrInvalidPayload) {
			t.Errorf("%s: accepted (%v)", name, err)
		}
	}
	if err := samplePayload().Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestDecodePayloadIsStrict(t *testing.T) {
	data, err := samplePayload().Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := DecodePayload(data); err != nil {
		t.Fatal(err)
	}
	extra := strings.Replace(string(data), `"schema":1`, `"schema":1,"path":"/home/alice"`, 1)
	if _, err := DecodePayload([]byte(extra)); err == nil {
		t.Fatal("unknown field accepted")
	}
	missing := strings.Replace(string(data), `"wsl":false,`, ``, 1)
	if _, err := DecodePayload([]byte(missing)); err == nil {
		t.Fatal("missing field accepted")
	}
	if _, err := DecodePayload(append(data, []byte(`{}`)...)); err == nil {
		t.Fatal("trailing data accepted")
	}
}

func TestPayloadSizeCap(t *testing.T) {
	p := samplePayload()
	p.Stack = nil
	for i := 0; i < 40; i++ {
		p.Stack = append(p.Stack, "github.com/Zen1th53/marshal/"+strings.Repeat("a", 150)+fmt.Sprint(i))
	}
	p.Sig = Sig(p.Kind, p.ErrorClass, p.Stack)
	data, err := p.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if len(data) > MaxPayloadBytes {
		t.Fatalf("a maximal valid payload is %d bytes", len(data))
	}
}

func TestAutoPayloadCopiesOnlyContractFields(t *testing.T) {
	ring := &Ring{Dir: t.TempDir(), Now: func() time.Time { return time.Date(2026, 12, 7, 10, 11, 42, 0, time.UTC) }}
	SetBuild(BuildInfo{Version: "v0.6.2", Commit: "77ab4434c323f7ca5146b4ee737a8436670457aa", BuildDate: "2026-12-01T10:00:00Z"})
	t.Cleanup(func() { SetBuild(BuildInfo{Version: "dev"}) })
	SetProviderSource(func() []Provider {
		return []Provider{{Name: "codex", Version: "0.167.0", Login: "logged_in"}, {Name: "evil", Version: "1"}}
	})
	t.Cleanup(func() { SetProviderSource(nil) })
	t.Setenv("TERM_PROGRAM", "iTerm.app")
	rec, err := ring.Record(Failure{
		Kind: KindPanic, ErrorClass: "runtime.nil_deref", Command: "tui", ExitCode: 2, Source: SourceRecover,
		ProjectRoot: "/Users/alice/clients/acme",
		Stack:       []string{"runtime.gopanic", "github.com/Zen1th53/marshal/internal/tui.(*Workspace).Update", "main.main"},
	})
	if err != nil {
		t.Fatal(err)
	}
	p, err := AutoPayload(rec)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(p)
	for _, leak := range []string{"alice", "acme", "/Users", "exit_code", "project_root", "command", "main.main", "runtime.gopanic"} {
		if strings.Contains(string(data), leak) {
			t.Fatalf("payload leaks %q: %s", leak, data)
		}
	}
	if p.OccurredAt != "2026-12-07T10:11:00Z" || p.ReportID != rec.ID || p.Sig != rec.Sig || p.TermProgram != "iTerm.app" {
		t.Fatalf("unexpected payload %+v", p)
	}
	if !reflect.DeepEqual(p.Providers, []Provider{{Name: "codex", Version: "0.167.0", Login: "logged_in"}}) {
		t.Fatalf("providers %+v", p.Providers)
	}
	if p.Edition != editionName || p.SchemaVersion == "" || p.GoVersion == "" {
		t.Fatalf("environment %+v", p)
	}
	if _, err := AutoPayload(FailureRecord{ID: "bad"}); err == nil {
		t.Fatal("invalid record accepted")
	}
}

func TestAutoPayloadNormalisesSourceBuildDefaults(t *testing.T) {
	rec := FailureRecord{ID: "MR-ABCD2345", Kind: KindTUIExit, ErrorClass: "exit_2", Stack: []string{}, OccurredAt: time.Now(),
		Env: Environment{Version: "dev+77ab4434-dirty", Commit: "head", BuildDate: "unknown", Edition: "default", SchemaVersion: "57", OS: "plan9", Arch: "386", GoVersion: "devel go1.27-abc Tue"}}
	p, err := AutoPayload(rec)
	if err != nil {
		t.Fatal(err)
	}
	if p.Commit != "" || p.BuildDate != "" || p.OS != "other" || p.Arch != "other" || p.GoVersion != "devel" || p.TermProgram != "none" || p.Version != "dev+77ab4434-dirty" {
		t.Fatalf("%+v", p)
	}
}

// The schema file documents the same contract the code enforces.
func TestSchemaFileMatchesContract(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "docs", "crash-report-schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	var schema struct {
		Required             []string                   `json:"required"`
		AdditionalProperties bool                       `json:"additionalProperties"`
		Properties           map[string]json.RawMessage `json:"properties"`
	}
	if err := json.Unmarshal(data, &schema); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(schema.Required, PayloadKeys) || schema.AdditionalProperties || len(schema.Properties) != len(PayloadKeys) {
		t.Fatalf("schema keys %v", schema.Required)
	}
	for _, want := range append(append(append([]string{}, Kinds...), TermPrograms...), reportIDPattern.String(), sigPattern.String()) {
		if !strings.Contains(string(data), want) {
			t.Fatalf("schema lacks %q", want)
		}
	}
}
