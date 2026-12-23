package hostlog_test

import (
	"context"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/auth"
	"github.com/Zen1th53/marshal/internal/hostlog"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/store"
)

// The journal stores opaque bytes. It must not learn about providers, the
// interface or the application.
func TestImportsNoOtherMarshalPackage(t *testing.T) {
	names, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, name := range names {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		checked++
		for _, spec := range file.Imports {
			path, _ := strconv.Unquote(spec.Path.Value)
			if strings.HasPrefix(path, "github.com/Zen1th53/") {
				t.Errorf("%s imports %s", name, path)
			}
		}
	}
	if checked == 0 {
		t.Fatal("no source file was checked")
	}
}

// A Marshal that knows nothing about the journal opens the project as before,
// both while a host writes it and after a crash left its side files.
func TestProjectOpensWithTheJournalPresent(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	state := statepath.Path(root)
	if err := os.MkdirAll(state, 0o700); err != nil {
		t.Fatal(err)
	}
	openStore := func() int {
		t.Helper()
		st, err := store.Open(ctx, statepath.Path(root, "state.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()
		if err := st.Migrate(ctx); err != nil {
			t.Fatal(err)
		}
		version, err := st.SchemaVersion(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return version
	}
	before := openStore()

	journal, err := hostlog.Open(ctx, statepath.Path(root, hostlog.FileName), hostlog.Options{Project: "p"})
	if err != nil {
		t.Fatal(err)
	}
	defer journal.Close()
	if _, err := journal.Append(ctx, "s", hostlog.Entry{Kind: "k"}); err != nil {
		t.Fatal(err)
	}
	if err := statepath.Validate(root); err != nil {
		t.Errorf("the state folder is refused: %v", err)
	}
	report, err := auth.InspectStatePermissions(state)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range report.Loose {
		if strings.HasPrefix(name, hostlog.FileName) {
			t.Errorf("%s is open to others", name)
		}
	}
	if after := openStore(); after != before {
		t.Errorf("the store schema went from %d to %d", before, after)
	}
	if _, err := journal.Append(ctx, "s", hostlog.Entry{Kind: "k"}); err != nil {
		t.Errorf("the journal stopped working next to the store: %v", err)
	}
}
