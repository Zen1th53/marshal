package settings

import (
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"slices"
	"strings"
)

type change struct {
	Key string `json:"key"`
	New string `json:"new"`
}

// codexHome is the home that is on. Of several, after a write that stopped half way,
// the one that was changed last counts.
func codexHome(values map[string]string, changes []change) string {
	const prefix = "codex-home:"
	on := func(key string) (string, bool) {
		home, is := strings.CutPrefix(key, prefix)
		return home, is && home != "" && home != "start" && values[key] == "on"
	}
	for _, c := range slices.Backward(changes) {
		if strings.HasPrefix(c.Key, prefix) && c.New == "on" && values[c.Key] == "on" {
			home, _ := on(c.Key) // "start" was a choice too: the usual one
			return home
		}
	}
	for _, key := range slices.Sorted(maps.Keys(values)) {
		if home, is := on(key); is {
			return home
		}
	}
	return ""
}

// ReadOne reads a setting that had a file of its own in the project: a record, or in
// the first versions only the value. It is "" when nothing was chosen.
func ReadOne(path, key string) (string, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	line := strings.TrimSpace(string(data))
	if !strings.HasPrefix(line, "{") {
		return line, nil
	}
	var kept struct {
		Values map[string]string `json:"values"`
	}
	err = json.Unmarshal(data, &kept)
	return kept.Values[key], err
}

// Work is what was chosen for the workers of one project; 0 and nil are nothing. Engines
// have their names of then.
type Work struct {
	AtOnce, Minutes int
	OfEngine        map[string]int
	Silent          int              // minutes until the word about a silent worker
	NeverSilent     bool             // that word was switched off
	Models          map[string]Start // the model and effort of an engine
	Off             []string         // engines that were off for workers
	TestCommand     bool             // the beginning of a test command was kept
	Other           []string         // as in User
}

// The earlier Marshal wrote these down also when nobody had chosen them.
const (
	usualSilence = 15
	usualReturns = 2
)

// ReadWork reads the saved settings of a project.
func ReadWork(data []byte) (Work, error) {
	var s struct {
		AtOnce   int            `json:"GlobalCap"`
		OfEngine map[string]int `json:"ProviderLimits"`
		Minutes  int            `json:"manual_build_minutes"`
		Models   string         `json:"worker_models"`
		Efforts  string         `json:"worker_efforts"`
		Off      string         `json:"disabled_providers"`
		Test     string         `json:"worker_test_command"`
		Silent   int            `json:"WorkerStallMinutes"`
		Never    bool           `json:"worker_stall_off"`

		Accepts  string `json:"AcceptanceMode"`
		Returns  *int   `json:"ReworkLimit"`
		Control  string `json:"Control"`
		Reviewer string `json:"review_provider"`
		Review   struct {
			Final       string `json:"finalProvider"`
			Cross       string `json:"crossReview"`
			Design      string `json:"design"`
			Conformance string `json:"conformance"`
		} `json:"ReviewPolicy"`
		Commands  string `json:"worker_allow_commands"`
		Folders   string `json:"worker_read_dirs"`
		Instead   string `json:"failover_order"`
		Retries   *int   `json:"infra_retry_limit"`
		Streak    *int   `json:"infra_failover_streak"`
		Rest      *int   `json:"infra_cooldown_seconds"`
		Fresh     *int   `json:"fresh_session_retry_limit"`
		CheckTime *int   `json:"verification_timeout_seconds"`
	}
	if err := json.Unmarshal(data, &s); err != nil {
		return Work{}, err
	}
	w := Work{AtOnce: s.AtOnce, Minutes: s.Minutes, NeverSilent: s.Never, TestCommand: strings.TrimSpace(s.Test) != ""}
	if !s.Never && s.Silent != usualSilence {
		w.Silent = s.Silent
	}
	for engine, n := range s.OfEngine {
		if n > 0 {
			if w.OfEngine == nil {
				w.OfEngine = map[string]int{}
			}
			w.OfEngine[engine] = n
		}
	}
	chosen := func(value, usual string) bool { return value != "" && value != usual }
	for _, one := range []struct {
		is   bool
		name string
	}{
		{chosen(s.Accepts, "marshal"), "who accepts finished work"},
		{chosen(s.Reviewer, "any") || chosen(s.Review.Final, "any"), "which engine reviews"},
		{chosen(s.Review.Cross, "required") || chosen(s.Review.Design, "on-demand") || chosen(s.Review.Conformance, "enforce"), "which reviews are made"},
		{s.Returns != nil && *s.Returns != usualReturns, "how often work can be sent back"},
		{chosen(s.Control, "free"), "how strictly workers follow their instructions"},
		{s.Commands != "" || s.Folders != "", "what workers may run and read without asking"},
		{s.Instead != "" || s.Retries != nil || s.Streak != nil || s.Rest != nil || s.Fresh != nil, "what happens when an engine fails"},
		{s.CheckTime != nil, "the longest time for a check"},
	} {
		if one.is {
			w.Other = append(w.Other, one.name)
		}
	}
	for _, engine := range strings.Split(s.Off, ",") {
		if engine = strings.TrimSpace(engine); engine != "" {
			w.Off = append(w.Off, engine)
		}
	}
	each := func(list string, put func(b *Start, value string)) {
		for _, one := range strings.Split(list, ",") {
			engine, value, _ := strings.Cut(strings.TrimSpace(one), "=")
			if value == "" || value == "none" { // left to the engine
				continue
			}
			if w.Models == nil {
				w.Models = map[string]Start{}
			}
			b := w.Models[engine]
			put(&b, value)
			w.Models[engine] = b
		}
	}
	each(s.Models, func(b *Start, v string) { b.Model = v })
	each(s.Efforts, func(b *Start, v string) { b.Effort = v })
	return w, nil
}
