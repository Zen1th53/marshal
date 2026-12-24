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

// toolServers are the tools of Marshal itself that the Marshal's engine gets for
// one conversation. Each is this same program, started by the engine; see serveTools.
func (r *root) toolServers(conversation string) []engines.ToolServer {
	var all []engines.ToolServer
	if start, err := r.memory.ToolsStart(r.opened.Folder, conversation); err == nil {
		all = append(all, engines.ToolServer{Name: start.Name, Command: start.Command, Args: start.Args,
			Env: []string{stateVariable + "=" + r.place}}) // an engine does not pass its own environment on
	}
	if program, err := os.Executable(); err == nil && r.mapped != nil {
		all = append(all, engines.ToolServer(r.mapped.Tools(program)))
	}
	return all
}

// workTools are the same for a session of the work branch. Its folder is mostly a copy
// of the project, and the lookup tools read the copy.
func (r *root) workTools(folder string) []engines.ToolServer {
	all := r.toolServers("")
	if folder == r.opened.Folder || r.mapped == nil {
		return all
	}
	program, err := os.Executable()
	if err != nil {
		return all
	}
	all = all[:len(all)-1] // the lookup tools of the project's own folder
	if start, err := r.mapped.ToolsIn(program, folder); err == nil {
		all = append(all, engines.ToolServer(start))
	}
	return all
}

// toolTitle is what a step reads for the use of one of Marshal's own tools; "" leaves the
// engine's own words.
func toolTitle(server, tool string, arguments []byte) string {
	switch server {
	case "marshal-memory": // the Name of memory.ToolsStart
		return memory.ToolTitle(tool, arguments)
	case "marshal-lookup": // the Name of architecture's Tools
		return architecture.ToolTitle(tool, arguments)
	}
	return ""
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
	m.Connect(storeOfMemory(opened))
	return true, m.ServeTools(ctx, conversation, in, out)
}
