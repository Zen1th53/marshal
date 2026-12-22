package usage

import (
	"bytes"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"
)

var turnAt = time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)

// turnTest gives a test its own cache file and an empty set of figures.
func turnTest(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, "cache"))
	forgetTurnRates()
	t.Cleanup(forgetTurnRates)
}

// forgetTurnRates is what a restart of Marshal does to the figures in memory.
func forgetTurnRates() {
	turnRates.Lock()
	defer turnRates.Unlock()
	turnRates.rings = map[string]turnRing{}
}

func initLine(session, model string) string {
	return fmt.Sprintf(`{"type":"system","subtype":"init","session_id":%q,"model":%q}`, session, model)
}

// resultLine carries a process's totals, as Claude Code writes them.
func resultLine(session string, tokens, apiMs int64) string {
	return fmt.Sprintf(`{"type":"result","subtype":"success","is_error":false,"session_id":%q,"duration_api_ms":%d,"usage":{"output_tokens":1},"modelUsage":{"m":{"outputTokens":%d}}}`, session, apiMs, tokens)
}

func feed(turns *ClaudeTurns, lines ...string) {
	for _, line := range lines {
		turns.record([]byte(line), turnAt)
	}
}

func wantRate(t *testing.T, session string, want float64, samples int) {
	t.Helper()
	got, n, ok := ClaudeTurnRate(session)
	if ok != (samples > 0) || n != samples || math.Abs(got-want) > 1e-9 {
		t.Fatalf("speed of %s = %v over %d replies (%v), want %v over %d", session, got, n, ok, want, samples)
	}
}

// The gate: a result's modelUsage and duration_api_ms are totals of the
// process, and its usage is one reply of the main conversation only.
func TestClaudeTurnsMeasureTheDifferenceBetweenResults(t *testing.T) {
	turnTest(t)
	data, err := os.ReadFile("testdata/synthetic_claude_multiturn.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	turns := NewClaudeTurns("")
	var got []turnSample
	for _, line := range bytes.Split(data, []byte("\n")) {
		before := len(turns.ring.Samples)
		turns.record(line, turnAt)
		if len(turns.ring.Samples) > before {
			got = append(got, turns.ring.Samples[before])
		}
	}
	want := []turnSample{
		{OutputTokens: 4000, APIMs: 50000, At: turnAt},
		{OutputTokens: 500, APIMs: 6000, At: turnAt},
		// A subagent and a second model: their tokens and time both count.
		{OutputTokens: 1400, APIMs: 20000, At: turnAt},
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("replies %+v, want %+v", got, want)
	}
	wantRate(t, "synthetic-session", 5900.0/76, 3)
}

// The recorded probe reports its output tokens without modelUsage, so they
// cannot be paired with the model time.
func TestClaudeTurnsIgnoreTheProbeWithoutModelUsage(t *testing.T) {
	turnTest(t)
	data, err := os.ReadFile("../adapter/claude/testdata/probe-stream-json.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(data, []byte(`"duration_api_ms":6982`)) {
		t.Fatal("the probe has no result record")
	}
	turns := NewClaudeTurns("")
	for _, line := range bytes.Split(data, []byte("\n")) {
		turns.record(line, turnAt)
	}
	if len(turns.ring.Samples) != 0 || turns.tokens != 0 || turns.apiMs != 0 {
		t.Fatalf("measured %+v", turns)
	}
}

func TestClaudeTurnsWithoutBothNumbers(t *testing.T) {
	for name, line := range map[string]string{
		"no model time":                     `{"type":"result","subtype":"success","session_id":"s","modelUsage":{"m":{"outputTokens":50}}}`,
		"zero model time":                   resultLine("s", 50, 0),
		"no tokens":                         resultLine("s", 0, 1000),
		"token count missing for one model": `{"type":"result","subtype":"success","session_id":"s","duration_api_ms":1000,"modelUsage":{"m":{"outputTokens":50},"n":{}}}`,
		"negative tokens":                   resultLine("s", -5, 1000),
		"negative time":                     resultLine("s", 50, -1),
		"another session":                   resultLine("other", 50, 1000),
		"failed":                            `{"type":"result","subtype":"error_during_execution","session_id":"s","duration_api_ms":1000,"modelUsage":{"m":{"outputTokens":50}}}`,
		"an error":                          `{"type":"result","subtype":"success","is_error":true,"session_id":"s","duration_api_ms":1000,"modelUsage":{"m":{"outputTokens":50}}}`,
		"quoted by a tool":                  `{"type":"user","session_id":"s","duration_api_ms":1000,"modelUsage":{"m":{"outputTokens":50}}}`,
		"damaged":                           `{"type":"result","duration_api_ms":`,
		"absurd":                            resultLine("s", 5_000_000, 1),
	} {
		t.Run(name, func(t *testing.T) {
			turnTest(t)
			turns := NewClaudeTurns("")
			feed(turns, initLine("s", "m"), line)
			wantRate(t, "s", 0, 0)
		})
	}
}

// A failed reply is not a sample, and its tokens do not leak into the next.
func TestClaudeTurnsStepOverAFailedReply(t *testing.T) {
	turnTest(t)
	turns := NewClaudeTurns("")
	feed(turns, initLine("s", "m"), resultLine("s", 100, 1000),
		`{"type":"result","subtype":"error_during_execution","is_error":true,"session_id":"s","duration_api_ms":9000,"modelUsage":{"m":{"outputTokens":110}}}`,
		resultLine("s", 410, 10000))
	wantRate(t, "s", 400.0/2, 2)
}

func TestClaudeTurnsKeepTheLastTenReplies(t *testing.T) {
	turnTest(t)
	turns := NewClaudeTurns("")
	feed(turns, initLine("s", "m"))
	replies := [][2]int64{ // tokens, milliseconds
		{100, 1_000_000}, // the first one is very slow
		{200, 1000}, {300, 2000}, {400, 3000}, {500, 4000}, {600, 5000},
		{700, 1000}, {800, 2000}, {900, 3000}, {1000, 4000}, {1100, 5000},
	}
	var tokens, ms int64
	for i, r := range replies {
		tokens, ms = tokens+r[0], ms+r[1]
		feed(turns, resultLine("s", tokens, ms))
		if i == 9 {
			wantRate(t, "s", 5500.0/1025, 10)
		}
	}
	wantRate(t, "s", 6500.0/30, 10) // without the first
}

func TestClaudeTurnsClearOnAnotherModelOrSession(t *testing.T) {
	turnTest(t)
	turns := NewClaudeTurns("")
	feed(turns, initLine("s", "m"), resultLine("s", 1000, 10000), initLine("s", "m"))
	wantRate(t, "s", 100, 1)

	feed(turns, initLine("s", "n"))
	wantRate(t, "s", 0, 0)
	// The totals go on: only the new reply is measured.
	feed(turns, resultLine("s", 1200, 11000))
	wantRate(t, "s", 200, 1)

	feed(turns, initLine("next", "n"))
	wantRate(t, "next", 0, 0)
	// Whether the totals went on is not known, so this reply only sets them.
	feed(turns, resultLine("next", 1300, 12000))
	wantRate(t, "next", 0, 0)
	feed(turns, resultLine("next", 1350, 13000))
	wantRate(t, "next", 50, 1)
}

func TestClaudeTurnsAfterARestart(t *testing.T) {
	for name, first := range map[string][2]int64{
		"totals saved":               {1100, 11000},
		"totals start at zero":       {90, 1000},
		"totals start at zero, long": {9000, 20000},
	} {
		t.Run(name, func(t *testing.T) {
			turnTest(t)
			feed(NewClaudeTurns(""), initLine("s", "m"), resultLine("s", 1000, 10000))
			forgetTurnRates()

			turns := NewClaudeTurns("s")
			wantRate(t, "s", 0, 0)
			feed(turns, initLine("s", "m"))
			wantRate(t, "s", 100, 1)
			feed(turns, resultLine("s", first[0], first[1]))
			wantRate(t, "s", 100, 1)
			feed(turns, resultLine("s", first[0]+300, first[1]+3000+1000))
			wantRate(t, "s", 1300.0/14, 2)
		})
	}
	t.Run("another model", func(t *testing.T) {
		turnTest(t)
		feed(NewClaudeTurns(""), initLine("s", "m"), resultLine("s", 1000, 10000))
		turns := NewClaudeTurns("s")
		wantRate(t, "s", 0, 0) // hidden before the new model is named
		feed(turns, initLine("s", "n"))
		wantRate(t, "s", 0, 0)
	})
}

func TestClaudeTurnRateCacheFile(t *testing.T) {
	turnTest(t)
	path := ClaudeTurnRateCache()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	// A damaged file is no history, and the next reply replaces it.
	if err := os.WriteFile(path, []byte(`{"sessions":`), 0o600); err != nil {
		t.Fatal(err)
	}
	for i := range maxTurnSessions + 3 {
		turns := NewClaudeTurns("")
		session := fmt.Sprintf("s%02d", i)
		turns.record([]byte(initLine(session, "m")), turnAt)
		turns.record([]byte(resultLine(session, 100, 1000)), turnAt.Add(time.Duration(i)*time.Minute))
	}
	rec := readTurnRates(path)
	if _, old := rec.Sessions["s02"]; len(rec.Sessions) != maxTurnSessions || old {
		t.Fatalf("%d sessions kept, the oldest still there: %v", len(rec.Sessions), old)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("cache file %v %v", info, err)
	}
	// Impossible saved figures are dropped.
	if err := os.WriteFile(path, []byte(`{"sessions":{"s":{"model":"m","samples":[{"output_tokens":5,"duration_api_ms":0},{"output_tokens":-1,"duration_api_ms":9}]}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if rec := readTurnRates(path); len(rec.Sessions) != 0 {
		t.Fatalf("kept %+v", rec)
	}
}
