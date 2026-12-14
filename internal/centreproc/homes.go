package centreproc

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"github.com/Zen1th53/marshal/internal/workerenv"
	"github.com/google/uuid"
)

// HomeRestart is owned by the running control centre. It records the
// launcher environment before runtime account preferences can change it.
type HomeRestart struct {
	root     string
	initial  workerenv.ProviderHomes
	mu       sync.Mutex
	target   workerenv.ProviderHomes
	id       string
	kept     bool
	restart  workerenv.ProviderHomes
	approved chan struct{}
}

func NewHomeRestart(root string) *HomeRestart {
	return &HomeRestart{root: root, initial: workerenv.ReadProviderHomes(os.Getenv), approved: make(chan struct{})}
}

type HomeChange struct {
	Name, Old, New string
}

type HomeRestartState struct {
	Revision string
	Changes  []HomeChange
	Kept     bool
}

type HomeRestartDecision struct {
	Revision string
	Restart  bool
}

// Offer compares the opening shell with the running centre. A saved or
// automatic Codex switch alone does not create a restart request.
func (r *HomeRestart) Offer(homes workerenv.ProviderHomes) HomeRestartState {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.restart != nil {
		return HomeRestartState{}
	}
	if len(r.changes(homes)) == 0 {
		r.id, r.target, r.kept = "", nil, false
		return HomeRestartState{}
	}
	if !maps.Equal(r.target, homes) || r.kept {
		r.id, r.target, r.kept = uuid.NewString(), maps.Clone(homes), false
	}
	return r.state()
}

func (r *HomeRestart) State() HomeRestartState {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.state()
}

func (r *HomeRestart) state() HomeRestartState {
	if r.target == nil || r.restart != nil {
		return HomeRestartState{}
	}
	changes := r.changes(r.target)
	if len(changes) == 0 {
		return HomeRestartState{}
	}
	data, _ := json.Marshal(changes)
	return HomeRestartState{
		Revision: fmt.Sprintf("%s:%x", r.id, sha256.Sum256(data)),
		Changes:  changes, Kept: r.kept,
	}
}

func (r *HomeRestart) Decide(decision HomeRestartDecision) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	state := r.state()
	if state.Revision == "" || state.Kept || state.Revision != decision.Revision {
		return errors.New("the provider home choice changed; look at the Board again")
	}
	if decision.Restart {
		r.restart = r.target
		close(r.approved)
	} else {
		r.kept = true
	}
	return nil
}

func (r *HomeRestart) Approved() <-chan struct{} { return r.approved }

// RequestedRestart is non-nil only after the owner explicitly chose Restart.
func (r *HomeRestart) RequestedRestart() workerenv.ProviderHomes {
	r.mu.Lock()
	defer r.mu.Unlock()
	return maps.Clone(r.restart)
}

func (r *HomeRestart) changes(target workerenv.ProviderHomes) []HomeChange {
	active := workerenv.ReadProviderHomes(os.Getenv)
	var changes []HomeChange
	for _, key := range slices.Sorted(maps.Keys(r.initial)) {
		before := r.location(r.initial, key)
		old, next := r.location(active, key), r.location(target, key)
		// A Codex home in the opening shell must also match the centre's
		// launch choice. Its active account may match only because it
		// switched after startup.
		codexLaunchChanged := key == "CODEX_HOME" && target[key] != "" && before != next
		if codexLaunchChanged && old == next {
			old = before
		}
		if old != next && (before != next || target[key] != "") {
			changes = append(changes, HomeChange{Name: key, Old: old, New: next})
		}
	}
	return changes
}

func (r *HomeRestart) location(homes workerenv.ProviderHomes, key string) string {
	value := homes[key]
	if value == "" {
		// Use the same default path shape as the providers. Other settings
		// remain explicitly unset, letting the provider select its default.
		var dir string
		switch key {
		case "CODEX_HOME":
			dir = ".codex"
		case "CLAUDE_CONFIG_DIR":
			dir = ".claude"
		case "XDG_CONFIG_HOME":
			dir = ".config"
		case "XDG_DATA_HOME":
			dir = filepath.Join(".local", "share")
		case "XDG_STATE_HOME":
			dir = filepath.Join(".local", "state")
		case "XDG_CACHE_HOME":
			dir = ".cache"
		}
		if dir == "" || homes["HOME"] == "" {
			return ""
		}
		value = filepath.Join(homes["HOME"], dir)
	}
	if !filepath.IsAbs(value) {
		value = filepath.Join(r.root, value)
	}
	return filepath.Clean(value)
}
