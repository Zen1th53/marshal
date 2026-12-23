package app

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	providerspec "github.com/Zen1th53/marshal/internal/adapter/provider"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/marshal/driver/openacp"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/statepath"
)

var errNotStarted = errors.New("the test starts no process")

// argvRunner keeps the launch options and starts nothing.
type argvRunner struct{ args []string }

func (r *argvRunner) Start(_ context.Context, _, _ string, args, _ []string) (chattransport.Process, error) {
	r.args = slices.Clone(args)
	return nil, errNotStarted
}

func (r *argvRunner) Output(_ context.Context, binary string, _ ...string) ([]byte, error) {
	if binary == "agy" {
		return []byte("1.5.10"), nil
	}
	return []byte("2.1.257 (Claude Code)"), nil
}

// The launch options as Marshal prepares them for the command line today.
func preparedArgs(provider, root string, role HostRole, governed, free bool) []string {
	planner := statepath.Path(root, "marshal")
	switch {
	case provider == "claude" && role == HostRoleMarshal && !free && governed:
		return []string{"--permission-mode", "manual", "--restricted", "--tools", "Read,Glob,Grep,Edit,Write"}
	case provider == "claude" && role == HostRoleMarshal && !free:
		return []string{"--permission-mode", "dontAsk", "--restricted", "--tools", "Read,Glob,Grep,Edit,Write"}
	case provider == "claude":
		return []string{"--model", "opus"}
	case provider == "codex" && governed && role == HostRoleMarshal:
		return []string{"-c", `default_permissions="marshal_planner"`, "-c", "permissions.marshal_planner.filesystem={}"}
	case provider == "codex" && role == HostRoleMarshal && !free:
		return []string{"--sandbox", "workspace-write", "--cd", planner, "-c", `approval_policy="never"`,
			"-c", `sandbox_workspace_write={writable_roots=["` + statepath.Path(root, "proposals") + `"],network_access=false}`, "-p", "marshal-trust-0123456789abcdef"}
	case provider == "codex" && free, provider == "codex" && governed:
		return []string{"-m", "some-model"}
	case provider == "codex":
		return []string{"-c", `approval_policy="never"`, "-c", `sandbox_mode="workspace-write"`, "-p", "marshal-trust-0123456789abcdef"}
	}
	return nil
}

func TestEveryRoleHasADriverOrAReason(t *testing.T) {
	root := t.TempDir()
	claude := func(more ...string) []string {
		return append([]string{"-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose", "--include-partial-messages",
			"--permission-prompt-tool", "stdio"}, more...)
	}
	rules, _ := json.Marshal(append(marshal.ClaudeRootDenyRules(), marshal.ClaudeOperatorDenyRules()...))
	noRoot := `{"permissions":{"deny":` + string(rules) + `}}`
	tools := []string{"--restricted", "--tools", "Read,Glob,Grep,Edit,Write"}
	plannerDir := statepath.Path(root, "marshal")
	acpAgy, acpOpenCode := []string{"acp", "--stdio"}, []string{"acp"}
	t.Setenv("MARSHAL_CODEX_TRUST_PROFILE", "")
	t.Setenv("CODEX_HOME", t.TempDir())
	asks := append([]string{"-c", `approval_policy="on-request"`}, trustedByThisBuild(root)...)
	asksInFolder := slices.Concat(asks[:2], codexSandboxOptions("workspace-write", false, "[]", false), asks[2:])
	planner := `sandbox_workspace_write={writable_roots=["` + statepath.Path(root, "proposals") + `"],network_access=false}`
	type want struct {
		args   []string // the end of the launch options, without the driver's own
		dir    string
		reason string
	}
	cells := map[hostCellKey]want{
		{"default", HostRoleMarshal, "claude"}:    {args: claude(append([]string{"--permission-mode", "dontAsk"}, tools...)...), dir: root},
		{"default", HostRoleMarshal, "codex"}:     {args: slices.Concat([]string{"app-server", "-c", `sandbox_mode="workspace-write"`, "-c", planner}, asks), dir: plannerDir},
		{"default", HostRoleMarshal, "agy"}:       {args: acpAgy, dir: root},
		{"default", HostRoleMarshal, "opencode"}:  {reason: providerspec.OpenCodeWorkerOnly},
		{"default", HostRoleSession, "claude"}:    {args: claude("--model", "opus", "--settings", noRoot), dir: root},
		{"default", HostRoleSession, "codex"}:     {args: slices.Concat([]string{"app-server", "-c", `sandbox_mode="workspace-write"`}, asksInFolder), dir: root},
		{"default", HostRoleSession, "agy"}:       {args: acpAgy, dir: root},
		{"default", HostRoleSession, "opencode"}:  {args: acpOpenCode, dir: root},
		{"governed", HostRoleMarshal, "claude"}:   {args: claude(append([]string{"--permission-mode", "manual"}, tools...)...), dir: root},
		{"governed", HostRoleMarshal, "codex"}:    {args: []string{"app-server", "-c", `default_permissions="marshal_planner"`, "-c", "permissions.marshal_planner.filesystem={}"}, dir: root},
		{"governed", HostRoleMarshal, "agy"}:      {args: acpAgy, dir: root},
		{"governed", HostRoleMarshal, "opencode"}: {reason: providerspec.OpenCodeWorkerOnly},
		{"governed", HostRoleSession, "claude"}:   {args: claude("--model", "opus", "--settings", noRoot), dir: root},
		{"governed", HostRoleSession, "codex"}:    {args: []string{"app-server", "-c", `model="some-model"`}, dir: root},
		{"governed", HostRoleSession, "agy"}:      {args: acpAgy, dir: root},
		{"governed", HostRoleSession, "opencode"}: {args: acpOpenCode, dir: root},
	}
	total := 0
	for _, edition := range []string{hostEditionDefault, hostEditionGoverned} {
		for _, role := range []HostRole{HostRoleMarshal, HostRoleSession, HostRoleWorker} {
			for _, provider := range providerspec.IDs() {
				total++
				key := hostCellKey{edition, role, provider}
				t.Run(strings.Join([]string{edition, string(role), provider}, " "), func(t *testing.T) {
					cell, err := hostCellFor(edition, role, provider)
					if role == HostRoleWorker {
						checkWorkerCell(t, edition, provider, cell, err)
						return
					}
					want, ok := cells[key]
					if !ok {
						t.Fatal("this test does not know the cell")
					}
					if want.reason != "" {
						refusal, ok := errors.AsType[*HostRefusal](err)
						if !ok || refusal.Reason != want.reason || !slices.Equal(refusal.SwitchTo, []string{"claude", "codex", "agy"}) || !errors.Is(err, chattransport.ErrUnqualified) {
							t.Fatalf("%#v", err)
						}
						return
					}
					if err != nil || cell.asks == "" || cell.sandbox == "" || role == HostRoleMarshal && (cell.free == "") != (edition == hostEditionGoverned) {
						t.Fatalf("the cell does not say who decides: %+v %v", cell, err)
					}
					if wall := edition == hostEditionGoverned && role == HostRoleMarshal && provider == "agy"; cell.wall != wall {
						t.Errorf("behind the wall: %v", cell.wall)
					}
					l := HostLaunch{Provider: provider, Role: role, Args: preparedArgs(provider, root, role, edition == hostEditionGoverned, false), root: root, dir: root}
					got, dir := launchOptions(t, cell, l)
					if cell.confined != nil {
						if err := cell.prepare(&l); err != nil || !cell.confined(l) {
							t.Errorf("today's launch does not count as confined: %v", err)
						}
					}
					if !slices.Equal(got, want.args) || dir != want.dir {
						t.Errorf("started with\n%q in %s\nwant\n%q in %s", got, dir, want.args, want.dir)
					}
				})
			}
		}
	}
	if total != 24 || len(hostCells) != 24 {
		t.Errorf("%d cells tested, %d in the table", total, len(hostCells))
	}
	if _, err := hostCellFor(hostEditionDefault, HostRoleSession, "other"); !errors.Is(err, chattransport.ErrUnqualified) {
		t.Errorf("an unknown provider: %v", err)
	}
}

func launchOptions(t *testing.T, cell hostCell, l HostLaunch) ([]string, string) {
	t.Helper()
	if err := cell.prepare(&l); err != nil {
		t.Fatal(err)
	}
	r := &argvRunner{}
	d, err := cell.open(l, chattransport.DriverOptions{Runner: r})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := d.Start(t.Context(), chattransport.Session{Binary: l.Provider, Dir: l.dir, Args: l.Args}); !errors.Is(err, errNotStarted) {
		t.Fatalf("the driver refused before the start: %v", err)
	}
	// Claude's thinking options come from its driver.
	return slices.DeleteFunc(r.args, func(a string) bool { return strings.HasPrefix(a, "--thinking") }), l.dir
}

func checkWorkerCell(t *testing.T, edition, provider string, cell hostCell, err error) {
	if provider == "agy" && edition == hostEditionGoverned && !privateAGYEnabled() {
		if refusal, ok := errors.AsType[*HostRefusal](err); !ok || refusal.Reason == "" || len(refusal.SwitchTo) == 0 {
			t.Fatalf("%#v", err)
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	switch d := cell.worker("/bin/" + provider).(type) {
	case driver.Governed:
		if edition != hostEditionGoverned || d.Provider != provider || !d.Held {
			t.Errorf("%+v", d)
		}
	case *openacp.Driver:
		if edition != hostEditionDefault || provider != "opencode" || d.Binary != "/bin/opencode" {
			t.Errorf("%+v", d)
		}
	case driver.Native:
		if edition != hostEditionDefault || provider == "opencode" {
			t.Errorf("%+v", d)
		}
	default:
		t.Errorf("a worker of type %T", d)
	}
	if drivers := hostWorkerDrivers(edition, func(p string) string { return p }); drivers[provider] == nil || reflect.TypeOf(drivers[provider]) != reflect.TypeOf(cell.worker("")) {
		t.Errorf("the workers come from another place: %T", drivers[provider])
	}
}

// trustedByThisBuild is how the launch options of a cell that asks the owner
// end. A governed build never marks a project as trusted for Codex, whichever
// edition's cell is asked.
func trustedByThisBuild(root string) []string {
	if hostEdition() != hostEditionDefault {
		return nil
	}
	return []string{"-c", codexTrust(root)}
}

// A Marshal in Manual mode of the default edition has the provider's own rules.
func TestFreeMarshalKeepsTheOwnersRules(t *testing.T) {
	cell, err := hostCellFor(hostEditionDefault, HostRoleMarshal, "codex")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("MARSHAL_CODEX_TRUST_PROFILE", "")
	t.Setenv("CODEX_HOME", t.TempDir())
	root := t.TempDir()
	got, _ := launchOptions(t, cell, HostLaunch{Provider: "codex", Role: HostRoleMarshal, Free: true, root: root, dir: root, Args: []string{"-m", "some-model", "-a", "untrusted", "-p", "marshal-trust-1"}})
	want := []string{"app-server", "-c", `model="some-model"`, "-c", `approval_policy="untrusted"`}
	if trusted := trustedByThisBuild(root); trusted != nil {
		want = slices.Concat(want, codexSandboxOptions("workspace-write", false, "[]", false), trusted)
	}
	if !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
	// Codex reads Marshal's rule against commands as root only in a trusted project.
	if trust := codexTrust("/a/b.c \"d"); !strings.HasPrefix(trust, `projects={"/a/b.c \"d"={trust_level="trusted"}`) {
		t.Errorf("%s", trust)
	}
	for _, args := range [][]string{{"-p", "mine"}, {"--cd"}} {
		if err := codexConversation(&HostLaunch{Args: args}, "on-request"); !errors.Is(err, model.ErrInvalid) {
			t.Errorf("%q: %v", args, err)
		}
	}
}

func TestLaunchRefusals(t *testing.T) {
	hostTestHome(t)
	h := serveTestHost(t, diffTestRepo(t))
	governed := hostEdition() == hostEditionGoverned
	outside := t.TempDir()
	for name, c := range map[string]struct {
		launch HostLaunch
		kind   error
		says   string
	}{
		"saved OpenCode Marshal": {HostLaunch{Role: HostRoleMarshal, Provider: "opencode"}, chattransport.ErrUnqualified, providerspec.OpenCodeWorkerOnly},
		"unknown provider":       {HostLaunch{Role: HostRoleMarshal, Provider: "other"}, chattransport.ErrUnqualified, "other"},
		"a worker":               {HostLaunch{Role: HostRoleWorker, Provider: "claude"}, model.ErrInvalid, "not a conversation"},
		"asks nobody":            {HostLaunch{Role: HostRoleSession, Provider: "claude", Binary: "/bin/claude", Args: []string{"--dangerously-skip-permissions"}}, model.ErrPolicyDenied, "asks nobody"},
		"Claude not confined":    {HostLaunch{Role: HostRoleMarshal, Provider: "claude", Binary: "/bin/claude", Args: []string{"--model", "opus"}}, model.ErrPolicyDenied, "changing the project"},
		"Codex not confined":     {HostLaunch{Role: HostRoleMarshal, Provider: "codex", Binary: "/bin/codex"}, model.ErrPolicyDenied, "changing the project"},
		"free session":           {HostLaunch{Role: HostRoleSession, Provider: "claude", Free: true}, model.ErrPolicyDenied, "Manual mode"},
		"agy options":            {HostLaunch{Role: HostRoleSession, Provider: "agy", Binary: "/bin/agy", Args: []string{"--model", "x"}}, model.ErrInvalid, "protocol"},
		"folder for the Marshal": {HostLaunch{Role: HostRoleMarshal, Provider: "codex", Binary: "/bin/codex", Folders: []string{outside}}, chattransport.ErrUnqualified, "more folders"},
		"no such setting":        {HostLaunch{Role: HostRoleSession, Provider: "codex", Binary: "/bin/codex", Settings: []string{"sandbox=danger-full-access"}}, chattransport.ErrUnqualified, "no launch setting"},
		"setting for Claude":     {HostLaunch{Role: HostRoleSession, Provider: "claude", Binary: "/bin/claude", Settings: []string{"search=on"}}, chattransport.ErrUnqualified, "no launch setting"},
		"no such folder":         {HostLaunch{Role: HostRoleSession, Provider: "claude", Binary: "/bin/claude", Folders: []string{filepath.Join(outside, "none")}}, model.ErrInvalid, "has to exist"},
	} {
		if _, err := h.Sessions().Prepare(t.Context(), c.launch); !errors.Is(err, c.kind) || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v", name, err)
		}
	}
	t.Setenv("PATH", t.TempDir())
	if _, err := h.Sessions().Prepare(t.Context(), HostLaunch{Role: HostRoleSession, Provider: "codex"}); err == nil || !strings.Contains(err.Error(), "is not installed") {
		t.Errorf("a missing program: %v", err)
	}
	_, err := h.Sessions().Prepare(t.Context(), HostLaunch{Role: HostRoleMarshal, Provider: "claude", Binary: "/bin/claude", Free: true})
	if governed != errors.Is(err, model.ErrPolicyDenied) {
		t.Errorf("a free Marshal: %v", err)
	}
	// Antigravity starts as the Marshal. In the governed edition it does so only
	// behind the wall, and never free of Marshal's rules.
	for _, free := range []bool{false, true} {
		start, err := h.Sessions().Prepare(t.Context(), HostLaunch{Role: HostRoleMarshal, Provider: "agy", Binary: "/bin/agy", Free: free})
		_, walls := ProbeNativeSandbox(t.Context())
		switch refusal, refused := errors.AsType[*HostRefusal](err); {
		case governed && free:
			if !errors.Is(err, model.ErrPolicyDenied) {
				t.Errorf("a free governed agy Marshal: %v", err)
			}
		case governed && !walls:
			if !refused || !strings.Contains(refusal.Reason, "bubblewrap") {
				t.Errorf("agy as the Marshal without a wall: %v", err)
			}
		case err != nil || start.Provider != "agy" || start.Driver == nil:
			t.Errorf("agy as the Marshal, free %v: %+v %v", free, start, err)
		}
	}
	start, err := h.Sessions().Prepare(t.Context(), HostLaunch{Role: HostRoleSession, Provider: "Claude", Binary: "/bin/claude", Folders: []string{outside}})
	if err != nil || start.Provider != "claude" || start.ID == "" || start.Session.Dir == "" || len(start.Session.Args) != 4 || !slices.Equal(start.Session.Args[:3], []string{"--add-dir", outside, "--settings"}) {
		t.Errorf("%+v %v", start, err)
	}
	start, err = h.Sessions().Prepare(t.Context(), HostLaunch{Role: HostRoleSession, Provider: "codex", Binary: "/bin/codex", Settings: []string{"approval=never", "sandbox=read-only"}})
	if args := strings.Join(start.Session.Args, " "); err != nil || !strings.Contains(args, `approval_policy="never" -c sandbox_mode="read-only"`) || strings.Contains(args, "on-request") {
		t.Errorf("%q %v", args, err)
	}
}

func TestToolServerNameIsKept(t *testing.T) {
	hostTestHome(t)
	h := serveTestHost(t, diffTestRepo(t))
	first, err := h.Sessions().ownToolServer(t.Context())
	if err != nil || len(first) < 15 || !strings.HasPrefix(first, "marshal") {
		t.Fatalf("%q %v", first, err)
	}
	if again, err := h.Sessions().ownToolServer(t.Context()); err != nil || again != first {
		t.Errorf("%q and then %q: %v", first, again, err)
	}
	other := serveTestHost(t, diffTestRepo(t))
	if name, err := other.Sessions().ownToolServer(t.Context()); err != nil || name == first {
		t.Errorf("two projects share the name %q: %v", name, err)
	}
	if list := h.Sessions().Conversations(); len(list) != 0 {
		t.Errorf("the name counts as a conversation: %+v", list)
	}
}

// pipeClaude is one synthetic Claude Code process.
type pipeClaude struct {
	argvRunner
	out  *io.PipeWriter
	from *io.PipeReader
	in   chan string
	gone chan struct{}
	once sync.Once
	rest string
	mu   sync.Mutex
}

func (p *pipeClaude) Start(_ context.Context, _, _ string, args, _ []string) (chattransport.Process, error) {
	p.args = args
	return p, nil
}
func (p *pipeClaude) Stdin() io.WriteCloser { return p }
func (p *pipeClaude) Stdout() io.Reader     { return p.from }
func (p *pipeClaude) Wait() error           { <-p.gone; return nil }
func (p *pipeClaude) Kill() error           { return p.Close() }
func (p *pipeClaude) Close() error {
	p.once.Do(func() { close(p.gone); _ = p.out.Close() })
	return nil
}
func (p *pipeClaude) Write(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	lines := strings.Split(p.rest+string(b), "\n")
	p.rest = lines[len(lines)-1]
	for _, line := range lines[:len(lines)-1] {
		p.in <- line
	}
	return len(b), nil
}

// reply waits for the answer to a request.
func (p *pipeClaude) reply(t *testing.T, id string) string {
	t.Helper()
	for end := time.After(30 * time.Second); ; {
		select {
		case line := <-p.in:
			if strings.Contains(line, `"control_response"`) && strings.Contains(line, `"`+id+`"`) {
				return line
			}
		case <-end:
			t.Fatalf("no answer to %s", id)
		}
	}
}

func TestClaudeAsksOnItsPipe(t *testing.T) {
	p := &pipeClaude{in: make(chan string, 256), gone: make(chan struct{})}
	p.from, p.out = io.Pipe()
	d, err := openClaude(HostLaunch{}, chattransport.DriverOptions{Runner: p, Generation: 4})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	asked := make(chan chattransport.PermissionAsk, 8)
	go func() {
		for o := range d.Events() {
			if o.Ask != nil && o.Generation == 4 {
				asked <- *o.Ask
			}
		}
	}()
	if err := d.Start(t.Context(), chattransport.Session{Binary: "claude"}); err != nil {
		t.Fatal(err)
	}
	if err := d.Send(t.Context(), chattransport.Turn{ID: "turn", Text: "work", Owner: true}, chattransport.Delivery{}); err != nil {
		t.Fatal(err)
	}
	next := func() chattransport.PermissionAsk {
		select {
		case ask := <-asked:
			return ask
		case <-time.After(30 * time.Second):
			t.Fatal("the request never came")
			return chattransport.PermissionAsk{}
		}
	}
	say := func(lines ...string) {
		w := bufio.NewWriter(p.out)
		for _, line := range lines {
			_, _ = w.WriteString(line + "\n")
		}
		_ = w.Flush()
	}
	use := func(call string) []string {
		return []string{
			`{"type":"assistant","message":{"id":"m-` + call + `","content":[{"type":"tool_use","id":"` + call + `","name":"Bash","input":{"command":"make"}}]}}`,
			`{"type":"control_request","request_id":"r-` + call + `","request":{"subtype":"can_use_tool","tool_name":"Bash","input":{"command":"make"},"tool_use_id":"` + call + `"}}`,
		}
	}
	say(use("yes")...)
	if err := d.Decide(t.Context(), next(), chattransport.Decision{Allow: true}); err != nil {
		t.Fatal(err)
	}
	if got := p.reply(t, "r-yes"); !strings.Contains(got, `"allow"`) || !strings.Contains(got, `"command":"make"`) {
		t.Errorf("%s", got)
	}
	say(use("no")...)
	if err := d.Decide(t.Context(), next(), chattransport.Decision{Message: "not now"}); err != nil {
		t.Fatal(err)
	}
	if got := p.reply(t, "r-no"); !strings.Contains(got, `"deny"`) || !strings.Contains(got, "not now") {
		t.Errorf("%s", got)
	}
	// Anything else that Claude asks for is still refused by the driver.
	say(`{"type":"control_request","request_id":"r-other","request":{"subtype":"hook_callback"}}`)
	if got := p.reply(t, "r-other"); !strings.Contains(got, `"error"`) {
		t.Errorf("%s", got)
	}
	// One that Claude takes back gets no answer.
	say(use("gone")...)
	ask := next()
	say(`{"type":"control_cancel_request","request_id":"r-gone"}`)
	say(`{"type":"control_request","request_id":"r-last","request":{"subtype":"hook_callback"}}`)
	p.reply(t, "r-last")
	pipe := json.RawMessage(ask.Input)
	if !strings.Contains(string(pipe), "make") {
		t.Errorf("%s", pipe)
	}
}

func TestSignInProgramsAreMarshalsOwn(t *testing.T) {
	for _, provider := range providerspec.IDs() {
		in, out := HostSignIn(provider)
		if (in == nil) != (provider == "agy") || (out == nil) != (in == nil) {
			t.Errorf("%s: %q %q", provider, in, out)
		}
		for _, program := range [][]string{in, out} {
			if len(program) > 0 && program[0] != providerspec.Must(provider).Binary {
				t.Errorf("%s runs %q", provider, program)
			}
		}
	}
}

// Each of these launches would let the Marshal write the project.
func TestCodexLaunchThatIsNotConfined(t *testing.T) {
	root := t.TempDir()
	good := func() []string {
		return []string{"--sandbox", "workspace-write", "--cd", statepath.Path(root, "marshal"), "-c", "sandbox_workspace_write={network_access=false}"}
	}
	profile := []string{"-c", `default_permissions="marshal_planner"`, "-c", "permissions.marshal_planner.filesystem={}"}
	for name, c := range map[string]struct {
		edition string
		args    []string
		want    bool
	}{
		"as prepared":        {hostEditionDefault, good(), true},
		"in the project":     {hostEditionDefault, slices.Delete(good(), 2, 4), false},
		"in another folder":  {hostEditionDefault, append(good(), "--cd", root), false},
		"another sandbox":    {hostEditionDefault, append([]string{"--sandbox", "danger-full-access"}, good()[2:]...), false},
		"a second sandbox":   {hostEditionDefault, append(good(), "-c", `sandbox_mode="danger-full-access"`), false},
		"no sandbox":         {hostEditionDefault, good()[2:], false},
		"more to write":      {hostEditionDefault, append(good(), "-c", `sandbox_workspace_write.writable_roots=["/"]`), false},
		"the project itself": {hostEditionDefault, append(good()[:4], "-c", `sandbox_workspace_write={writable_roots=["`+root+`"]}`), false},
		"a profile too":      {hostEditionDefault, append(good(), profile...), false},
		"the profile":        {hostEditionGoverned, profile, true},
		"another profile":    {hostEditionGoverned, []string{"-c", `default_permissions="mine"`, "-c", "permissions.marshal_planner.filesystem={}"}, false},
		"an empty profile":   {hostEditionGoverned, profile[:2], false},
		"profile, sandbox":   {hostEditionGoverned, append([]string{"-s", "workspace-write"}, profile...), false},
	} {
		cell, err := hostCellFor(c.edition, HostRoleMarshal, "codex")
		if err != nil {
			t.Fatal(err)
		}
		l := HostLaunch{Role: HostRoleMarshal, Provider: "codex", Args: c.args, root: root, dir: root}
		if err := cell.prepare(&l); err != nil {
			t.Fatal(err)
		}
		if got := cell.confined(l); got != c.want {
			t.Errorf("%s: confined %v", name, got)
		}
	}
}

// A conversation keeps the rights of its process, so another work mode needs a
// new one.
func TestLaunchDoesNotReuseOtherRights(t *testing.T) {
	hostTestHome(t)
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	h := serveTestHost(t, diffTestRepo(t))
	open := func(id string, rules hostRules) {
		script := newHostChatDriver(chattransport.Capabilities{Resume: true})
		if _, err := h.Sessions().Open(t.Context(), HostSessionStart{ID: id, Provider: "claude", Driver: func(o chattransport.DriverOptions) (chattransport.SessionDriver, error) {
			inner, err := script.factory()(o)
			return newHostedDriver(inner, o.Generation, hostedOptions{rules: rules}), err
		}}); err != nil {
			t.Fatal(err)
		}
	}
	open("bound", hostRules{confined: true})
	open("free", hostRules{})
	open("secret", hostRules{})
	open("mine", hostRules{})
	governed := hostEdition() == hostEditionGoverned
	marshalLaunch := HostLaunch{Role: HostRoleMarshal, Provider: "claude", Binary: "/bin/claude", Args: preparedArgs("claude", "", HostRoleMarshal, governed, false)}
	session := HostLaunch{Role: HostRoleSession, Provider: "claude", Binary: "/bin/claude"}
	for _, c := range []struct {
		id     string
		launch HostLaunch
		kind   error
	}{{"bound", marshalLaunch, nil}, {"bound", session, model.ErrConflict}, {"free", session, nil}, {"free", marshalLaunch, model.ErrConflict}} {
		c.launch.ID = c.id
		if _, err := h.Sessions().Launch(t.Context(), c.launch); !errors.Is(err, c.kind) {
			t.Errorf("%s as %s: %v", c.id, c.launch.Role, err)
		}
	}
	if role, free, err := h.Sessions().LaunchedAs(t.Context(), "bound"); err != nil || role != HostRoleMarshal || free {
		t.Errorf("%q %v %v", role, free, err)
	}
	// What was recorded at the start is not changed by a client that joins.
	launch := func(l HostLaunch) {
		if _, err := h.Sessions().Launch(t.Context(), l); err != nil {
			t.Fatal(err)
		}
	}
	secret := session
	secret.ID, secret.Secrets = "secret", func() []string { return nil }
	launch(secret)
	secret.Secrets = nil
	launch(secret)
	if hostEdition() == hostEditionDefault { // only there is a Marshal free
		mine := HostLaunch{ID: "mine", Role: HostRoleMarshal, Free: true, Provider: "claude", Binary: "/bin/claude"}
		launch(mine)
		mine.Role, mine.Free = HostRoleSession, false
		launch(mine)
		if role, free, err := h.Sessions().LaunchedAs(t.Context(), "mine"); err != nil || role != HostRoleMarshal || !free {
			t.Errorf("%q %v %v", role, free, err)
		}
	}
	if l, ok := (hostLaunchedAs{Role: HostRoleSession, Model: "Some model", Binary: "/opt/agy"}).again(HostConversation{ID: "c", Provider: "agy", ProviderSession: "p"}); !ok ||
		l.Model != "Some model" || l.Binary != "/opt/agy" || l.ProviderSession != "p" {
		t.Errorf("%+v %v", l, ok)
	}
	// A new host goes on by itself only with what the table alone can start.
	if start, err := h.Sessions().StartAgain(HostConversation{ID: "free", Provider: "claude"}); err != nil || start.Driver == nil || start.ID != "free" {
		t.Errorf("%+v %v", start, err)
	}
	for _, id := range []string{"bound", "none", "secret", "mine"} {
		if _, err := h.Sessions().StartAgain(HostConversation{ID: id, Provider: "claude"}); !errors.Is(err, model.ErrUnavailable) {
			t.Errorf("%s: %v", id, err)
		}
	}
	if role, _, err := h.Sessions().LaunchedAs(t.Context(), "none"); err != nil || role != "" {
		t.Errorf("%q %v", role, err)
	}
}
