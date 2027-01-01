package session

import (
	"os"
	"slices"
	"testing"
)

func TestWindowsEnvironment(t *testing.T) {
	want := []string{"Path=bin", "USERPROFILE=profile", "Temp=temp"}
	called := false
	Open(t.Context(), Order{Engine: "codex", Env: append(want, "OTHER_KEY=no")}, func(_ string, _ []string, _ string, env []string) (Process, error) {
		called = true
		for _, v := range want {
			if !slices.Contains(env, v) {
				t.Error("missing", v)
			}
		}
		if slices.Contains(env, "OTHER_KEY=no") {
			t.Error("unrelated variable passed")
		}
		return nil, os.ErrNotExist
	})
	if !called {
		t.Fatal("no launch")
	}
}
