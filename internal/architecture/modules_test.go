//go:build external

package architecture

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/architecture/files"
	"github.com/Zen1th53/marshal/internal/architecture/links"
)

type moduleSite struct {
	Line int
	Spec *string
	To   string
}

func TestPublicModules(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is unavailable")
	}
	root := os.Getenv("MARSHAL_PUBLIC")
	if root == "" {
		t.Skip("set MARSHAL_PUBLIC to the public checkouts")
	}
	for _, repo := range []string{"core", "svelte", "pinia", "express"} {
		t.Run(repo, func(t *testing.T) {
			dir := filepath.Join(root, repo)
			compiler := filepath.Join(dir, "node_modules/typescript/lib/typescript.js")
			if _, err := os.Stat(compiler); err != nil {
				compiler = filepath.Join(root, "../tools/package/lib/typescript.js")
			}
			if _, err := os.Stat(compiler); err != nil {
				t.Skip("TypeScript compiler missing from checkout and tools")
			}
			dir = must(filepath.Abs(dir))
			tree := must(files.Folder(t.Context(), dir))
			var paths []string
			for _, f := range tree.Files {
				paths = append(paths, f.Path)
			}
			input := map[string]string{}
			err := tree.Each(t.Context(), paths, func(file string, data []byte, problem string) {
				if links.Reads(file) || strings.HasSuffix(file, ".json") {
					if problem != "" {
						t.Fatal(problem)
					}
					input["/"+file] = string(data)
				}
			})
			if err != nil {
				t.Fatal(err)
			}
			cmd := exec.CommandContext(t.Context(), node, "testdata/public/modules.cjs", must(filepath.Abs(compiler)))
			cmd.Env = []string{"NODE_OPTIONS="}
			cmd.Stdin = bytes.NewReader(must(json.Marshal(input)))
			cmd.Stderr = os.Stderr
			var imports map[string][]moduleSite
			if err := json.Unmarshal(must(cmd.Output()), &imports); err != nil {
				t.Fatal(err)
			}
			source := regexp.MustCompile(`\.(?:[mc]?[jt]s|[jt]sx|vue|svelte)$`)
			tracked := strings.Split(string(oracle(t, dir, "git", "ls-files", "-z")), "\x00")
			for _, file := range tracked {
				if source.MatchString(file) && !files.Hidden(file) && must(os.Lstat(filepath.Join(dir, file))).Mode().IsRegular() {
					if _, ok := imports[file]; !ok {
						t.Errorf("compiler omitted %s", file)
					}
				}
			}
			uses, warnings, err := links.Read(t.Context(), paths, tree.Each)
			if err != nil {
				t.Fatal(err)
			}
			kinds := map[string]int{}
			for _, w := range warnings {
				if _, ok := imports[w.File]; !ok {
					continue
				}
				kind := warningKind(w, imports[w.File])
				kinds[kind]++
				if kind == "unknown" {
					t.Errorf("unclassified warning %s", w.Text)
				}
			}
			type pair struct{ from, to string }
			want, got := map[pair]int{}, map[pair]int{}
			sites := 0
			for file, list := range imports {
				sites += len(list)
				for _, s := range list {
					k := pair{file, s.To}
					if s.To != "" && want[k] == 0 {
						want[k] = s.Line
					}
				}
			}
			for _, u := range uses {
				if _, ok := imports[u.From]; ok {
					for _, to := range u.To {
						got[pair{u.From, to}] = u.Line
					}
				}
			}
			right, wrong := 0, 0
			for k := range want {
				if got[k] != 0 {
					right++
					delete(got, k)
					delete(want, k)
				}
			}
			for k, line := range want {
				for other, n := range got {
					if other.from == k.from && n == line {
						wrong++
						t.Log("wrong", k, line, other.to)
						delete(got, other)
						delete(want, k)
						break
					}
				}
			}
			for k, n := range want {
				t.Log("missing", k, n)
			}
			for k, n := range got {
				t.Log("extra", k, n)
			}
			t.Logf("sources=%d sites=%d right=%d missing=%d extra=%d wrong=%d warnings=%v", len(imports), sites, right, len(want), len(got), wrong, kinds)
			if right == 0 || len(want)+len(got)+wrong != 0 {
				t.Error("module links differ")
			}
		})
	}
}

// The map emits one warning per file. Classify the first site independently
// using the compiler's specifier rather than parsing the displayed sentence.
func warningKind(w links.Problem, sites []moduleSite) string {
	for _, site := range sites {
		if site.Line != w.Line || site.To != "" {
			continue
		}
		if site.Spec == nil {
			return "computed"
		}
		spec := *site.Spec
		if !strings.Contains(w.Text, spec) {
			continue
		}
		switch {
		case strings.Contains(spec, "/dist/"):
			return "dist"
		case strings.Contains(spec, "/_output/"):
			return "generated"
		case strings.HasPrefix(spec, "."):
			if strings.HasSuffix(spec, ".svelte") || strings.HasSuffix(spec, ".vue") {
				return "component"
			}
			return "relative"
		case strings.HasPrefix(spec, "~/") || strings.HasPrefix(spec, "$lib/"):
			return "alias"
		default:
			return "package"
		}
	}
	return "unknown"
}
