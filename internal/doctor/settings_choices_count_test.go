package doctor

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/project"
)

// The normal report counts Marshal's noted choices and only --verbose lists them.
func TestSettingsRowCountsItsChoices(t *testing.T) {
	for _, n := range []int{0, 30} {
		var choices []string
		for i := range n {
			choices = append(choices, fmt.Sprintf("synthetic-setting-%02d · Marshal would choose x", i))
		}
		row := settingsResult(app.SettingsReport{Choices: choices, Outside: []string{"display-theme"}}, nil)
		report := Report{Verdict: Pass}
		reportAdder(&report)(row)
		short := report.FormattedText()
		report.Verbose = true
		long := report.FormattedText()
		if !strings.Contains(short, "display-theme") || !strings.Contains(long, "display-theme") {
			t.Errorf("%d choices: the outside change is missing\n%s\n%s", n, short, long)
		}
		if n == 0 {
			if !strings.Contains(short, "no choices of its own yet") || strings.Contains(short, "--verbose") {
				t.Errorf("no choices:\n%s", short)
			}
			continue
		}
		if !strings.Contains(short, "written down: 30; run with --verbose") || strings.Contains(short, "synthetic-setting-") {
			t.Errorf("short report:\n%s", short)
		}
		for _, choice := range choices {
			if !strings.Contains(long, choice) || !strings.Contains(row.Detail, choice) {
				t.Errorf("%q is missing in the full report", choice)
			}
		}
	}
}

// Files of Marshal that cannot be used are explained by their own cause.
func TestUnusableProjectFilesNameTheCause(t *testing.T) {
	err := fmt.Errorf("%w: %w", project.ErrStatePreparation, errors.New("synthetic folder is writable by everyone"))
	if got := repositoryProblem(t.TempDir(), err); got != "Marshal's files in this project cannot be used: synthetic folder is writable by everyone." {
		t.Errorf("doctor says %q", got)
	}
}
