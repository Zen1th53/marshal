package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/statepath"
)

func TestMarshalIntakeValidationPreservesSavedPreference(t *testing.T) {
	r := architectureServerRuntime(t)
	if err := r.SaveMarshalIntake("English"); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(statepath.Path(r.ProjectRoot()), "marshal-intake.json")
	for _, language := range []string{"", "  ", "English\n", strings.Repeat("a", 101), string([]byte{0xff})} {
		if err := r.SaveMarshalIntake(language); err == nil {
			t.Fatalf("accepted invalid language %q", language)
		}
		data, err := os.ReadFile(path)
		if err != nil || string(data) != `{"language":"English"}` {
			t.Fatalf("invalid intake replaced preference: %s %v", data, err)
		}
	}
}
