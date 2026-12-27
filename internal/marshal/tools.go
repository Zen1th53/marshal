package marshal

import (
	"context"
	"io"
	"os"

	"github.com/Zen1th53/marshal/internal/architecture"
	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/memory"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/work"
)

// stateVariable names the folder where everything is kept.
const stateVariable = "MARSHAL_STATE_DIR"

// toolServers are the tools of Marshal itself that the Marshal's engine gets for
// one conversation. Each is this same program, started by the engine; see serveTools.
func (r *root) toolServers(conversation string) []engines.ToolServer {
	var all []engines.ToolServer
	if start, err := r.memory.ToolsStart(r.opened.Folder, conversation); err == nil {
		all = append(all, r.memoryServer(start))
	}
	if program, err := os.Executable(); err == nil && r.mapped != nil {
		all = append(all, engines.ToolServer(r.mapped.Tools(program)))
	}
	return all
}

// chatTools are the toolServers of a conversation, and the one with which its engine
// orders work when the user says so. Only conversations get that one.
func (r *root) chatTools(conversation string) []engines.ToolServer {
	all := r.toolServers(conversation)
	program, err := os.Executable()
	if err != nil {
		return all
	}
	if state, err := r.treeCanBePlanned(); err == nil && state {
		all = append(all, engines.ToolServer{Name: planServer, Command: program, Args: []string{planWord, r.opened.Folder, conversation}, Env: []string{stateVariable + "=" + r.place}})
	}
	start, err := r.work.ToolsFor(program, conversation)
	if err != nil {
		r.note("work", err.Error())
		return all
	}
	return append(all, engines.ToolServer{Name: start.Name, Command: start.Command, Args: start.Args})
}

// lookupTools are the toolServers of the second of two models in a conversation. It only
// advises, and an engine never asks about the tools it is given, so it gets none that
// orders work or keeps something.
func (r *root) lookupTools() []engines.ToolServer {
	var all []engines.ToolServer
	if start, err := r.memory.ToolsStartReading(r.opened.Folder); err == nil {
		all = append(all, r.memoryServer(start))
	}
	if program, err := os.Executable(); err == nil && r.mapped != nil {
		all = append(all, engines.ToolServer(r.mapped.Tools(program)))
	}
	return all
}

// memoryServer is a start of the memory tools with the place where everything is kept: an
// engine does not pass its own environment on.
func (r *root) memoryServer(start memory.Start) engines.ToolServer {
	return engines.ToolServer{Name: start.Name, Command: start.Command, Args: start.Args, Env: []string{stateVariable + "=" + r.place}}
}

// workTools are the toolServers for a session of the work branch. Its folder is mostly a copy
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
func (h *heads) toolTitle(server, tool string, arguments []byte) string {
	switch server {
	case "marshal-memory": // the Name of memory.ToolsStart
		return memory.ToolTitle(tool, arguments)
	case "marshal-lookup": // the Name of architecture's Tools
		return architecture.ToolTitle(tool, arguments)
	case "marshal-work": // the Name of work's Tools
		return h.work.ToolTitle(tool)
	case planServer:
		return "Ask for the plan of a first tree"
	}
	return ""
}

// stepTitle is toolTitle for a conversation, whose steps also say which engine, model and
// permission mode a worker gets. It is asked while the session is locked, so nothing on
// its way may call the engines.
func (r *root) stepTitle(conversation string) func(server, tool string, arguments []byte) string {
	return func(server, tool string, arguments []byte) string {
		if server == "marshal-work" {
			r.branches.mu.Lock()
			r.branches.orderer = conversation
			r.branches.mu.Unlock()
			return r.work.StepTitle(conversation, tool, arguments)
		}
		return r.toolTitle(server, tool, arguments)
	}
}

// serveTools runs the tool server that args ask for until in ends. asked is
// false when they ask for something else.
func serveTools(args []string, in io.Reader, out io.Writer) (asked bool, err error) {
	ctx := context.Background()
	if asked, err := architecture.New().ServeTools(ctx, args, in, out); asked {
		return true, err
	}
	if asked, err := work.New().ServeTools(args, in, out); asked {
		return true, err
	}
	folder, conversation, asked := memory.ToolsStarted(args)
	plans := len(args) == 3 && args[0] == planWord
	if plans {
		folder, conversation = args[1], args[2]
	} else if !asked {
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
	if plans {
		return true, servePlan(opened, conversation, in, out)
	}
	m := memory.New()
	m.Connect(storeOfMemory(opened))
	return true, m.ServeTools(ctx, conversation, in, out)
}
