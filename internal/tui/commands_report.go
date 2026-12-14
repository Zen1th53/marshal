package tui

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Zen1th53/marshal/internal/bugreport"
	"github.com/Zen1th53/marshal/internal/reportbuild"
)

// /report opens the Web Board's Report a problem form (report_form.go),
// for the failure --id names. With --terminal, or when the Web Board cannot
// open, it is `marshal report` inside the workspace: it builds the same
// scrubbed local report through reportbuild, shows its exact bytes, and the
// person chooses what happens next with the same letters:
//
//	/report [--id MR-XXXXXXXX]                         open the Web form
//	/report --terminal [--security] [--id MR-XXXXXXXX]  build, save and preview
//	/report g   open a prefilled GitHub issue (asks /report g confirm first)
//	/report c   copy the whole report (asks /report c confirm first)
//	/report f   keep the file and stop
//	/report e   I edited the file: scrub it again and preview it
//
// Marshal sends nothing itself. Changes to the file are previewed before
// confirmation.

const reportTUIUsage = "Usage: /report [--id MR-XXXXXXXX] opens the Web form · /report --terminal [--security] [--id MR-XXXXXXXX] · then /report g|c|f|e"

// The outbound steps are variables so tests never start a browser or touch
// the clipboard; reportStateDir keeps saved reports out of a tester's home.
var (
	reportBrowserOpen = func(ctx context.Context, url string) error { return webBoardOpen(ctx, url) }
	reportClipboard   func(w *Workspace, text string) (sure bool, err error)
	reportStateDir    = func() (string, error) {
		if dir := os.Getenv("MARSHAL_TEST_REPORT_DIR"); filepath.IsAbs(dir) {
			return dir, nil
		}
		return bugreport.Dir()
	}
)

// tuiReport is the report /report built last in this workspace.
type tuiReport struct {
	path      string
	report    bugreport.Report
	security  bool
	previewed []byte
	// Only the command immediately following this offer can confirm it.
	confirm         string
	confirmSequence uint64
}

func (h *CommandHandler) handleReport(ctx context.Context, args []string, sequence uint64) (string, error) {
	step := ""
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		step = strings.ToLower(args[0])
	}
	if step == "" {
		terminal, rest := false, make([]string, 0, len(args))
		for _, arg := range args {
			if arg == "--terminal" {
				terminal = true
				continue
			}
			rest = append(rest, arg)
		}
		if terminal || h.ws == nil {
			return h.reportBuild(ctx, rest)
		}
		// Report a problem is the Web Board's form; the terminal-only report
		// stays for when the Web Board cannot open.
		id, ok := reportFormID(rest)
		if !ok {
			return reportTUIUsage, nil
		}
		answer, err, opened := h.ws.openReportForm(ctx, id)
		if opened {
			return answer, err
		}
		out, err := h.reportBuild(ctx, rest)
		return reportNoWebBoard(nil) + "\n\n" + out, err
	}
	pending := h.report
	if pending == nil {
		return "No report yet: run /report first.", nil
	}
	confirmed := len(args) == 2 && strings.EqualFold(args[1], "confirm")
	if len(args) > 2 || (len(args) == 2 && !confirmed) {
		return reportTUIUsage, nil
	}
	wanted := pending.confirm
	if pending.confirmSequence+1 != sequence {
		wanted = ""
	}
	pending.confirm = ""
	var current []byte
	var changedPreview strings.Builder
	if step == "g" || step == "c" {
		if !bugreport.PublicSharing {
			return reportbuild.GovernedNotice(pending.report.ID, pending.path), nil
		}
		if step == "g" && pending.security {
			return "A security problem is never opened as a public issue.\n" + reportbuild.SecurityNotice(), nil
		}
		var err error
		current, err = os.ReadFile(pending.path)
		if err != nil {
			return fmt.Sprintf("Could not read the report again (%v).", err), nil
		}
		if !bytes.Equal(pending.previewed, current) {
			pending.previewed = current
			wanted = ""
			reportbuild.Preview(&changedPreview, pending.path, current, pending.report, "To scrub the file again, run /report e.")
		}
	}
	switch step {
	case "g":
		link, parsed, err := reportbuild.IssueLinkFromBytes(current)
		if err != nil {
			return err.Error(), nil
		}
		if !confirmed || wanted != "g" {
			pending.confirm = "g"
			pending.confirmSequence = sequence
			return changedPreview.String() + reportbuild.IssueDisclosure(parsed.ID) + "\nType /report g confirm to open the issue form in your browser. Any other command cancels.", nil
		}
		answer := fmt.Sprintf("Issue form:\n  %s\nAttach:\n  %s", link, pending.path)
		if headlessDisplay() {
			return answer + "\nNo display here: open the link in a browser on this computer.", nil
		}
		if err := reportBrowserOpen(ctx, link); err != nil {
			return answer + "\nCould not open a browser here; open the link above yourself.", nil
		}
		return answer + "\nOpened in your browser. Marshal sent nothing else.", nil
	case "c":
		if !confirmed || wanted != "c" {
			pending.confirm = "c"
			pending.confirmSequence = sequence
			return changedPreview.String() + reportbuild.CopyWarning + "\nType /report c confirm to copy it. Any other command cancels.", nil
		}
		write := reportClipboard
		if write == nil {
			write = copyToClipboard
		}
		sure, err := write(h.ws, string(current))
		if err != nil {
			return fmt.Sprintf("Could not copy (%v). The file is at %s.", err, pending.path), nil
		}
		if !sure {
			return "Sent the report to your terminal's clipboard. If paste finds nothing, your terminal may block clipboard writes (in tmux, set-clipboard must be on); use the file instead:\n  " + pending.path, nil
		}
		return "Copied the report to the clipboard.", nil
	case "f", "q":
		if confirmed {
			return reportTUIUsage, nil
		}
		h.report = nil
		return fmt.Sprintf("The report stays at:\n  %s\nMarshal sent nothing.", pending.path), nil
	case "e":
		if confirmed {
			return reportTUIUsage, nil
		}
		data, r, parsed, said, err := reportbuild.Recheck(pending.path, h.reportRoot(), pending.report)
		if err != nil {
			return err.Error(), nil
		}
		pending.report = r
		pending.previewed = data
		var b strings.Builder
		b.WriteString(said + "\n")
		if !parsed {
			b.WriteString("The marshal-report block no longer parses; /report g is unavailable until you restore it or run /report again.\n")
		}
		b.WriteString(reportNextLine(pending.security))
		reportbuild.Preview(&b, pending.path, data, r, "To change the file again, edit it and run /report e.")
		b.WriteString(reportKeys(pending.security, pending.path))
		return b.String(), nil
	}
	return reportTUIUsage, nil
}

// reportFormID reads /report's flags for the Web form: --id selects the
// failure; --security is a checkbox on the form. ok is false for an unknown
// argument.
func reportFormID(args []string) (string, bool) {
	id := ""
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--security":
		case arg == "--id" && i+1 < len(args):
			i++
			id = args[i]
		case strings.HasPrefix(arg, "--id="):
			id = strings.TrimPrefix(arg, "--id=")
		default:
			return "", false
		}
	}
	if id != "" && !bugreport.ValidReportID(id) {
		return "", false
	}
	return id, true
}

// reportBuild is /report --terminal (and /report without a Web Board):
// build, save, preview.
func (h *CommandHandler) reportBuild(ctx context.Context, args []string) (string, error) {
	security, id := false, ""
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--security":
			security = true
		case arg == "--id" && i+1 < len(args):
			i++
			id = args[i]
		case strings.HasPrefix(arg, "--id="):
			id = strings.TrimPrefix(arg, "--id=")
		default:
			return reportTUIUsage, nil
		}
	}
	if id != "" && !bugreport.ValidReportID(id) {
		return fmt.Sprintf("%q is not a report id (MR- and 8 letters or digits).", id), nil
	}
	built, err := reportbuild.Build(ctx, reportbuild.Options{
		Root: h.reportRoot(), FailureID: id, Security: security, Save: true, Dir: reportStateDir,
	})
	if err != nil {
		return "Could not save the problem report: " + err.Error(), nil
	}
	h.report = &tuiReport{path: built.Path, report: built.Report, security: security, previewed: built.Data}
	if !bugreport.PublicSharing {
		return reportbuild.GovernedNotice(built.Report.ID, built.Path), nil
	}
	var b strings.Builder
	b.WriteString(reportNextLine(security))
	reportbuild.Preview(&b, built.Path, built.Data, built.Report, "To change the file, edit it and run /report e.")
	if security {
		b.WriteString("\n" + reportbuild.SecurityNotice() + "\n")
	}
	b.WriteString(reportKeys(security, built.Path))
	return b.String(), nil
}

// The answer is long: the Board's overlay opens at its top and the classic
// screen shows its end, so the file's path and the next steps are at both.

// reportNextLine opens the answer.
func reportNextLine(security bool) string {
	steps := "/report g issue · c copy · f keep · e re-check"
	if security {
		steps = "/report c copy · f keep · e re-check"
	}
	return "Read the whole report below (j/k or PgUp/PgDn scrolls), then: " + steps + ". The full list is at the end.\n\n"
}

// reportKeys closes the answer: where the file is and the CLI's letters as
// /report subcommands.
func reportKeys(security bool, path string) string {
	keys := "/report g open a prefilled GitHub issue · /report c copy the report · /report f keep the file · /report e I edited the file"
	if security {
		keys = "/report c copy the report · /report f keep the file · /report e I edited the file"
	}
	return "\nThe report is at " + path + "\n" + keys
}

// reportRoot is the folder the workspace runs in.
func (h *CommandHandler) reportRoot() string {
	if h.ws != nil && h.ws.workDir != "" {
		return h.ws.workDir
	}
	dir, _ := os.Getwd()
	return dir
}
