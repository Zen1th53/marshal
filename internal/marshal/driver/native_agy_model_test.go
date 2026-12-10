package driver

import (
	"slices"
	"testing"
)

func TestNativeLaunchCarriesCheckedModel(t *testing.T) {
	for _, c := range []struct {
		driver Native
		model  string
	}{
		{Codex("codex"), "gpt-6.2-sol"},
		{Agy("agy"), "gemini-4-neon-high"},
	} {
		t.Run(c.driver.Provider, func(t *testing.T) {
			args := c.driver.Args(Request{Brief: "work", Model: c.model})
			index := slices.Index(args, "--model")
			if index < 0 || index+1 >= len(args) || args[index+1] != c.model || slices.Contains(args[index+1:], "--model") {
				t.Fatalf("argv %q does not pass --model %s exactly once", args, c.model)
			}
			if bare := c.driver.Args(Request{Brief: "work"}); slices.Contains(bare, "--model") {
				t.Fatalf("argv %q names a model the request did not carry", bare)
			}
		})
	}
}
