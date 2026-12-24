package marshal

import (
	"context"
	"io"
	"os"

	"github.com/Zen1th53/marshal/internal/architecture"
	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/memory"
	"github.com/Zen1th53/marshal/internal/project"
)

// stateVariable names the folder where everything is kept.
const stateVariable = "MARSHAL_STATE_DIR"

// toolServers are the tools of Marshal itself that the Marshal's engine gets.
// Each is this same program, started by the engine; see serveTools.
func (r *root) toolServers() []engines.ToolServer {
	var all []engines.ToolServer
	// Which conversation it is for is not known here, so memory is not told.
	if start, err := r.memory.ToolsStart(r.opened.Folder, ""); err == nil {
		all = append(all, engines.ToolServer{Name: start.Name, Command: start.Command, Args: start.Args,
			Env: []string{stateVariable + "=" + r.place}}) // an engine does not pass its own environment on
	}
	if program, err := os.Executable(); err == nil && r.mapped != nil {
		all = append(all, engines.ToolServer(r.mapped.Tools(program)))
	}
	return all
}

// serveTools runs the tool server that args ask for until in ends. asked is
// false when they ask for something else.
func serveTools(args []string, in io.Reader, out io.Writer) (asked bool, err error) {
	ctx := context.Background()
	if asked, err := architecture.New().ServeTools(ctx, args, in, out); asked {
		return true, err
	}
	folder, conversation, asked := memory.ToolsStarted(args)
	if !asked {
		return false, nil
	}
	p := project.New()
	if state := os.Getenv(stateVariable); state != "" {
		p.KeepIn(state)
	}
	opened, err := p.Open(folder)
	if err != nil {
		return true, err
	}
	m := memory.New()
	m.Connect(needsOfMemory(opened))
	return true, m.ServeTools(ctx, conversation, in, out)
}
