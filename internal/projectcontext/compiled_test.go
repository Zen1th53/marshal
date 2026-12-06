package projectcontext

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func shopContract() Contract {
	c := contextContract()
	c.Components = []Component{
		{ID: "api", Responsibility: "HTTP", Paths: []string{"internal/api"}, Dependencies: []string{"store"}},
		{ID: "store", Responsibility: "Data", Paths: []string{"internal/store"}},
		{ID: "web", Responsibility: "Pages", Paths: []string{"web"}},
		{ID: "login", Responsibility: "Sign in", Paths: []string{"web/login"}, Parent: "web"},
	}
	c.Connections = []Connection{{From: "api", To: "store", Carries: "rows", Protocol: "SQL", Access: "RW"}}
	c.ExplicitDependencies = true
	return c
}

// A contract accepted before the compiled mark, the source-file counts and
// the connection kinds keeps its exact JSON and digest: the digest below was
// computed by the code before those fields existed.
func TestLegacyContractDigestIsUnchanged(t *testing.T) {
	c := shopContract()
	digest, err := c.CanonicalDigest()
	if err != nil {
		t.Fatal(err)
	}
	if want := "sha256:2427040b6e16c69fe4593178dc18c2e177074e3713bd3cc8e0031a9d08729a41"; digest != want {
		t.Fatalf("legacy digest changed:\n got %s\nwant %s", digest, want)
	}
	n, err := c.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(n)
	for _, field := range []string{"compiled", "source_files", `"kind"`} {
		if strings.Contains(string(raw), field) {
			t.Fatalf("a legacy contract gained %s: %s", field, raw)
		}
	}
}

// The compiled mark and the fields Marshal writes are part of the digest,
// and are validated.
func TestCompiledMarkIsCanonical(t *testing.T) {
	legacy, _ := shopContract().CanonicalDigest()
	c := shopContract()
	c.Compiled = &Compiled{Engine: 1, Snapshot: "sha256:abc"}
	c.Components[1].SourceFiles = 4
	marked, err := c.CanonicalDigest()
	if err != nil || marked == legacy {
		t.Fatalf("mark did not change the digest: %v", err)
	}
	n, err := c.Canonical()
	if err != nil || n.Compiled == nil || n.Compiled.Engine != 1 || n.Compiled.Snapshot != "sha256:abc" {
		t.Fatalf("canonical lost the mark: %+v %v", n.Compiled, err)
	}
	n.Compiled.Snapshot = "changed"
	if c.Compiled.Snapshot != "sha256:abc" {
		t.Fatal("the canonical copy shares the mark with the original")
	}
	c.Compiled = &Compiled{}
	if _, err := c.Canonical(); err == nil {
		t.Fatal("a mark without an engine version passed")
	}
	c.Compiled = &Compiled{Engine: 1}
	c.Components[1].SourceFiles = -1
	if _, err := c.Canonical(); err == nil {
		t.Fatal("a negative source-file count passed")
	}
}

// An import connection follows a declared dependency. A runtime connection
// is stated, needs no dependency, and may stand beside an import connection
// of the same pair.
func TestConnectionKinds(t *testing.T) {
	c := shopContract()
	// A legacy contract holds no kind: every connection of it describes a
	// declared dependency, as before the field existed.
	for _, kind := range []string{ConnectionImport, ConnectionRuntime} {
		c.Connections = []Connection{{From: "api", To: "store", Carries: "rows", Kind: kind}}
		if _, err := c.Canonical(); err == nil || !strings.Contains(err.Error(), "only a compiled contract") {
			t.Fatalf("a legacy contract took kind %q: %v", kind, err)
		}
	}
	c.Compiled = &Compiled{Engine: 1}
	c.Connections = []Connection{
		{From: "api", To: "store", Carries: "rows", Kind: ConnectionImport},
		{From: "api", To: "store", Carries: "a queue of jobs", Kind: ConnectionRuntime},
		{From: "web", To: "api", Carries: "JSON over HTTP", Protocol: "HTTP", Kind: ConnectionRuntime},
	}
	n, err := c.Canonical()
	if err != nil {
		t.Fatalf("valid kinds refused: %v", err)
	}
	if len(n.Connections) != 3 || n.Connections[0].Kind != ConnectionImport || n.Connections[1].Kind != ConnectionRuntime || n.Connections[2].From != "web" {
		t.Fatalf("connections = %+v", n.Connections)
	}
	bad := map[string][]Connection{
		"an import connection without a dependency":    {{From: "web", To: "api", Carries: "x", Kind: ConnectionImport}},
		"a connection of no kind without a dependency": {{From: "web", To: "api", Carries: "x"}},
		"an unknown kind":                            {{From: "api", To: "store", Carries: "x", Kind: "guess"}},
		"a runtime connection to itself":             {{From: "api", To: "api", Carries: "x", Kind: ConnectionRuntime}},
		"a runtime connection to an undeclared part": {{From: "api", To: "ghost", Carries: "x", Kind: ConnectionRuntime}},
		"two runtime connections of one pair":        {{From: "web", To: "api", Carries: "x", Kind: ConnectionRuntime}, {From: "web", To: "api", Carries: "y", Kind: ConnectionRuntime}},
		"two import connections of one pair":         {{From: "api", To: "store", Carries: "x"}, {From: "api", To: "store", Carries: "y", Kind: ConnectionImport}},
	}
	for name, connections := range bad {
		c.Connections = connections
		if _, err := c.Canonical(); err == nil {
			t.Errorf("%s passed", name)
		}
	}
}

// A direct-files selector names the files directly in a directory and
// nothing below them.
func TestDirectFilesSelector(t *testing.T) {
	for p, want := range map[string]string{"*": ".", "lib/*": "lib", "a/b/*": "a/b"} {
		if dir, ok := DirectFiles(p); !ok || dir != want {
			t.Errorf("DirectFiles(%q) = %q, %v", p, dir, ok)
		}
	}
	for _, p := range []string{"lib", "lib/x.go", "/*", "lib/**", "*.go"} {
		if _, ok := DirectFiles(p); ok {
			t.Errorf("DirectFiles(%q) is a selector", p)
		}
	}
	covers := map[[2]string]bool{
		{"*", "main.go"}: true, {"*", "cmd/main.go"}: false, {"lib/*", "lib/x.py"}: true, {"lib/*", "lib/sub/x.py"}: false, {"lib/*", "lib"}: false,
		{"lib", "lib/sub/x.py"}: true, {"lib", "lib"}: true, {"lib", "library/x.py"}: false,
	}
	for pair, want := range covers {
		if got := PathCovers(pair[0], pair[1]); got != want {
			t.Errorf("PathCovers(%q, %q) = %v", pair[0], pair[1], got)
		}
	}
	if !ValidPath("*") || !ValidPath("lib/*") || ValidPath(".") {
		t.Fatal("selector paths must be valid and \".\" must stay refused")
	}
}

// A child's paths lie inside its parent's: a selector is inside the
// directory it selects from, and a file is inside a selector of its own
// directory.
func TestHierarchyWithSelectors(t *testing.T) {
	parent := Component{ID: "lib", Responsibility: "r", Paths: []string{"lib"}}
	ok := [][]Component{
		{parent, {ID: "files", Responsibility: "r", Paths: []string{"lib/*"}, Parent: "lib"}},
		{parent, {ID: "deep", Responsibility: "r", Paths: []string{"lib/a/*"}, Parent: "lib"}},
		{{ID: "top", Responsibility: "r", Paths: []string{"*"}}, {ID: "main", Responsibility: "r", Paths: []string{"main.go"}, Parent: "top"}},
	}
	for i, components := range ok {
		if p := HierarchyProblem(components); p != "" {
			t.Errorf("case %d refused: %s", i, p)
		}
	}
	bad := [][]Component{
		{parent, {ID: "files", Responsibility: "r", Paths: []string{"other/*"}, Parent: "lib"}},
		{{ID: "top", Responsibility: "r", Paths: []string{"*"}}, {ID: "cmd", Responsibility: "r", Paths: []string{"cmd/main.go"}, Parent: "top"}},
		{{ID: "files", Responsibility: "r", Paths: []string{"lib/*"}}, {ID: "sub", Responsibility: "r", Paths: []string{"lib/sub/x.go"}, Parent: "files"}},
	}
	for i, components := range bad {
		if p := HierarchyProblem(components); !strings.Contains(p, "not inside any path") {
			t.Errorf("case %d passed: %q", i, p)
		}
	}
}

// Planned dependencies belong to a compiled contract: they name another
// active component that is neither inside nor around the planning one, and
// never repeat a dependency. They are part of the canonical contract, so the
// owner accepts them with it.
func TestPlannedDependencies(t *testing.T) {
	c := shopContract()
	c.Components[2].PlannedDependencies = []string{"store", "api"} // web will use store and api
	if _, err := c.Canonical(); err == nil || !strings.Contains(err.Error(), "only a compiled contract") {
		t.Fatalf("a legacy contract took planned dependencies: %v", err)
	}
	c.Compiled = &Compiled{Engine: 1}
	n, err := c.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	var web Component
	for _, v := range n.Components {
		if v.ID == "web" {
			web = v
		}
	}
	if strings.Join(web.PlannedDependencies, ",") != "api,store" || strings.Join(web.Uses(), ",") != "api,store" {
		t.Fatalf("planned = %v uses = %v", web.PlannedDependencies, web.Uses())
	}
	plain, _ := shopCompiled().CanonicalDigest()
	planned, _ := c.CanonicalDigest()
	if plain == planned {
		t.Fatal("a planned dependency is not part of the accepted digest")
	}
	bad := map[string]func(c *Contract){
		"itself":              func(c *Contract) { c.Components[2].PlannedDependencies = []string{"web"} },
		"an undeclared part":  func(c *Contract) { c.Components[2].PlannedDependencies = []string{"ghost"} },
		"a part inside it":    func(c *Contract) { c.Components[2].PlannedDependencies = []string{"login"} },
		"the part around it":  func(c *Contract) { c.Components[3].PlannedDependencies = []string{"web"} },
		"a dependency it has": func(c *Contract) { c.Components[0].PlannedDependencies = []string{"store"} },
		"a removed part": func(c *Contract) {
			c.Components[1].Removed = true
			c.Components[0].Dependencies = nil
			c.Connections = nil
			c.Components[2].PlannedDependencies = []string{"store"}
		},
		"from a removed part": func(c *Contract) {
			c.Components[3].Removed = true
			c.Components[3].PlannedDependencies = []string{"api"}
		},
	}
	for name, change := range bad {
		broken := shopCompiled()
		broken.Components = append([]Component(nil), broken.Components...)
		change(&broken)
		if _, err := broken.Canonical(); err == nil {
			t.Errorf("a planned dependency on %s passed", name)
		}
	}
}

func shopCompiled() Contract {
	c := shopContract()
	c.Compiled = &Compiled{Engine: 1}
	return c
}

// The scope of a task reads planned uses as it reads dependencies: a part
// the task's part will use is in reach, and a part that will use it is a
// consumer.
func TestScopeReadsPlannedUses(t *testing.T) {
	c := shopCompiled()
	c.Components[2].PlannedDependencies = []string{"store"}
	s := ScopeOf(c, []string{"web"})
	if strings.Join(s.Dependencies, ",") != "store" {
		t.Fatalf("dependencies = %v", s.Dependencies)
	}
	if s = ScopeOf(c, []string{"store"}); strings.Join(s.Consumers, ",") != "api,web" {
		t.Fatalf("consumers = %v", s.Consumers)
	}
}

// A compiled contract draws one connection per pair and says where it comes
// from: extracted from the code (with the model's words when it stated the
// pair too), planned, or only stated. A legacy contract draws as before.
func TestCompiledConnectionsAreDrawnOncePerPair(t *testing.T) {
	c := shopCompiled()
	c.Components[2].Dependencies = []string{"api"}
	c.Components[2].PlannedDependencies = []string{"store"}
	c.Connections = []Connection{
		{From: "api", To: "store", Carries: "DB, Open", Protocol: "import", Kind: ConnectionImport},
		{From: "api", To: "store", Carries: "rows", Protocol: "SQL", Access: "RW", Kind: ConnectionRuntime},
		{From: "web", To: "api", Carries: "Serve", Protocol: "import", Kind: ConnectionImport},
		{From: "web", To: "store", Carries: "cached pages", Kind: ConnectionRuntime},
		{From: "store", To: "web", Carries: "change events over a queue", Protocol: "queue", Kind: ConnectionRuntime},
	}
	if _, err := c.Canonical(); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range ContractConnections(c) {
		got = append(got, fmt.Sprintf("%s %s kind=%s carries=%q imports=%q", e.ID(), e.Origin, e.Kind, e.Carries, e.Imports))
	}
	want := []string{
		`api--store extracted kind=runtime carries="rows" imports="DB, Open"`,
		`store--web stated kind=runtime carries="change events over a queue" imports=""`,
		`web--api extracted kind=import carries="Serve" imports="Serve"`,
		`web--store planned kind=runtime carries="cached pages" imports=""`,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("drawn connections:\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	// Between two compiled revisions a planned connection that the code now
	// has is a changed connection; adopting the compiled rules is not.
	built := shopCompiled()
	built.Revision++
	built.Components = append([]Component(nil), c.Components...)
	built.Components[2].Dependencies, built.Components[2].PlannedDependencies = []string{"api", "store"}, nil
	built.Connections = append(append([]Connection(nil), c.Connections...), Connection{From: "web", To: "store", Carries: "Open", Protocol: "import", Kind: ConnectionImport})
	changed := map[string]Change{}
	for _, e := range ContractChanges(c, built).Connections {
		changed[e.ID()] = e.Change
	}
	if changed["web--store"] != ChangeChanged || changed["api--store"] != ChangeExisting || changed["store--web"] != ChangeExisting {
		t.Fatalf("changes = %v", changed)
	}
	legacy := shopContract()
	adopted := shopCompiled()
	adopted.Revision++
	adopted.Connections = []Connection{
		{From: "api", To: "store", Carries: "DB, Open", Protocol: "import", Kind: ConnectionImport},
		{From: "api", To: "store", Carries: "rows", Protocol: "SQL", Access: "RW", Kind: ConnectionRuntime},
	}
	for _, e := range ContractChanges(legacy, adopted).Connections {
		if e.Change != ChangeExisting {
			t.Fatalf("adopting the compiled rules changed %s: %s", e.ID(), e.Change)
		}
	}
	// The legacy view is the stored entry, byte for byte.
	raw, _ := json.Marshal(ContractConnections(legacy))
	if string(raw) != `[{"from":"api","to":"store","carries":"rows","protocol":"SQL","access":"RW"}]` {
		t.Fatalf("legacy view = %s", raw)
	}
}

func TestCompiledContractRejectsDirectoryUnderDirectFilesSelector(t *testing.T) {
	for _, tc := range []struct{ parent, child string }{{"*", "internal"}, {"pkg/*", "pkg/sub"}} {
		t.Run(tc.parent, func(t *testing.T) {
			c := shopContract()
			c.Compiled = &Compiled{Engine: 1}
			c.Components = []Component{
				{ID: "root", Responsibility: "Entry point", Paths: []string{tc.parent}},
				{ID: "api", Responsibility: "Service", Parent: "root", Paths: []string{tc.child}},
			}
			c.Connections = nil
			if _, err := c.Canonical(); err == nil {
				t.Fatalf("directory %q accepted inside direct-files selector %q", tc.child, tc.parent)
			}
		})
	}
}
