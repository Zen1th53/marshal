package marshal

import (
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

// head is what the root keeps of a branch. Every branch describes itself with
// its own type; heads converts each of them into this one.
type head struct {
	address string
	nodes   fs.FS
}

// heads joins the branches. It is the only place that knows them all.
func heads() []head {
	conversationInfo := conversation.New().Describe()
	workInfo := work.New().Describe()
	architectureInfo := architecture.New().Describe()
	memoryInfo := memory.New().Describe()
	enginesInfo := engines.New().Describe()
	projectInfo := project.New().Describe()
	webInfo := web.New().Describe()
	terminalInfo := terminal.New().Describe()
	settingsInfo := settings.New().Describe()
	installInfo := install.New().Describe()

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
