package engines

import (
	"context"
	"os"

	"github.com/Zen1th53/marshal/internal/engines/adapters"
	"github.com/Zen1th53/marshal/internal/engines/played"
	"github.com/Zen1th53/marshal/internal/engines/session"
)

// The played engine is for trials of the whole program without any provider. It is there
// only while the environment variable names its script; otherwise nothing knows it. The
// script is read at each opening, so a change in it counts from the next session on.
const (
	playedEngine   = "played"
	playedVariable = "MARSHAL_PLAYED_ENGINE"
	builtIn        = "built-in" // as adapters.Status has it
)

// installed are the engines that Marshal knows, as the disk has them.
func (h *Head) installed() []adapters.Status {
	all := h.keeper().List()
	if os.Getenv(playedVariable) != "" {
		all = append(all, adapters.Status{Engine: playedEngine, Title: "Played", Found: true, Version: builtIn, Tested: builtIn})
	}
	return all
}

// reachOf is how an engine is found and started. The played one runs in this process, and
// only the tool servers that it uses are programs.
func (h *Head) reachOf(engine string) reach {
	script := os.Getenv(playedVariable)
	if engine != playedEngine || script == "" {
		return h.reach
	}
	h.mu.Lock()
	if h.stage == nil {
		h.stage = &played.Stage{Faster: h.reach.faster, Start: func(program string, args []string, folder string, env []string) (played.Process, error) {
			p, err := h.reach.start(program, args, folder, env)
			if err != nil {
				return nil, err
			}
			return p, nil
		}}
	}
	stage := h.stage
	h.mu.Unlock()
	var play *played.Play
	return reach{
		prepare: func(context.Context, string, string, func(string)) (_ *adapters.Launch, err error) {
			if play, err = stage.Read(script); err != nil {
				return nil, &adapters.Problem{Text: err.Error()}
			}
			return &adapters.Launch{Version: builtIn, Program: playedEngine, Release: func() {}}, nil
		},
		start: func(_ string, _ []string, folder string, env []string) (session.Process, error) {
			return stage.Begin(play, folder, env), nil
		},
	}
}
