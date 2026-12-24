package marshal

import (
	"context"
	"path/filepath"

	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/install"
	"github.com/Zen1th53/marshal/internal/project"
)

// needsOfInstall is what the install branch needs, answered by the engines, the
// project and the settings branch.
func (r *root) needsOfInstall() install.Needs {
	needs := install.Needs{
		Folder: filepath.Join(r.place, "reports"),
		Engines: func(context.Context) []install.Engine {
			return convert(r.engines.Engines(), func(e engines.Engine) install.Engine {
				return install.Engine{Name: e.Title, Usable: e.Found && e.SignIn != engines.SignedOut}
			})
		},
		LastLines: func() []string {
			lines, _ := r.opened.LastLines(50)
			return convert(lines, func(l project.Line) string { return l.Text })
		},
		CrashChoice: func() (string, error) {
			now, err := r.settings.Values()
			return now.CrashReports, err
		},
		KeepCrashChoice: func(choice string) error {
			return r.settings.Set(context.Background(), "crash-reports", choice)
		},
	}
	if r.install.Version().Number != "dev" { // a trial build sends nothing
		needs.ReportAddress = "https://marshal.blackhat.uz"
	}
	return needs
}
