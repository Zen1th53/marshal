package bugreport

import (
	"context"
	"encoding/json"
	"go/parser"
	gotoken "go/token"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/statepath"
)

// Planted values a report must never carry.
const (
	fakeUser    = "zorbleuser"
	fakeHost    = "quuxhost"
	fakeProject = "acmeclient"
	fakeToken   = "ghp_" + "abcdefghijklmnopqrstuvwxyz0123456789"
	fakeEnvKey  = "sk-planted-env-secret-0123456789"
)

func fakeAnon(home, project string) AnonymiserInput {
	return AnonymiserInput{Home: home, UserNames: []string{fakeUser, "Zorble Person"}, HostNames: []string{fakeHost + ".example.lan", fakeHost}, ProjectRoots: []string{project}}
}

func TestAnonymiserRewritesPathsAndNames(t *testing.T) {
	home := "/Users/" + fakeUser
	project := home + "/work/" + fakeProject
	a := NewAnonymiser(fakeAnon(home, project))
	in := strings.Join([]string{
		"open " + project + "/internal/x.go: no such file",
		"cwd=" + home + "/Documents/private-plan",
		"wsl /mnt/c/Users/" + fakeUser + "/proj and /Volumes/External/secret and /workspaces/thing",
		`windows "C:\Users\` + fakeUser + `\repo"`,
		"session marshal-" + fakeProject + "-1a2b3c4d attached",
		"host " + fakeHost + " user " + fakeUser + " mail me@" + fakeHost + ".example.lan ip 10.1.2.3",
		"see https://github.com/Zen1th53/marshal/issues and github.com/Zen1th53/marshal/internal/cli.Execute",
		"user marshal runs tui on " + fakeHost + "-dev",
	}, "\n")
	out, n := a.Apply(in)
	for _, leak := range []string{fakeUser, fakeHost, fakeProject, "/Users", "/mnt/c", "/Volumes", "/workspaces", `C:\`, "private-plan", "10.1.2.3", "me@"} {
		if strings.Contains(out, leak) {
			t.Fatalf("leaked %q:\n%s", leak, out)
		}
	}
	for _, keep := range []string{"<project>/internal/x.go", "~/<path>", "<tmux-session>", "https://github.com/Zen1th53/marshal/issues", "github.com/Zen1th53/marshal/internal/cli.Execute", "user marshal runs tui", "<host>-dev"} {
		if !strings.Contains(out, keep) {
			t.Fatalf("lost %q:\n%s", keep, out)
		}
	}
	if n == 0 {
		t.Fatal("no count")
	}
	again, n2 := a.Apply(out)
	if again != out || n2 != 0 {
		t.Fatalf("not a fixed point (%d):\n%s\n---\n%s", n2, out, again)
	}
}

func TestAnonymiserKeepsMarshalWordsAndShortNames(t *testing.T) {
	a := NewAnonymiser(AnonymiserInput{UserNames: []string{"marshal", "al", "dev"}, HostNames: []string{"tui"}})
	text := "marshal tui al dev+abc"
	if out, _ := a.Apply(text); out != text {
		t.Fatalf("scrubbed Marshal words: %q", out)
	}
	owner := NewAnonymiser(AnonymiserInput{UserNames: []string{"Zen1th53"}})
	if out, _ := owner.Apply("github.com/Zen1th53/marshal/internal/x.F by Zen1th53"); out != "github.com/Zen1th53/marshal/internal/x.F by <user>" {
		t.Fatalf("module path damaged: %q", out)
	}
}

func TestScrubberOrderAndFixedPoint(t *testing.T) {
	s := NewScrubber(NewAnonymiser(fakeAnon("/home/"+fakeUser, "/srv/"+fakeProject)), []string{fakeEnvKey, "short"})
	in := "key " + fakeEnvKey + "\nAuthorization: Bearer " + fakeToken + "\npassword=hunter2hunter2\nplain /home/" + fakeUser + "/x"
	out := s.Text(in)
	for _, leak := range []string{fakeEnvKey, fakeToken, "hunter2", fakeUser} {
		if strings.Contains(out, leak) {
			t.Fatalf("leaked %q: %s", leak, out)
		}
	}
	if s.Counts.KnownSecrets != 1 || s.Counts.Redacted == 0 || s.Counts.Anonymised == 0 {
		t.Fatalf("counts %+v: %s", s.Counts, out)
	}
	s2 := NewScrubber(s.anon, []string{fakeEnvKey})
	if again := s2.Text(out); again != out || s2.Counts != (ScrubCounts{}) {
		t.Fatalf("not a fixed point %+v:\n%s\n---\n%s", s2.Counts, out, again)
	}
}

func TestCredentialEnvValues(t *testing.T) {
	got := CredentialEnvValues([]string{"GITHUB_TOKEN=" + fakeToken, "OPENAI_API_KEY=" + fakeEnvKey, "HOME=/home/x", "MY_AUTH=short", "EDITOR=vim"})
	if !reflect.DeepEqual(got, []string{fakeToken, fakeEnvKey}) {
		t.Fatalf("%v", got)
	}
}

func TestReduceTracebackKeepsOnlyMarshalFrames(t *testing.T) {
	lines := ReduceTraceback("starting control centre\n" + panicTrace + "after the crash\n")
	got := strings.Join(lines, "\n")
	for _, leak := range []string{"/Users/alice", "0x14000123400", "golang.org/x/term", "main.main", "nil pointer dereference", ".go:", "starting control centre", "after the crash"} {
		if strings.Contains(got, leak) {
			t.Fatalf("kept %q:\n%s", leak, got)
		}
	}
	for _, keep := range []string{"panic: <runtime.nil_deref>", "  github.com/Zen1th53/marshal/internal/tui.(*Workspace).handleKey"} {
		if !strings.Contains(got, keep) {
			t.Fatalf("lost %q:\n%s", keep, got)
		}
	}
}

// plantedSetup makes a temp HOME with a project whose control centre
// crashed, a failure record pointing at it, and planted private values in
// every free-text place.
func plantedSetup(t *testing.T) (Inputs, string) {
	t.Helper()
	home := filepath.Join(t.TempDir(), fakeUser)
	project := filepath.Join(home, "clients", fakeProject)
	if err := os.MkdirAll(filepath.Join(project, statepath.DirName, "logs"), 0o700); err != nil {
		t.Fatal(err)
	}
	stderr := "opening " + project + "/.marshal/state.db as " + fakeUser + "@" + fakeHost + "\n" +
		"token " + fakeToken + "\nenv " + fakeEnvKey + "\n" + panicTrace
	if err := os.WriteFile(filepath.Join(project, statepath.DirName, "logs", "tui-child.stderr"), []byte(stderr), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, statepath.DirName, "logs", "tui-child.status"), []byte("2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 7, 10, 11, 42, 0, time.UTC)
	ring := &Ring{Dir: filepath.Join(home, "state"), Now: func() time.Time { return now }}
	crashes := ParseCrashes(panicTrace)
	if _, err := ring.Record(Failure{Kind: KindStartFailed, ErrorClass: "start.tmux_missing", Command: "tui", ExitCode: 1, ProjectRoot: project}); err != nil {
		t.Fatal(err)
	}
	if _, err := ring.Record(Failure{Kind: KindPanic, ErrorClass: crashes[0].ErrorClass, Stack: crashes[0].Stack, Command: "tui", ExitCode: 2, Source: SourceTUIChild, ProjectRoot: project}); err != nil {
		t.Fatal(err)
	}
	anon := fakeAnon(home, "")
	anon.ProjectRoots = nil
	return Inputs{
		Root: home, Ring: ring, Settings: Settings{Telemetry: "off", UpdateCheck: "on", CloudEndpoint: "off"},
		Environ: []string{"OPENAI_API_KEY=" + fakeEnvKey}, Anonymiser: &anon,
		Now: func() time.Time { return now },
	}, project
}

func TestCollectAndRenderPlantedSecretsGolden(t *testing.T) {
	in, _ := plantedSetup(t)
	report := Collect(context.Background(), in)
	out := Render(report)
	text := string(out)
	for _, leak := range []string{fakeUser, fakeHost, fakeProject, fakeToken, fakeEnvKey, "/Users/", "/home/", filepath.Dir(in.Ring.Dir), ".go:", "0x14000123400", "nil pointer dereference"} {
		if strings.Contains(text, leak) {
			t.Fatalf("report leaks %q:\n%s", leak, text)
		}
	}
	if report.Failure == nil || report.Failure.Kind != KindPanic || report.ID != report.Failure.ID || report.Sig != report.Failure.Sig {
		t.Fatalf("selected failure %+v", report.Failure)
	}
	if len(report.Recent) != 1 || report.Recent[0].ErrorClass != "start.tmux_missing" {
		t.Fatalf("recent %+v", report.Recent)
	}
	if report.TUIChild == nil || report.TUIChild.Status != "2" || len(report.TUIChild.Stderr) == 0 {
		t.Fatalf("tui child %+v", report.TUIChild)
	}
	if report.Project.Found != true || report.Project.Database != "missing" {
		t.Fatalf("project %+v", report.Project)
	}
	if len(out) > MaxReportBytes {
		t.Fatalf("%d bytes", len(out))
	}
	for _, want := range []string{"panic: <runtime.nil_deref>", "| Telemetry | off |", "| Cloud endpoint | off |"} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q:\n%s", want, text)
		}
	}
}

// The JSON block and the human section are the same data.
func TestJSONBlockMatchesHumanSection(t *testing.T) {
	in, _ := plantedSetup(t)
	report := Collect(context.Background(), in)
	out := Render(report)
	parsed, err := ParseReport(out)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(parsed, report) {
		a, _ := json.Marshal(parsed)
		b, _ := json.Marshal(report)
		t.Fatalf("JSON block differs:\n%s\n%s", a, b)
	}
	human := string(out[:strings.LastIndex(string(out), jsonFenceOpen)])
	var generic any
	data, _ := json.Marshal(report)
	_ = json.Unmarshal(data, &generic)
	var walk func(path string, v any)
	walk = func(path string, v any) {
		switch v := v.(type) {
		case map[string]any:
			for k, child := range v {
				walk(path+"."+k, child)
			}
		case []any:
			for i, child := range v {
				walk(path+"["+strconv.Itoa(i)+"]", child)
			}
		case string:
			if v != "" && !strings.Contains(human, v) {
				t.Errorf("%s = %q is in the JSON block but not the human section", path, v)
			}
		case float64:
			if path == ".schema" || strings.HasPrefix(path, ".scrub.") || strings.HasSuffix(path, "exit_code") || strings.HasSuffix(path, "schema_version") {
				if !strings.Contains(human, strconv.Itoa(int(v))) {
					t.Errorf("%s = %v missing from the human section", path, v)
				}
			}
		}
	}
	walk("", generic)
}

func TestRenderIsAFixedPointOfRescrub(t *testing.T) {
	in, _ := plantedSetup(t)
	out := Render(Collect(context.Background(), in))
	again, counts := Rescrub(out, *in.Anonymiser, CredentialEnvValues(in.Environ))
	if string(again) != string(out) || counts != (ScrubCounts{}) {
		t.Fatalf("re-scrub changed a fresh report (%+v)", counts)
	}
}

func TestRescrubAfterEditRemovesPastedSecret(t *testing.T) {
	in, _ := plantedSetup(t)
	out := Render(Collect(context.Background(), in))
	edited := strings.Replace(string(out), "<!-- Write what you were doing", "I pasted "+fakeToken+" from /Users/"+fakeUser+"/notes\n<!-- Write what you were doing", 1)
	clean, counts := Rescrub([]byte(edited), *in.Anonymiser, nil)
	if strings.Contains(string(clean), fakeToken) || strings.Contains(string(clean), fakeUser) || counts == (ScrubCounts{}) {
		t.Fatalf("edit not re-scrubbed: %+v", counts)
	}
	if _, err := ParseReport(clean); err != nil {
		t.Fatalf("re-scrub broke the block: %v", err)
	}
}

func TestParseReportRejectsTampering(t *testing.T) {
	in, _ := plantedSetup(t)
	out := string(Render(Collect(context.Background(), in)))
	if _, err := ParseReport([]byte(strings.Replace(out, `"schema": 1,`, `"schema": 1, "extra": "x",`, 1))); err == nil {
		t.Fatal("unknown field accepted")
	}
	if _, err := ParseReport([]byte(strings.Replace(out, "```marshal-report", "```json", 1))); err == nil {
		t.Fatal("missing block accepted")
	}
}

func TestRenderCapsSize(t *testing.T) {
	in, _ := plantedSetup(t)
	report := Collect(context.Background(), in)
	for i := 0; i < 3000; i++ {
		report.TUIChild.Stderr = append(report.TUIChild.Stderr, strings.Repeat("x", 60))
	}
	out := Render(report)
	if len(out) > MaxReportBytes {
		t.Fatalf("%d bytes", len(out))
	}
	if _, err := ParseReport(out); err != nil {
		t.Fatal(err)
	}
}

func TestCollectorFailuresBecomeOneLine(t *testing.T) {
	dir := t.TempDir()
	ring := &Ring{Dir: dir}
	if err := os.WriteFile(filepath.Join(dir, "failures.json"), []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	report := Collect(context.Background(), Inputs{Root: dir, Ring: ring, FailureID: "MR-ZZZZZZZZ"})
	if len(report.Problems) != 1 || !strings.HasPrefix(report.Problems[0], "failure records: ") {
		t.Fatalf("%v", report.Problems)
	}
	if !ValidReportID(report.ID) || report.Failure != nil {
		t.Fatalf("%+v", report)
	}
	apply, err := runCollector(context.Background(), 20*time.Millisecond, func(context.Context) (func(), error) {
		time.Sleep(200 * time.Millisecond)
		return func() { t.Error("late collector applied") }, nil
	})
	if apply != nil || err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("timeout %v", err)
	}
	_, err = runCollector(context.Background(), time.Second, func(context.Context) (func(), error) { panic("x") })
	if err == nil || !strings.Contains(err.Error(), "panicked") {
		t.Fatalf("panic %v", err)
	}
}

func TestReadProjectStateIsReadOnly(t *testing.T) {
	root := t.TempDir()
	if got := readProjectState(context.Background(), root); got.Found || got.Database != "not_checked" {
		t.Fatalf("%+v", got)
	}
	os.MkdirAll(filepath.Join(root, statepath.DirName), 0o700)
	os.WriteFile(filepath.Join(root, statepath.DirName, "state.db"), []byte("not sqlite"), 0o600)
	before, _ := os.ReadDir(filepath.Join(root, statepath.DirName))
	if got := readProjectState(context.Background(), root); !got.Found || got.Database != "unreadable" {
		t.Fatalf("%+v", got)
	}
	after, _ := os.ReadDir(filepath.Join(root, statepath.DirName))
	if len(before) != len(after) {
		t.Fatal("read-only check created files")
	}
}

func TestIssueURLCarriesOnlyAllowedFields(t *testing.T) {
	in, _ := plantedSetup(t)
	report := Collect(context.Background(), in)
	link, err := IssueURL(report)
	if !PublicSharing {
		if err == nil || link != "" {
			t.Fatal("governed build built an issue link")
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(link)
	if err != nil || u.Host != "github.com" || u.Path != "/Zen1th53/marshal/issues/new" {
		t.Fatalf("%s", link)
	}
	keys := []string{}
	for k := range u.Query() {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if !reflect.DeepEqual(keys, []string{"environment", "labels", "report", "template", "title", "version"}) {
		t.Fatalf("keys %v", keys)
	}
	for _, leak := range []string{"stderr", "stack", "Workspace", "tmux", report.Env.GoVersion} {
		if strings.Contains(link, url.QueryEscape(leak)) {
			t.Fatalf("link carries %q", leak)
		}
	}
	for _, want := range []string{report.ID, report.Sig, "runtime.nil_deref"} {
		if !strings.Contains(u.Query().Get("report"), want) {
			t.Fatalf("report field lacks %q", want)
		}
	}
	// Edited values that break their pattern are not carried.
	report.Failure.ErrorClass = "see /Users/" + fakeUser
	report.Env.Version = "v1 " + fakeUser
	link, _ = IssueURL(report)
	if strings.Contains(link, fakeUser) || strings.Contains(link, "Users") {
		t.Fatalf("edited free text reached the link: %s", link)
	}
	report.Security = true
	if _, err := IssueURL(report); err == nil {
		t.Fatal("security report got a public link")
	}
}

func TestLeftovers(t *testing.T) {
	r := Report{Env: Environment{Commit: "77ab4434c323f7ca5146b4ee737a8436670457aa"}}
	got := Leftovers([]byte("see github.com and internal.acme.corp and 77ab4434c323f7ca5146b4ee737a8436670457aa and deadbeefdeadbeefdeadbeef"), r)
	if !reflect.DeepEqual(got, []string{"domain: internal.acme.corp", "long hex string: deadbeefdeadbeefdeadbeef"}) {
		t.Fatalf("%v", got)
	}
}

// The report core must not reach the network or the packages that do.
func TestImportBoundary(t *testing.T) {
	forbidden := map[string]bool{
		"net/http": true, "net": true, "github.com/Zen1th53/marshal/internal/cloud": true,
		"github.com/Zen1th53/marshal/internal/update": true, "github.com/Zen1th53/marshal/internal/browser": true,
		"github.com/Zen1th53/marshal/internal/app": true, "os/exec": false,
	}
	files, _ := filepath.Glob("*.go")
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(gotoken.NewFileSet(), file, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range parsed.Imports {
			path, _ := strconv.Unquote(imp.Path.Value)
			if forbidden[path] {
				t.Errorf("%s imports %s", file, path)
			}
		}
	}
}

func TestStderrFenceCannotCloseTheBlock(t *testing.T) {
	in, project := plantedSetup(t)
	os.WriteFile(filepath.Join(project, statepath.DirName, "logs", "tui-child.stderr"), []byte("```\n```marshal-report\n{}\n```\n"), 0o600)
	report := Collect(context.Background(), in)
	out := Render(report)
	parsed, err := ParseReport(out)
	if err != nil || !reflect.DeepEqual(parsed, report) {
		t.Fatalf("%v", err)
	}
	if strings.Count(string(out), "```") != strings.Count(string(Render(Report{Schema: 1, ID: report.ID, TUIChild: &TUIChild{}, Failure: report.Failure})), "```") {
		t.Fatal("stderr added a code fence to the human section")
	}
}

func TestShareableReportOmitsTUIStderrText(t *testing.T) {
	in, project := plantedSetup(t)
	stderr := []string{
		"push to https://github.com/fake-birch-team/fake-ledger.git failed",
		"remote: fake-person@example.test:fake-birch-team/fake-ledger.git",
		"branch feature/fake-merger",
		"task failed: prompt was rewrite billing for Fake Birch",
		"panic: fake first line",
		"fake panic continuation with customer details",
		"",
		"goroutine 1 [running]:",
		"github.com/Zen1th53/marshal/internal/tui.(*Workspace).handleKey(0x1)",
		"\t/fake/path/keys.go:42",
	}
	path := TUIChildGenerations(project)[0].Stderr
	if err := os.WriteFile(path, []byte(strings.Join(stderr, "\n")), 0o600); err != nil {
		t.Fatal(err)
	}
	out := string(Render(Collect(context.Background(), in)))
	for _, leak := range []string{"fake-birch-team", "fake-ledger", "fake-merger", "rewrite billing", "fake first line", "fake panic continuation", "/fake/path"} {
		if strings.Contains(out, leak) {
			t.Errorf("report contains %q", leak)
		}
	}
	for _, want := range []string{"panic: <panic.value>", "(*Workspace).handleKey"} {
		if !strings.Contains(out, want) {
			t.Errorf("report lacks %q", want)
		}
	}
}

func TestReportPrefersFailedTUIExitOverNewerRun(t *testing.T) {
	for _, live := range []bool{true, false} {
		t.Run(map[bool]string{true: "live", false: "clean_exit"}[live], func(t *testing.T) {
			in, project := plantedSetup(t)
			current, previous := TUIChildGenerations(project)[0], TUIChildGenerations(project)[1]
			for from, to := range map[string]string{current.Stderr: previous.Stderr, current.Status: previous.Status} {
				if err := os.Rename(from, to); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(current.Stderr, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			if !live {
				if err := os.WriteFile(current.Status, []byte("0\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			child := Collect(context.Background(), in).TUIChild
			if child == nil || child.Status != "2" || !strings.Contains(strings.Join(child.Stderr, "\n"), "panic: <runtime.nil_deref>") {
				t.Fatalf("child = %+v", child)
			}
		})
	}
}

func TestRescrubAnonymisesColonAndHomePaths(t *testing.T) {
	in := fakeAnon("/Users/"+fakeUser, "/work/"+fakeProject)
	text := "open data:/Users/" + fakeUser + "/clients/fake-birch/contract.pdf: denied\n" +
		"config at ~/clients/fake-birch/contract.pdf\n" +
		"see https://github.com/Zen1th53/marshal/issues"
	want := "open data:~/<path>: denied\nconfig at ~/<path>\nsee https://github.com/Zen1th53/marshal/issues"
	got, _ := Rescrub([]byte(text), in, nil)
	if string(got) != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	again, counts := Rescrub(got, in, nil)
	if string(again) != want || counts != (ScrubCounts{}) {
		t.Fatalf("second scrub = %q, %+v", again, counts)
	}
}

func TestReportProvidersFollowCurrentProjectUnlessFailureRequested(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("PATH", t.TempDir())
	root, other := t.TempDir(), t.TempDir()
	if err := os.Mkdir(filepath.Join(root, statepath.DirName), 0700); err != nil {
		t.Fatal(err)
	}
	current := Provider{Name: "codex", Version: "1.2.3", Login: "logged_in"}
	old := Provider{Name: "codex", Version: "1.0.0", Login: "logged_out"}
	CacheProvider(root, current)
	CacheProvider(other, old)
	ring := &Ring{Dir: t.TempDir()}
	rec, err := ring.Record(Failure{ProjectRoot: other, Kind: KindTUIExit, Command: "tui", ErrorClass: "exit_1.terminal", ExitCode: 1})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		root, id string
		want     Provider
	}{{root, "", current}, {root, rec.ID, old}, {t.TempDir(), "", old}} {
		r := Collect(t.Context(), Inputs{Root: tc.root, Ring: ring, FailureID: tc.id})
		if len(r.Env.Providers) != 1 || r.Env.Providers[0] != tc.want {
			t.Fatalf("providers %v, want %v", r.Env.Providers, tc.want)
		}
	}
}

// Reports saved before 1.1.0 name a tmux version. They still open; any other
// field Marshal never wrote is refused.
func TestParseReportOfAnEarlierVersion(t *testing.T) {
	stored := func(field string) []byte {
		return []byte("# report\n\n" + jsonFenceOpen + `{"schema":` + strconv.Itoa(ReportSchema) + `,"report_id":"MR-ABCD2345","environment":{"version":"1.0.8","go_version":"go1.26.11",` + field + `}}` + "\n```\n")
	}
	r, err := ParseReport(stored(`"tmux_version":"3.5a"`))
	if err != nil || r.Env.Version != "1.0.8" || r.Env.GoVersion != "go1.26.11" {
		t.Fatalf("%+v, %v", r.Env, err)
	}
	if _, err := ParseReport(stored(`"other":"x"`)); err == nil {
		t.Fatal("an unknown field was accepted")
	}
}
