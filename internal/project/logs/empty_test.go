package logs

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Emptying is cut off at any place, also with only some of the bytes of a step on the disk.
// Each line can be read then, nothing but the names has changed, and the next call does the
// rest, although what is left of a name does not look like one any more.
func TestEmptyingThatWasCutOff(t *testing.T) {
	which := func(l Line) bool {
		return strings.HasPrefix(l.Here, "Name") || strings.HasPrefix(l.Here, `"`) || strings.HasPrefix(l.Here, "<")
	}
	j := Journal{File: filepath.Join(t.TempDir(), "journal.jsonl")}
	for _, here := range []string{`Name "a\b" <ü> \" \\n \`, `"\"Name`, `<x "`, "stays \"\\"} {
		if err := j.Append(Line{Text: "Text.", Kind: "k", Here: here}); err != nil {
			t.Fatal(err)
		}
	}
	whole, err := os.ReadFile(j.File)
	if err != nil {
		t.Fatal(err)
	}
	check := func(at string, done bool) {
		t.Helper()
		now, err := os.ReadFile(j.File)
		if err != nil || len(now) != len(whole) {
			t.Fatalf("%s: %d bytes, %v", at, len(now), err)
		}
		n := 0
		for line := range strings.SplitSeq(string(now), "\n") {
			if line == "" {
				continue
			}
			var l Line
			if err := json.Unmarshal([]byte(line), &l); err != nil || l.Text != "Text." || l.Kind != "k" {
				t.Fatalf("%s: %q, %v", at, line, err)
			}
			if n++; n == 4 && l.Here != "stays \"\\" || n < 4 && done && strings.TrimSpace(l.Here) != "" {
				t.Fatalf("%s: %q", at, line)
			}
		}
		if n != 4 {
			t.Fatalf("%s: %d lines", at, n)
		}
	}
	steps := over(whole, which)
	if len(steps) != 5 {
		t.Fatalf("%d steps", len(steps))
	}
	dice := rand.New(rand.NewPCG(1, 2))
	for cut := range steps {
		for try := range 30 {
			data := append([]byte(nil), whole...)
			for n, step := range steps[:cut+1] {
				for _, p := range step {
					for i, b := range p.with {
						if n < cut || dice.IntN(30) < try { // first none of them, later nearly all
							data[p.at+i] = b
						}
					}
				}
			}
			if err := os.WriteFile(j.File, data, 0o600); err != nil {
				t.Fatal(err)
			}
			at := fmt.Sprint("step ", cut, ", try ", try)
			check(at, false)
			if _, _, err := j.Empty(which); err != nil {
				t.Fatal(err)
			}
			check(at+", again", true)
			if did, _, err := j.Empty(which); did || err != nil {
				t.Fatalf("%s: there was still something to do, %v", at, err)
			}
		}
	}
}
