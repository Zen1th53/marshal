package tui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/bugreport"
	"github.com/Zen1th53/marshal/internal/tmux"
)

// reportTUI is a workspace whose /report saves into a temp folder, with no
// tmux, no cloud, a fake browser and a fake clipboard.
type reportTUI struct {
	w       *Workspace
	dir     string
	opened  []string
	copied  []string
	project string
}

func newReportTUI(t *testing.T, goos string) *reportTUI {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("MARSHAL_CLOUD_ENDPOINT", "off")
	t.Setenv("HTTPS_PROXY", "://invalid")
	tmux.SetBinaryMissing(true)
	t.Cleanup(tmux.ResetBinaryPath)
	r := &reportTUI{dir: t.TempDir(), project: t.TempDir()}
	prevDir, prevOpen, prevClip, prevOS := reportStateDir, reportBrowserOpen, reportClipboard, v2GOOS
	t.Cleanup(func() {
		reportStateDir, reportBrowserOpen, reportClipboard, v2GOOS = prevDir, prevOpen, prevClip, prevOS
	})
	reportStateDir = func() (string, error) { return r.dir, nil }
	reportBrowserOpen = func(_ context.Context, url string) error { r.opened = append(r.opened, url); return nil }
	reportClipboard = func(_ *Workspace, text string) (bool, error) { r.copied = append(r.copied, text); return true, nil }
	v2GOOS = goos
	r.w = quitTestWorkspace(t)
	r.w.workDir = r.project
	return r
}

func (r *reportTUI) run(t *testing.T, line string) string {
	t.Helper()
	out, err := r.w.cmd.Handle(context.Background(), line)
	if err != nil {
		t.Fatalf("%s: %v", line, err)
	}
	return out
}

func savedReport(t *testing.T, dir string) string {
	t.Helper()
	matches, _ := filepath.Glob(filepath.Join(dir, "reports", "marshal-report-MR-*.md"))
	if len(matches) != 1 {
		t.Fatalf("saved reports: %v", matches)
	}
	return matches[0]
}

func TestReportCommandBuildsSavesAndPreviewsExactBytes(t *testing.T) {
	needsPublicSharing(t)
	r := newReportTUI(t, "darwin")
	out := r.run(t, "/report --terminal")
	path := savedReport(t, r.dir)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, string(data)) {
		t.Fatal("/report does not show the saved file's exact bytes")
	}
	if strings.Contains(out, r.project) {
		t.Fatal("the preview holds the project folder")
	}
	for _, want := range []string{"----- begin " + filepath.Base(path), "/report g open a prefilled GitHub issue", "/report c copy the report", "/report f keep the file", "/report e"} {
		if !strings.Contains(out, want) {
			t.Fatalf("preview lacks %q", want)
		}
	}
	if len(r.opened) != 0 || len(r.copied) != 0 {
		t.Fatal("building the report shared something")
	}
}

func TestReportStepsNeedAReport(t *testing.T) {
	r := newReportTUI(t, "darwin")
	for _, step := range []string{"/report g", "/report c", "/report f", "/report e"} {
		if out := r.run(t, step); !strings.Contains(out, "run /report first") {
			t.Fatalf("%s before /report: %q", step, out)
		}
	}
	if out := r.run(t, "/report --bogus"); !strings.Contains(out, "Usage: /report") {
		t.Fatalf("unknown flag: %q", out)
	}
	if out := r.run(t, "/report --terminal --id nope"); !strings.Contains(out, "is not a report id") {
		t.Fatalf("bad id: %q", out)
	}
}

func TestReportIssueAsksThenOpensTheLink(t *testing.T) {
	needsPublicSharing(t)
	r := newReportTUI(t, "darwin")
	r.run(t, "/report --terminal")
	path := savedReport(t, r.dir)

	out := r.run(t, "/report g")
	if !strings.Contains(out, "sends these fields to github.com") || !strings.Contains(out, "/report g confirm") {
		t.Fatalf("disclosure: %q", out)
	}
	if len(r.opened) != 0 {
		t.Fatal("the browser opened before the confirm")
	}
	// A confirm typed after another command is not a confirm.
	r.run(t, "/help")
	if out := r.run(t, "/report g confirm"); !strings.Contains(out, "/report g confirm") || len(r.opened) != 0 {
		t.Fatalf("stale confirm opened the browser: %q", out)
	}
	out = r.run(t, "/report g confirm")
	if len(r.opened) != 1 {
		t.Fatalf("opened %v", r.opened)
	}
	link := r.opened[0]
	if !strings.HasPrefix(link, "https://github.com/") || !strings.Contains(out, link) || !strings.Contains(out, path) {
		t.Fatalf("link %q, answer %q", link, out)
	}
	if strings.Contains(link, r.project) || strings.Contains(link, "What happened") {
		t.Fatalf("the link carries report text: %q", link)
	}
}

func TestReportIssueWithoutDisplayShowsTheLink(t *testing.T) {
	needsPublicSharing(t)
	r := newReportTUI(t, "linux")
	t.Setenv("DISPLAY", "")
	t.Setenv("WAYLAND_DISPLAY", "")
	r.run(t, "/report --terminal")
	r.run(t, "/report g")
	out := r.run(t, "/report g confirm")
	if len(r.opened) != 0 || !strings.Contains(out, "No display here") || !strings.Contains(out, "https://github.com/") {
		t.Fatalf("headless: opened %v, %q", r.opened, out)
	}
}

func TestReportCopyAsksThenCopiesTheEditedFile(t *testing.T) {
	needsPublicSharing(t)
	r := newReportTUI(t, "darwin")
	r.run(t, "/report --terminal")
	path := savedReport(t, r.dir)
	data, _ := os.ReadFile(path)
	edited := strings.Replace(string(data), "<!-- Write what you were doing", "The Board froze after I pressed w.\n<!-- Write what you were doing", 1)
	if err := os.WriteFile(path, []byte(edited), 0o600); err != nil {
		t.Fatal(err)
	}
	out := r.run(t, "/report c")
	if !strings.Contains(out, "Clipboard history") || !strings.Contains(out, edited) || len(r.copied) != 0 {
		t.Fatalf("copy warning: %q, copied %d", out, len(r.copied))
	}
	out = r.run(t, "/report c confirm")
	if len(r.copied) != 1 || r.copied[0] != edited {
		t.Fatalf("copied %d texts; the edit is not what was copied", len(r.copied))
	}
	if !strings.Contains(out, "Copied") {
		t.Fatalf("answer %q", out)
	}
}

func TestReportEditIsScrubbedAgain(t *testing.T) {
	needsPublicSharing(t)
	r := newReportTUI(t, "darwin")
	r.run(t, "/report --terminal")
	path := savedReport(t, r.dir)
	data, _ := os.ReadFile(path)
	const token = "ghp_abcdefghijklmnopqrstuvwxyz0123456789"
	edited := strings.Replace(string(data), "<!-- Write what you were doing", "my token "+token+"\n<!-- Write what you were doing", 1)
	if err := os.WriteFile(path, []byte(edited), 0o600); err != nil {
		t.Fatal(err)
	}
	out := r.run(t, "/report e")
	onDisk, _ := os.ReadFile(path)
	if strings.Contains(string(onDisk), token) || strings.Contains(out, token) {
		t.Fatal("the pasted token survived /report e")
	}
	if !strings.Contains(out, "changed the file") || !strings.Contains(out, string(onDisk)) {
		t.Fatalf("/report e answer: %q", out)
	}
}

func TestReportSecurityNeverOffersAnIssue(t *testing.T) {
	needsPublicSharing(t)
	r := newReportTUI(t, "darwin")
	out := r.run(t, "/report --terminal --security")
	if strings.Contains(out, "/report g") || !strings.Contains(out, "do not open a public issue") {
		t.Fatalf("security preview: %q", out)
	}
	out = r.run(t, "/report g")
	r.run(t, "/report g confirm")
	if !strings.Contains(out, "never opened as a public issue") || len(r.opened) != 0 {
		t.Fatalf("security issue: %q, opened %v", out, r.opened)
	}
}

func TestReportKeepFileEndsTheReport(t *testing.T) {
	r := newReportTUI(t, "darwin")
	r.run(t, "/report --terminal")
	path := savedReport(t, r.dir)
	out := r.run(t, "/report f")
	if !strings.Contains(out, path) || !strings.Contains(out, "Marshal sent nothing") {
		t.Fatalf("keep: %q", out)
	}
	if out := r.run(t, "/report g"); !strings.Contains(out, "run /report first") {
		t.Fatalf("after keep: %q", out)
	}
}

func TestReportIncludesTheStoredFailure(t *testing.T) {
	r := newReportTUI(t, "darwin")
	ring := &bugreport.Ring{Dir: r.dir}
	rec, err := ring.Record(bugreport.Failure{Kind: "tui_exit", ErrorClass: "exit_2", Command: "tui", ExitCode: 2, Source: "tui_child"})
	if err != nil {
		t.Fatal(err)
	}
	r.run(t, "/report --terminal")
	data, _ := os.ReadFile(savedReport(t, r.dir))
	if !strings.Contains(string(data), rec.ID) || !strings.Contains(string(data), "exit_2") {
		t.Fatal("the stored failure is not in the report")
	}
	if out := r.run(t, "/report --terminal --id MR-AAAAAAAA"); !strings.Contains(out, "MR-") {
		t.Fatalf("/report --id with an unknown id: %q", out)
	}
}

func TestReportCommandIsRegisteredAndCompleted(t *testing.T) {
	c, ok := GlobalRegistry.Get("report.problem")
	if !ok || c.TUISurface != "/report" || c.CLISurface != "marshal report" {
		t.Fatalf("registry: %+v %v", c, ok)
	}
	h := NewCommandHandler(nil)
	if !strings.Contains(h.helpText(), "/report") {
		t.Fatal("/help all does not list /report")
	}
}

// needsPublicSharing skips a test of the sharing steps in a build that
// shares reports only through an administrator.
func needsPublicSharing(t *testing.T) {
	t.Helper()
	if !bugreport.PublicSharing {
		t.Skip("this edition does not share reports publicly")
	}
}

func TestReportWithoutPublicSharingOnlySavesTheFile(t *testing.T) {
	if bugreport.PublicSharing {
		t.Skip("this edition shares reports publicly")
	}
	r := newReportTUI(t, "darwin")
	out := r.run(t, "/report --terminal")
	path := savedReport(t, r.dir)
	if !strings.Contains(out, "Give this file to your administrator") || !strings.Contains(out, path) || strings.Contains(out, "/report g") {
		t.Fatalf("governed /report: %q", out)
	}
	for _, step := range []string{"/report g", "/report g confirm", "/report c", "/report c confirm"} {
		if out := r.run(t, step); !strings.Contains(out, "administrator") {
			t.Fatalf("%s: %q", step, out)
		}
	}
	if len(r.opened) != 0 || len(r.copied) != 0 {
		t.Fatalf("governed build shared: opened %v copied %d", r.opened, len(r.copied))
	}
}

func TestWebReportSourceBuildsInMemory(t *testing.T) {
	r := newReportTUI(t, "darwin")
	view, err := r.w.webReportSource()(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !bugreport.ValidReportID(view.ID) || view.FileName != "marshal-report-"+view.ID+".md" {
		t.Fatalf("id %q file %q", view.ID, view.FileName)
	}
	parsed, err := bugreport.ParseReport([]byte(view.Text))
	if err != nil || parsed.ID != view.ID {
		t.Fatalf("the text is not the rendered report: %v", err)
	}
	if view.Public != bugreport.PublicSharing || len(view.Summary) == 0 || view.Summary[0].Value != view.ID {
		t.Fatalf("view %+v", view)
	}
	if strings.Contains(view.Text, r.project) {
		t.Fatal("the report holds the project folder")
	}
	if matches, _ := filepath.Glob(filepath.Join(r.dir, "reports", "*")); len(matches) != 0 {
		t.Fatalf("the Web Board build saved %v", matches)
	}
}

// TestReportAnswerShowsPathAndStepsAtBothEnds renders the answer as the
// Board's overlay does (from its top) and checks the classic screen's view
// (its end): both show the file's path and the next steps without scrolling.
func TestReportAnswerShowsPathAndStepsAtBothEnds(t *testing.T) {
	needsPublicSharing(t)
	r := newReportTUI(t, "darwin")
	out := r.run(t, "/report --terminal")
	path := savedReport(t, r.dir)

	v := boardVisual{theme: NewTheme(ThemeNoColor, true, false)}
	page, more := v.answerOverlay(out, false, 400, 12, 0)
	if more == 0 {
		t.Fatal("the report fits one page; the test needs a long answer")
	}
	top := strings.Join(page, "\n")
	if !strings.Contains(top, path) || !strings.Contains(top, "/report g issue") {
		t.Fatalf("the overlay's first page lacks the path or the steps:\n%s", top)
	}
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	tail := strings.Join(lines[len(lines)-2:], "\n")
	if !strings.Contains(tail, path) || !strings.Contains(tail, "/report g open a prefilled GitHub issue") {
		t.Fatalf("the answer's end lacks the path or the steps:\n%s", tail)
	}
}
