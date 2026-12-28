package lookup

import (
	"context"
	"os"
	"strings"
	"testing"
)

// A window asks while the index is being built; it must not wait for the end.
func TestReadyDoesNotWait(t *testing.T) {
	var x *Index
	inside := 0
	x = At(t.TempDir(), Needs{
		Files: func(context.Context) ([]File, error) {
			return []File{{Path: "a.go", Size: 1, Stamp: int64(inside)}}, nil
		},
		Read: func(string) ([]byte, error) { // inside a refresh, with its lock and a transaction
			inside++
			if ready := x.Ready(); ready != (inside > 1) {
				t.Errorf("ready is %v in refresh %d", ready, inside)
			}
			return []byte("package a\n"), nil
		},
	})
	defer x.Close()
	for range 2 {
		if _, err := x.Refresh(t.Context(), nil); err != nil {
			t.Fatal(err)
		}
	}
	if inside != 2 || !x.Ready() {
		t.Error(inside, x.Ready())
	}
}

// An agent's first question builds the index, but does not wait for ever.
func TestFirstQuestion(t *testing.T) {
	x := At(t.TempDir(), Needs{
		Files: func(context.Context) ([]File, error) { return []File{{Path: "a.go", Size: 1, Stamp: 1}}, nil },
		Read:  func(string) ([]byte, error) { return []byte("package a\n\nfunc Near() {}\n"), nil },
	})
	defer x.Close()
	question := `{"id":1,"method":"tools/call","params":{"name":"find_symbol","arguments":{"query":"Near"}}}`
	ask := func() string {
		var out strings.Builder
		if err := x.Serve(t.Context(), strings.NewReader(question), &out); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	before := patience
	patience = 0
	soon := ask()
	patience = before
	if !strings.Contains(soon, "ask again") || x.Ready() {
		t.Error(soon)
	}
	if now := ask(); !strings.Contains(now, "a.go:3-3") {
		t.Error(now)
	}
}

func TestWrapperCall(t *testing.T) {
	x := At(t.TempDir(), Needs{
		Files: func(context.Context) ([]File, error) { return []File{{Path: "wrapper.py"}}, nil },
		Read:  func(p string) ([]byte, error) { return os.ReadFile("testdata/" + p) },
	})
	defer x.Close()
	if _, err := x.Refresh(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	a, err := x.Uses(t.Context(), "f", Page{})
	if err != nil || len(a.Places) != 1 || a.Places[0].File != "wrapper.py" || a.Places[0].From != 2 {
		t.Fatal(a, err)
	}
}
