package driver

import (
	"slices"
	"testing"
)

// The agy launch names the model MARSHAL checked the limit of: the request's
// model reaches the CLI as --model, exactly once and unchanged, so agy never
// starts on its configured default in another model group. Only a request
// with no model leaves the flag out.
func TestAgyLaunchCarriesTheModelMarshalChecked(t *testing.T) {
	const checked = "gemini-4-neon-high"
	args := Agy("agy").Args(Request{Brief: "work", Model: checked})
	index := slices.Index(args, "--model")
	if index < 0 || index+1 >= len(args) || args[index+1] != checked {
		t.Fatalf("agy argv %q does not pass --model %s", args, checked)
	}
	count := 0
	for _, a := range args {
		if a == "--model" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("agy argv %q names a model %d times", args, count)
	}
	if bare := Agy("agy").Args(Request{Brief: "work"}); slices.Contains(bare, "--model") {
		t.Fatalf("agy argv %q names a model the request did not carry", bare)
	}
}
