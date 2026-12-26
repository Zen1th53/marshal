package architecture

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/architecture/files"
	"github.com/Zen1th53/marshal/internal/architecture/functions"
	"github.com/Zen1th53/marshal/internal/architecture/inside"
)

// Function is one thing that a part does.
type Function struct {
	ID, Title string
	Status    string // "works", "partial", "stub", "dead" or "unknown"
}

// Inside is what happens in a part, as an engine read it in the code.
type Inside struct {
	Made      time.Time
	Old       bool // files of the part have changed since
	Functions []Function
	Flows     []Flow
}

// Flow is one thing that happens in a part, step by step. A window places it.
type Flow struct {
	Name  string
	Steps []FlowStep
	Moves []Move
}

// PartFlow is a Flow with the id of the part it happens in.
type PartFlow struct {
	Part string
	Flow
}

// FlowStep is one step of a Flow.
type FlowStep struct {
	ID, Name string
	Who      string // who or what does it
	Kind     string // "step", "state" that something can be in, or "decision"
}

// Move leads from one step to another.
type Move struct {
	From, To string
	When     string // the condition, or ""
}

// Functions tells for each part of the newest map, by its id, how far its functions
// are; "" is what belongs to no part. They come from the project's own list,
// docs/features.yaml, and from what ReadPartWith found. When the files of a part changed
// after that, the state is "unknown".
func (p *Project) Functions() (map[string][]Function, error) {
	m, err := p.Map()
	if err != nil {
		return nil, err
	}
	parts, owner := map[string]bool{}, map[string]string{}
	for _, x := range m.Parts {
		parts[x.ID] = true
		for _, f := range x.Files {
			owner[f] = x.ID
		}
	}
	out := map[string][]Function{}
	named := map[string]bool{}
	if _, err := os.Lstat(filepath.Join(p.folder, filepath.FromSlash(functions.File))); err == nil {
		data, err := files.Read(p.folder, functions.File)
		if err != nil {
			return nil, err
		}
		list, err := functions.Read(data, parts, owner)
		if err != nil {
			return nil, err
		}
		for part, all := range list {
			for _, f := range all {
				out[part] = append(out[part], Function{ID: f.ID, Title: f.Name, Status: f.State})
				named[part+" "+strings.ToLower(f.Name)] = true
			}
		}
	}
	for _, x := range m.Parts {
		in, found, err := p.insideOf(m, x.ID)
		if err != nil {
			return nil, err
		}
		for _, f := range in.Functions {
			if found && !named[x.ID+" "+strings.ToLower(f.Title)] {
				if in.Old {
					f.Status = functions.Unknown
				}
				out[x.ID] = append(out[x.ID], f)
			}
		}
	}
	return out, nil
}

// Inside returns what ReadPartWith found last in a part. found is false when nobody
// asked for it yet.
func (p *Project) Inside(part string) (in Inside, found bool, err error) {
	m, err := p.Map()
	if err != nil {
		return Inside{}, false, err
	}
	return p.insideOf(m, part)
}

// Logic returns the flows of all parts that ReadPartWith has read, in the order of the
// newest map's parts. Those of a part that has changed since are left out.
func (p *Project) Logic() ([]PartFlow, error) {
	m, err := p.Map()
	if err != nil {
		return nil, err
	}
	var out []PartFlow
	for _, x := range m.Parts {
		in, _, err := p.insideOf(m, x.ID)
		if err != nil {
			return nil, err
		}
		for _, f := range in.Flows {
			if !in.Old {
				out = append(out, PartFlow{Part: x.ID, Flow: f})
			}
		}
	}
	return out, nil
}

func (p *Project) insideOf(m Map, part string) (Inside, bool, error) {
	if !slices.ContainsFunc(m.Parts, func(x Part) bool { return x.ID == part }) {
		return Inside{}, false, errors.New("this part is not on the map")
	}
	a, found, err := p.looked.Of(part)
	if err != nil || !found {
		return Inside{}, false, err
	}
	out := Inside{Made: a.Made, Old: a.State != p.partState(filesOf(m, part))}
	for i, f := range a.Functions {
		out.Functions = append(out.Functions, Function{ID: fmt.Sprintf("%s-%d", part, i+1), Title: f.Name, Status: functions.State(f.Status)})
	}
	for _, f := range a.Flows {
		flow := Flow{Name: f.Name}
		for _, s := range f.Steps {
			flow.Steps = append(flow.Steps, FlowStep{ID: s.ID, Name: s.Name, Who: s.Who, Kind: s.Kind})
		}
		for _, x := range f.Moves {
			flow.Moves = append(flow.Moves, Move(x))
		}
		out.Flows = append(out.Flows, flow)
	}
	return out, true, nil
}

// filesOf lists the files of a part and of the parts in it, sorted.
func filesOf(m Map, part string) []string {
	parent := map[string]string{}
	for _, x := range m.Parts {
		parent[x.ID] = x.Parent
	}
	var out []string
	for _, x := range m.Parts {
		for id := x.ID; id != ""; id = parent[id] {
			if id == part {
				out = append(out, x.Files...)
				break
			}
		}
	}
	slices.Sort(out)
	return out
}

// partState changes when one of these files is written or goes.
func (p *Project) partState(list []string) string {
	var now []files.File
	for _, f := range list {
		if info, err := os.Lstat(filepath.Join(p.folder, filepath.FromSlash(f))); err == nil {
			now = append(now, files.File{Path: f, Size: info.Size(), Stamp: info.ModTime().UnixNano()})
		}
	}
	return stateOf(now)
}

// ReadPartWith asks an engine what happens in a part of the newest map: its functions
// with their state, and its steps. Inside and Functions have the answer after
// KindFinished. Questions in the stream wait for Answer, as with CreateWith. It does
// not run while a map is drawn. who is the engine and the model that the user chose for
// it; an empty one stands for that of Needs.Who.
func (p *Project) ReadPartWith(ctx context.Context, part string, who Worker) <-chan Event {
	return p.stream(ctx, func(tell func(Event)) (Finished, string, error) {
		done, err := p.readPart(ctx, part, who, tell)
		return done, "", err
	})
}

func (p *Project) readPart(ctx context.Context, part string, who Worker, tell func(Event)) (Finished, error) {
	who, ask := p.worker(who)
	if ask == nil {
		return Finished{}, errors.New("no engine is connected, so the part cannot be read")
	}
	m, err := p.Map()
	if err != nil {
		return Finished{}, err
	}
	i := slices.IndexFunc(m.Parts, func(x Part) bool { return x.ID == part })
	if i < 0 {
		return Finished{}, errors.New("this part is not on the map")
	}
	begun := time.Now()
	x := m.Parts[i]
	list := filesOf(m, part)
	state := p.partState(list) // before the engine reads
	say, pass := lines(tell)
	say(fmt.Sprintf("%s reads the %d files of %s.", named(who), len(list), x.Name))
	var facts Finished
	a, err := inside.Read(ctx, inside.Part{ID: x.ID, Name: x.Name, Does: x.Does, Files: list}, func(ctx context.Context, text string) (string, error) {
		return p.reply(ctx, ask, text, &facts, pass)
	})
	if err != nil {
		return Finished{}, err
	}
	a.State = state
	if err := p.looked.Keep(a); err != nil {
		return Finished{}, err
	}
	facts.Took = time.Since(begun)
	return facts, nil
}
