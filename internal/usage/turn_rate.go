package usage

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

// A structured Claude chat ends each reply with a result record. The record's
// duration_api_ms and modelUsage count every model call of the session so far,
// subagents and secondary models included, so one reply is the difference
// between two results of the same process. The record's usage field must not be
// paired with that time: it covers only the main conversation of one reply.

const (
	// maxTurnSamples is how many of a chat's last replies its speed covers.
	maxTurnSamples = 10
	// maxTurnSessions bounds the cache file.
	maxTurnSessions = 32
	// maxTurnRate drops a provider's absurd timing.
	maxTurnRate = 1e6
)

// ClaudeTurnRateCache is where the last replies of each Claude chat are kept,
// so a resumed chat has its speed back.
func ClaudeTurnRateCache() string {
	dir, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "marshal", "claude-turn-rates.json")
}

type turnSample struct {
	OutputTokens int64     `json:"output_tokens"`
	APIMs        int64     `json:"duration_api_ms"`
	At           time.Time `json:"at"`
}

// turnRing is the last replies of one session, all by one model.
type turnRing struct {
	Model   string       `json:"model"`
	Samples []turnSample `json:"samples"`
}

type turnRateRecord struct {
	Sessions map[string]turnRing `json:"sessions"`
}

// turnRates is what the Board reads while it paints.
var turnRates = struct {
	sync.Mutex
	rings map[string]turnRing
}{rings: map[string]turnRing{}}

// turnRateFile orders this process's updates of the cache file.
var turnRateFile sync.Mutex

var logTurnRateWrite sync.Once

// ClaudeTurnRate is the output tokens per second of model time over the last
// replies of a structured Claude chat, and how many replies that covers. ok is
// false when the provider has not reported both numbers. It reads memory only.
func ClaudeTurnRate(sessionID string) (rate float64, samples int, ok bool) {
	turnRates.Lock()
	defer turnRates.Unlock()
	return turnRates.rings[sessionID].rate()
}

// rate divides the sums, so a long reply weighs more than a short one.
func (r turnRing) rate() (float64, int, bool) {
	var tokens, ms float64
	for _, s := range r.Samples {
		tokens += float64(s.OutputTokens)
		ms += float64(s.APIMs)
	}
	rate := tokens * 1000 / ms
	if math.IsNaN(rate) || rate <= 0 || rate >= maxTurnRate {
		return 0, 0, false
	}
	return rate, len(r.Samples), true
}

// ClaudeTurns measures the replies of one Claude process. The totals belong to
// the process, so every process needs its own. It is used by one goroutine.
type ClaudeTurns struct {
	path    string
	session string
	ring    turnRing
	// tokens and apiMs are the totals of the last result. While counted is
	// false they are unknown, and the next result only sets them.
	tokens, apiMs int64
	counted       bool
}

// NewClaudeTurns starts measuring a process that continues the session resumed,
// or a new one when resumed is empty. Depending on its version, Claude Code
// starts a resumed session's totals at zero or at their saved values, so the
// first reply after a resume is not measured. The figure of a resumed session
// is hidden until the process names its model.
func NewClaudeTurns(resumed string) *ClaudeTurns {
	if resumed != "" {
		turnRates.Lock()
		delete(turnRates.rings, resumed)
		turnRates.Unlock()
	}
	return &ClaudeTurns{path: ClaudeTurnRateCache(), counted: resumed == ""}
}

// Record keeps what a stream-json line says about the chat's speed. Any other
// line costs two byte searches.
func (t *ClaudeTurns) Record(line []byte) { t.record(line, time.Now()) }

func (t *ClaudeTurns) record(line []byte, now time.Time) {
	if t == nil || !bytes.Contains(line, []byte(`"duration_api_ms"`)) && !bytes.Contains(line, []byte(`"init"`)) {
		return
	}
	var l struct {
		Type       string `json:"type"`
		Subtype    string `json:"subtype"`
		SessionID  string `json:"session_id"`
		Model      string `json:"model"`
		IsError    bool   `json:"is_error"`
		APIMs      *int64 `json:"duration_api_ms"`
		ModelUsage map[string]struct {
			OutputTokens *int64 `json:"outputTokens"`
		} `json:"modelUsage"`
	}
	if json.Unmarshal(line, &l) != nil {
		return // the chat's own parser reports a malformed line
	}
	switch {
	case l.Type == "system" && l.Subtype == "init":
		t.begin(l.SessionID, l.Model)
	case l.Type == "result":
		if l.APIMs == nil || *l.APIMs < 0 || len(l.ModelUsage) == 0 {
			return
		}
		var tokens int64
		for _, m := range l.ModelUsage {
			if m.OutputTokens == nil || *m.OutputTokens < 0 || *m.OutputTokens > math.MaxInt64-tokens {
				return
			}
			tokens += *m.OutputTokens
		}
		last := *t
		t.tokens, t.apiMs, t.counted = tokens, *l.APIMs, true
		s := turnSample{OutputTokens: tokens - last.tokens, APIMs: *l.APIMs - last.apiMs, At: now.UTC()}
		// A reply that failed can have model time without its tokens.
		failed := l.IsError || l.Subtype != "" && l.Subtype != "success"
		if !last.counted || failed || t.session == "" || l.SessionID != t.session || !s.valid() {
			return
		}
		t.ring.Samples = lastSamples(append(slices.Clone(t.ring.Samples), s))
		t.publish()
		t.save()
	}
}

// begin follows the session and model that every turn starts by naming.
// Replies of another session or model are never averaged together.
func (t *ClaudeTurns) begin(session, model string) {
	if !plainID(session) || model == "" || len(model) > 256 || session == t.session && model == t.ring.Model {
		return
	}
	switch {
	case t.session == "":
		t.ring = turnRing{Model: model}
		if saved := readTurnRates(t.path).Sessions[session]; saved.Model == model {
			t.ring.Samples = saved.Samples
		}
	case session != t.session:
		t.ring, t.counted = turnRing{Model: model}, false
	default:
		t.ring = turnRing{Model: model}
	}
	t.session = session
	t.publish()
}

func (t *ClaudeTurns) publish() {
	turnRates.Lock()
	defer turnRates.Unlock()
	turnRates.rings[t.session] = t.ring
}

// save merges this session into the cache file. When another Marshal writes at
// the same moment one of the two updates is lost until that chat's next reply,
// which writes all of its samples again.
func (t *ClaudeTurns) save() {
	if t.path == "" {
		return
	}
	turnRateFile.Lock()
	defer turnRateFile.Unlock()
	rec := readTurnRates(t.path)
	rec.Sessions[t.session] = t.ring
	for len(rec.Sessions) > maxTurnSessions {
		oldest := ""
		for id, ring := range rec.Sessions {
			if oldest == "" || ring.last().Before(rec.Sessions[oldest].last()) {
				oldest = id
			}
		}
		delete(rec.Sessions, oldest)
	}
	data, err := json.Marshal(rec)
	if err != nil {
		return
	}
	if err := writeProviderCache(t.path, data); err != nil {
		logTurnRateWrite.Do(func() { slog.Warn("could not write the Claude chat speed cache", "cause", err) })
	}
}

// readTurnRates is the usable part of the cache file; a missing or damaged
// file holds nothing.
func readTurnRates(path string) turnRateRecord {
	rec := turnRateRecord{}
	if data, err := readQuotaFile(path, maxProviderCacheBytes); err != nil || json.Unmarshal(data, &rec) != nil {
		rec = turnRateRecord{}
	}
	if rec.Sessions == nil {
		rec.Sessions = map[string]turnRing{}
	}
	for id, ring := range rec.Sessions {
		ring.Samples = lastSamples(slices.DeleteFunc(ring.Samples, func(s turnSample) bool { return !s.valid() }))
		if len(ring.Samples) == 0 {
			delete(rec.Sessions, id)
			continue
		}
		rec.Sessions[id] = ring
	}
	return rec
}

func (s turnSample) valid() bool { return s.OutputTokens > 0 && s.APIMs > 0 }

func (r turnRing) last() time.Time {
	if len(r.Samples) == 0 {
		return time.Time{}
	}
	return r.Samples[len(r.Samples)-1].At
}

func lastSamples(s []turnSample) []turnSample { return s[max(0, len(s)-maxTurnSamples):] }
