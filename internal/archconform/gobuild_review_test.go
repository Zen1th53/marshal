package archconform

import "testing"

func TestGoReviewBuildOwnership(t *testing.T) {
	files := map[string]string{
		"go.mod":           "module example.org/app\n",
		"main_linux.go":    "package main\nimport _ \"example.org/app/lib\"\nfunc main() {}\n",
		"lib/a_linux.go":   "package lib\n",
		"lib/a_windows.go": "package lib\n",
	}
	r := exactReport(t, compiled(part("app", "*"), part("linux", "lib/a_linux.go"), part("windows", "lib/a_windows.go")), files)
	if got, want := edgeList(r), "main_linux.go: app -> linux"; got != want || len(r.Unknown) != 0 {
		t.Fatalf("edges %q, want %q, unknowns %q", got, want, unknownList(r))
	}
}

func TestGoBuildOwnershipCombinesImporterAndTargetConstraints(t *testing.T) {
	files := map[string]string{
		"go.mod":                   "module example.org/app\n",
		"main_linux_amd64.go":      "//go:build integration && !android\n\npackage main\nimport _ \"example.org/app/lib\"\n",
		"lib/positive_linux.go":    "//go:build amd64 && integration\n\npackage lib\n",
		"lib/negative_linux.go":    "//go:build !integration\n\npackage lib\n",
		"lib/other_arch_linux.go":  "//go:build arm64\n\npackage lib\n",
		"lib/other_os_android.go":  "package lib\n",
		"lib/disjunction_linux.go": "//go:build (integration && arm64) || (amd64 && !integration)\n\npackage lib\n",
	}
	c := compiled(part("app", "*"), part("positive", "lib/positive_linux.go"), part("negative", "lib/negative_linux.go"),
		part("otherarch", "lib/other_arch_linux.go"), part("otheros", "lib/other_os_android.go"), part("either", "lib/disjunction_linux.go"))
	r := exactReport(t, c, files)
	if got, want := edgeList(r), "main_linux_amd64.go: app -> positive"; got != want || len(r.Unknown) != 0 {
		t.Fatalf("edges %q, want %q, unknowns %q", got, want, unknownList(r))
	}

	// A changed-file check sees the headers of unchanged target files.
	s, err := NewSnapshot(memoryTree(files))
	if err != nil {
		t.Fatal(err)
	}
	edges, unknowns, err := CheckChanged(NewMap(c), s, []string{"main_linux_amd64.go"}, nil)
	if err != nil || len(edges) != 1 || edges[0].Uses != "positive" || len(unknowns) != 0 {
		t.Fatalf("changed-file check = %+v, unknowns %+v, error %v", edges, unknowns, err)
	}

	// Android is a Linux build tag as well as its own GOOS.
	files["main_linux_amd64.go"] = "//go:build android\n\npackage main\nimport _ \"example.org/app/lib\"\n"
	files["lib/positive_linux.go"] = "package lib\n"
	files["lib/negative_linux.go"] = "//go:build !android\n\npackage lib\n"
	files["lib/disjunction_linux.go"] = "//go:build windows\n\npackage lib\n"
	r = exactReport(t, c, files)
	if got, want := edgeList(r), "main_linux_amd64.go: app -> otheros; main_linux_amd64.go: app -> positive"; got != want || len(r.Unknown) != 0 {
		t.Fatalf("Android edges %q, want %q, unknowns %q", got, want, unknownList(r))
	}
}

func TestGoBuildOwnershipCountsUnreadCompatibleCandidates(t *testing.T) {
	files := map[string]string{
		"go.mod":           "module example.org/app\n",
		"main_linux.go":    "package main\nimport _ \"example.org/app/lib\"\n",
		"lib/a_linux.go":   "package lib\n",
		"lib/b_linux.go":   "package lib\n",
		"lib/c_windows.go": "package lib\n",
	}
	s, err := NewSnapshot(memoryTree(files, "lib/b_linux.go", "lib/c_windows.go"))
	if err != nil {
		t.Fatal(err)
	}
	m := NewMap(compiled(part("app", "*"), part("readable", "lib/a_linux.go"), part("unread", "lib/b_linux.go"), part("windows", "lib/c_windows.go")))
	edges, unknowns, err := CheckChanged(m, s, []string{"main_linux.go"}, nil)
	if err != nil || len(edges) != 1 || edges[0].Uses != "readable" ||
		len(unknowns) != 1 || unknowns[0].Kind != KindUnresolvedImport || unknowns[0].Reason != ReasonGoBuildUndecided {
		t.Fatalf("changed-file check = %+v, unknowns %+v, error %v", edges, unknowns, err)
	}

	delete(files, "lib/b_linux.go")
	s, err = NewSnapshot(memoryTree(files, "lib/c_windows.go"))
	if err != nil {
		t.Fatal(err)
	}
	edges, unknowns, err = CheckChanged(m, s, []string{"main_linux.go"}, nil)
	if err != nil || len(edges) != 1 || edges[0].Uses != "readable" || len(unknowns) != 0 {
		t.Fatalf("changed-file check = %+v, unknowns %+v, error %v", edges, unknowns, err)
	}
}
