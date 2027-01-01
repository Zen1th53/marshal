package web

import (
	"github.com/Zen1th53/marshal/internal/web/motion"
	"github.com/Zen1th53/marshal/internal/web/sections"
	"github.com/Zen1th53/marshal/internal/web/shell"
	"github.com/Zen1th53/marshal/internal/web/trust"
)

// AskTrust serves the question alone. There are no project pages or workers
// behind this window. Only the first answer from an authenticated page counts.
func (h *Head) AskTrust(port int, folder, previous string, browsers Browsers, answers chan<- bool) (*Window, error) {
	w := &Window{}
	question := trust.Question{Folder: folder, Answers: answers}
	server, err := shell.Start(port, shell.Site{
		TrustOnly: true, PreviousSession: previous, Door: shell.Door(browsers),
		Files: append(new(sections.Pages).Files(), motion.Files()),
		Frame: func(func(string, string) string) map[string]any {
			return question.Frame(w.restarting.Load())
		},
		Do: question.Answer,
	})
	if err != nil {
		return nil, err
	}
	w.server = server
	return w, nil
}
