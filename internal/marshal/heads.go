package marshal

import (
	"context"
	"io/fs"

	"github.com/Zen1th53/marshal/internal/architecture"
	"github.com/Zen1th53/marshal/internal/conversation"
	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/install"
	"github.com/Zen1th53/marshal/internal/memory"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/settings"
	"github.com/Zen1th53/marshal/internal/terminal"
	"github.com/Zen1th53/marshal/internal/web"
	"github.com/Zen1th53/marshal/internal/work"
)

// head is what the root keeps of a branch's node files. Every branch describes
// itself with its own type; describe converts each of them into this one.
type head struct {
	address string
	nodes   fs.FS
}

// engineBranch is what the root uses of the engines branch. A test puts its own
// engine here; everything else stays real.
type engineBranch interface {
	Describe() engines.Info
	Connect(engines.Needs)
	Engines() []engines.Engine
	ModelsOf(ctx context.Context, engine, account string) (engines.Models, *engines.Failure)
	Known(engine, account string) engines.Models
	Accounts() []engines.Account
	EarlierAccount(name string) (id string)
	ChangesFreely(engine, mode string) bool
	Check(ctx context.Context, engine, account string, say func(line string)) (engines.Account, *engines.Failure)
	SignIn(ctx context.Context, engine, account string) (engines.Account, *engines.Failure)
	OpenTelling(ctx context.Context, o engines.Order, say func(line string)) (engines.Session, *engines.Failure)
	Alive(s engines.Session) bool
	Notes(s engines.Session) []string
	Chosen(s engines.Session) (model, effort string)
	Modes(s engines.Session) engines.Modes
	SetMode(ctx context.Context, s engines.Session, mode string) (engines.Modes, *engines.Failure)
	SetModel(ctx context.Context, s engines.Session, model, effort string) (engines.Modes, *engines.Failure)
	Send(ctx context.Context, s engines.Session, m engines.Message) <-chan engines.Event
	Add(ctx context.Context, s engines.Session, m engines.Message) *engines.Failure
	Answer(s engines.Session, question, choice string) *engines.Failure
	Talks(ctx context.Context, engine, account, folder string) ([]engines.Talk, bool, *engines.Failure)
	EngineID(s engines.Session) string
	Functions(s engines.Session) []engines.Function
	Cancel(s engines.Session)
	Close(s engines.Session) *engines.Failure
	Limits(ctx context.Context) []engines.Limit
	WithRoom(engine, account string) []engines.Account
	RoomFor(engine, account, model string) bool
	Skills(folder string) []engines.Skill
	EndLeftovers() int
	Stop()
}

// heads holds the one head of every branch for the life of the program. It is
// the only place that knows them all.
type heads struct {
	conversation *conversation.Head
	work         *work.Head
	architecture *architecture.Head
	memory       *memory.Head
	engines      engineBranch
	project      *project.Head
	web          *web.Head
	terminal     *terminal.Head
	settings     *settings.Head
	install      *install.Head
}

func newHeads() *heads {
	return &heads{
		conversation: conversation.New(),
		work:         work.New(),
		architecture: architecture.New(),
		memory:       memory.New(),
		engines:      engines.New(),
		project:      project.New(),
		web:          web.New(),
		terminal:     terminal.New(),
		settings:     settings.New(),
		install:      install.New(),
	}
}

func (h *heads) describe() []head {
	conversationInfo := h.conversation.Describe()
	workInfo := h.work.Describe()
	architectureInfo := h.architecture.Describe()
	memoryInfo := h.memory.Describe()
	enginesInfo := h.engines.Describe()
	projectInfo := h.project.Describe()
	webInfo := h.web.Describe()
	terminalInfo := h.terminal.Describe()
	settingsInfo := h.settings.Describe()
	installInfo := h.install.Describe()

	return []head{
		{address: conversationInfo.Address, nodes: conversationInfo.Nodes},
		{address: workInfo.Address, nodes: workInfo.Nodes},
		{address: architectureInfo.Address, nodes: architectureInfo.Nodes},
		{address: memoryInfo.Address, nodes: memoryInfo.Nodes},
		{address: enginesInfo.Address, nodes: enginesInfo.Nodes},
		{address: projectInfo.Address, nodes: projectInfo.Nodes},
		{address: webInfo.Address, nodes: webInfo.Nodes},
		{address: terminalInfo.Address, nodes: terminalInfo.Nodes},
		{address: settingsInfo.Address, nodes: settingsInfo.Nodes},
		{address: installInfo.Address, nodes: installInfo.Nodes},
	}
}
