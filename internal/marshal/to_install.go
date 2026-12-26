package marshal

import (
	"context"
	"path/filepath"
	"strings"

	"github.com/Zen1th53/marshal/internal/install"
	"github.com/Zen1th53/marshal/internal/project"
)

// needsOfInstall is what the install branch needs, answered by the engines, the
// project and the settings branch.
func (r *root) needsOfInstall() install.Needs {
	needs := install.Needs{
		Folder: filepath.Join(r.place, "reports"),
		Engines: func(context.Context) []install.Engine {
			return convert(r.engines.Engines(), r.toInstallEngine)
		},
		LookAtEngine: func(ctx context.Context, id string) (install.Engine, error) {
			e, err := r.checkEngine(ctx, id)
			return r.toInstallEngine(e), err
		},
		GitIdentity: func(ctx context.Context) (name, email string) {
			who := r.work.Identity(ctx)
			return who.Name, who.Email
		},
		LookForUpdates: func() bool {
			select { // else the first look comes before the "no" of an earlier Marshal is taken over
			case <-r.before.over:
			case <-r.life.Done(): // closing waits for the windows, and not for an engine's models
				return false
			}
			now, _ := r.settings.Values()
			return now.Updates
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
	if number := r.install.Version().Number; number != "dev" && !strings.Contains(number, "-") { // a trial build, such as 1.1.0-tree, sends nothing
		needs.ReportAddress = "https://marshal.blackhat.uz"
	}
	return needs
}

// checks are the checks of the first use, with one line for each engine in the
// place of the one check for engines.
func (r *root) checks(ctx context.Context) []install.Check {
	var all []install.Check
	for _, c := range r.install.FirstUse(ctx, r.opened.Folder) {
		if len(c.Ways) > 0 {
			all = append(all, c.Ways...)
		} else {
			all = append(all, c)
		}
	}
	return all
}
