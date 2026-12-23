package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/browser"
	"github.com/Zen1th53/marshal/internal/bugreport"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/reportbuild"
)

// The outbound steps of `marshal report` are variables so tests never start
// a browser or a clipboard program.
var (
	reportOpenBrowser = browser.Open
	reportCopy        = copyReport
	reportIsTerminal  = func(c *command) bool { return c.isInteractiveTerminal() }
)

const reportUsage = "usage: marshal report [--output PATH] [--id MR-XXXXXXXX] [--security] | marshal report --send [--message TEXT | --message-file PATH | -] [--contact TEXT] [--no-report] [--id MR-XXXXXXXX] [--security]"

// reportOptions are the flags of `marshal report`.
type reportOptions struct {
	output   string
	id       string
	security bool
	// send writes and submits a problem report (report_send.go).
	send        bool
	message     string
	messageFile string
	messageSet  bool
	stdinText   bool
	contact     string
	noReport    bool
}

func parseReportArgs(args []string) (reportOptions, error) {
	var o reportOptions
	for i := 0; i < len(args); i++ {
		arg := args[i]
		next := func() (string, error) {
			if i+1 >= len(args) {
				return "", fmt.Errorf("%w: %s needs a value; %s", model.ErrInvalid, arg, reportUsage)
			}
			i++
			return args[i], nil
		}
		var err error
		switch {
		case arg == "--security":
			o.security = true
		case arg == "--output" || arg == "-o":
			o.output, err = next()
		case strings.HasPrefix(arg, "--output="):
			o.output = strings.TrimPrefix(arg, "--output=")
		case arg == "--id":
			o.id, err = next()
		case strings.HasPrefix(arg, "--id="):
			o.id = strings.TrimPrefix(arg, "--id=")
		case arg == "--send":
			o.send = true
		case arg == "--message" || arg == "-m":
			o.message, err = next()
			o.messageSet = true
		case strings.HasPrefix(arg, "--message="):
			o.message, o.messageSet = strings.TrimPrefix(arg, "--message="), true
		case arg == "--message-file":
			o.messageFile, err = next()
		case strings.HasPrefix(arg, "--message-file="):
			o.messageFile = strings.TrimPrefix(arg, "--message-file=")
		case arg == "-":
			o.stdinText = true
		case arg == "--contact":
			o.contact, err = next()
		case strings.HasPrefix(arg, "--contact="):
			o.contact = strings.TrimPrefix(arg, "--contact=")
		case arg == "--no-report":
			o.noReport = true
		default:
			err = fmt.Errorf("%w: unknown argument %q; %s", model.ErrInvalid, arg, reportUsage)
		}
		if err != nil {
			return o, err
		}
	}
	sources := 0
	for _, set := range []bool{o.messageSet, o.messageFile != "", o.stdinText} {
		if set {
			sources++
		}
	}
	if sources > 1 {
		return o, fmt.Errorf("%w: give the message once: --message, --message-file or -; %s", model.ErrInvalid, reportUsage)
	}
	if !o.send && (sources > 0 || o.contact != "" || o.noReport) {
		return o, fmt.Errorf("%w: --message, --message-file, -, --contact and --no-report go with --send; %s", model.ErrInvalid, reportUsage)
	}
	if o.send && o.output != "" {
		return o, fmt.Errorf("%w: --output does not go with --send; %s", model.ErrInvalid, reportUsage)
	}
	if o.id != "" && !bugreport.ValidReportID(o.id) {
		return o, fmt.Errorf("%w: %q is not a report id (MR- and 8 letters or digits)", model.ErrInvalid, o.id)
	}
	return o, nil
}

// insideMarshalAgent is true in a process Marshal started for a provider
// (it carries the MCP token). An agent must not bundle a report: that would
// be a way to collect data for exfiltration.
func insideMarshalAgent() bool { return os.Getenv("MARSHAL_MCP_TOKEN") != "" }

// report builds a local problem report the person previews and shares
// themselves. It runs from any folder, ~ included, with no daemon,
// network or project lock; Marshal itself sends nothing.
//
//	marshal report [--output PATH] [--id MR-XXXXXXXX] [--security]
//
// With --json, or without a terminal, it only writes the file. With --send
// it writes a problem report from a message, previews exactly what would be
// sent and sends it once the person answers y (report_send.go).
func (c *command) report(ctx context.Context, args []string) error {
	opts, err := parseReportArgs(args)
	if err != nil {
		return err
	}
	if insideMarshalAgent() {
		return fmt.Errorf("%w: marshal report does not run inside a Marshal agent session; run it in your own terminal", model.ErrPolicyDenied)
	}
	if opts.send {
		return c.reportSend(ctx, opts)
	}
	built, err := reportbuild.Build(ctx, reportbuild.Options{
		Root: c.root, FailureID: opts.id, Security: opts.security,
		Save: true, Output: opts.output, Dir: bugReportDir,
	})
	if err != nil {
		return err
	}
	report, data, path := built.Report, built.Data, built.Path

	if c.json {
		return c.print(map[string]any{"path": path, "report_id": report.ID, "sig": report.Sig, "bytes": len(data), "security": opts.security}, "")
	}
	out := c.stdout
	if !bugreport.PublicSharing {
		fmt.Fprintln(out, reportbuild.GovernedNotice(report.ID, path))
		return nil
	}
	if !reportIsTerminal(c) {
		fmt.Fprintf(out, "Saved the problem report %s to:\n  %s\nRead it, then run `marshal report` in a terminal to share it, or attach the file yourself. Marshal sent nothing.\n", report.ID, path)
		return nil
	}
	return c.reportMenu(ctx, path, data, report, opts.security)
}

// reportMenu shows the exact bytes of the saved file and lets the person
// choose what happens next. Changes to the file are previewed before
// confirmation.
func (c *command) reportMenu(ctx context.Context, path string, data []byte, report bugreport.Report, security bool) error {
	out := c.stdout
	reader := bufio.NewReader(c.stdin)
	ask := func(question string) (string, bool) {
		fmt.Fprint(out, question)
		line, err := reader.ReadString('\n')
		if err != nil && strings.TrimSpace(line) == "" {
			fmt.Fprintln(out)
			return "", false
		}
		return strings.ToLower(strings.TrimSpace(line)), true
	}
	preview(out, path, data, report)
	previewChanged := func(current []byte, parsed bugreport.Report) {
		if !bytes.Equal(data, current) {
			preview(out, path, current, parsed)
			data = current
		}
	}
	if security {
		fmt.Fprintf(out, "\n%s\n", reportbuild.SecurityNotice())
	}
	for {
		menu := "\n[g] open a prefilled GitHub issue  [c] copy the report  [f] keep the file  [e] I edited the file  [q] quit\n> "
		if security {
			menu = "\n[c] copy the report  [f] keep the file  [e] I edited the file  [q] quit\n> "
		}
		choice, ok := ask(menu)
		if !ok {
			fmt.Fprintf(out, "The report stays at %s. Marshal sent nothing.\n", path)
			return nil
		}
		switch choice {
		case "g":
			if security {
				fmt.Fprintln(out, "A security problem is never opened as a public issue.")
				continue
			}
			current, err := os.ReadFile(path)
			if err != nil {
				return fmt.Errorf("read the report again: %w", err)
			}
			parsed, err := bugreport.ParseReport(current)
			if err != nil {
				fmt.Fprintf(out, "The file's marshal-report block is damaged (%v), so no link can be built from it. Run marshal report again, or attach the file yourself.\n", err)
				continue
			}
			link, err := bugreport.IssueURL(parsed)
			if err != nil {
				fmt.Fprintln(out, err)
				continue
			}
			previewChanged(current, parsed)
			fmt.Fprintf(out, "\n%s\n", reportbuild.IssueDisclosure(parsed.ID))
			answer, ok := ask("Open the issue form in your browser? [y/N] ")
			if !ok || (answer != "y" && answer != "yes") {
				fmt.Fprintln(out, "Not opened.")
				continue
			}
			fmt.Fprintf(out, "Issue form:\n  %s\nAttach:\n  %s\n", link, path)
			if err := reportOpenBrowser(ctx, link); err != nil {
				fmt.Fprintln(out, "Could not open a browser here; open the link above yourself.")
			}
		case "c":
			current, err := os.ReadFile(path)
			if err != nil {
				return fmt.Errorf("read the report again: %w", err)
			}
			previewChanged(current, report)
			answer, ok := ask(reportbuild.CopyWarning + " Copy? [y/N] ")
			if !ok || (answer != "y" && answer != "yes") {
				fmt.Fprintln(out, "Not copied.")
				continue
			}
			if err := reportCopy(c, current); err != nil {
				fmt.Fprintf(out, "Could not copy (%v). The file is at %s.\n", err, path)
				continue
			}
			fmt.Fprintln(out, "Copied. If paste finds nothing, your terminal may block clipboard writes; use the file instead.")
		case "e":
			current, err := os.ReadFile(path)
			if err != nil {
				return fmt.Errorf("read the report again: %w", err)
			}
			clean, counts := bugreport.Rescrub(current, bugreport.SystemAnonymiserInput(c.root), bugreport.CredentialEnvValues(os.Environ()))
			if string(clean) != string(current) {
				if err := bugreport.WriteReportFile(path, clean); err != nil {
					return fmt.Errorf("save the checked report: %w", err)
				}
				fmt.Fprintf(out, "Checked your edit again and changed the file: %d known secrets, %d secret patterns, %d lines removed, %d paths and names anonymised.\n",
					counts.KnownSecrets, counts.Redacted, counts.LinesDropped, counts.Anonymised)
			} else {
				fmt.Fprintln(out, "Checked your edit again; nothing needed removing.")
			}
			parsed, perr := bugreport.ParseReport(clean)
			if perr != nil {
				fmt.Fprintln(out, "The marshal-report block no longer parses; [g] is unavailable until you restore it or run marshal report again.")
				parsed = report
			}
			preview(out, path, clean, parsed)
			data, report = clean, parsed
		case "f", "q", "":
			fmt.Fprintf(out, "The report stays at:\n  %s\nMarshal sent nothing.\n", path)
			return nil
		default:
			fmt.Fprintln(out, "Choose one of the letters shown.")
		}
	}
}

// preview prints the exact bytes of the file, then what a person should
// check by eye and what scrubbing changed.
func preview(out io.Writer, path string, data []byte, report bugreport.Report) {
	reportbuild.Preview(out, path, data, report, "To change the file, edit it and choose [e].")
}

// copyReport puts data on the clipboard: pbcopy on macOS, OSC 52 to the
// terminal elsewhere.
func copyReport(c *command, data []byte) error {
	if runtime.GOOS == "darwin" {
		if path, err := exec.LookPath("pbcopy"); err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, path)
			cmd.WaitDelay = time.Second
			cmd.Stdin = strings.NewReader(string(data))
			if err := cmd.Run(); err == nil {
				return nil
			}
		}
	}
	file, ok := c.stdout.(*os.File)
	if !ok || file == nil {
		return errors.New("no clipboard")
	}
	_, err := fmt.Fprintf(file, "\x1b]52;c;%s\x07", base64.StdEncoding.EncodeToString(data))
	return err
}
