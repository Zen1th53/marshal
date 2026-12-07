package cli

import (
	"bufio"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/browser"
	"github.com/Zen1th53/marshal/internal/bugreport"
	"github.com/Zen1th53/marshal/internal/cloud"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/update"
)

// The outbound steps of `marshal report` are variables so tests never start
// a browser or a clipboard program.
var (
	reportOpenBrowser = browser.Open
	reportCopy        = copyReport
	reportIsTerminal  = func(c *command) bool { return c.isInteractiveTerminal() }
)

const reportUsage = "usage: marshal report [--output PATH] [--id MR-XXXXXXXX] [--security]"

// reportOptions are the flags of `marshal report`.
type reportOptions struct {
	output   string
	id       string
	security bool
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
		default:
			err = fmt.Errorf("%w: unknown argument %q; %s", model.ErrInvalid, arg, reportUsage)
		}
		if err != nil {
			return o, err
		}
	}
	if o.id != "" && !bugreport.ValidReportID(o.id) {
		return o, fmt.Errorf("%w: %q is not a report id (MR- and 8 letters or digits)", model.ErrInvalid, o.id)
	}
	return o, nil
}

// reportSettings are Marshal's sharing settings as enums, read without
// writing anything.
func reportSettings() bugreport.Settings {
	s := bugreport.Settings{Telemetry: "off", UpdateCheck: "on"}
	if cloud.TelemetryActive() {
		s.Telemetry = "on"
	}
	if update.Disabled() {
		s.UpdateCheck = "off"
	}
	cfg := cloud.LoadConfig()
	switch {
	case cfg.DevelopmentBuild:
		s.CloudEndpoint = "development"
	case !cfg.Enabled():
		s.CloudEndpoint = "off"
	case cloud.IsProductionEndpoint(cfg.Endpoint):
		s.CloudEndpoint = "default"
	default:
		s.CloudEndpoint = "custom"
	}
	return s
}

// insideMarshalAgent is true in a process Marshal started for a provider
// (it carries the MCP token). An agent must not bundle a report: that would
// be a way to collect data for exfiltration.
func insideMarshalAgent() bool { return os.Getenv("MARSHAL_MCP_TOKEN") != "" }

// report builds a local problem report the person previews and shares
// themselves. It runs from any folder, ~ included, with no tmux, daemon,
// network or project lock; Marshal itself sends nothing.
//
//	marshal report [--output PATH] [--id MR-XXXXXXXX] [--security]
//
// With --json, or without a terminal, it only writes the file.
func (c *command) report(ctx context.Context, args []string) error {
	opts, err := parseReportArgs(args)
	if err != nil {
		return err
	}
	if insideMarshalAgent() {
		return fmt.Errorf("%w: marshal report does not run inside a Marshal agent session; run it in your own terminal", model.ErrPolicyDenied)
	}
	ring, ringErr := bugRing()
	if ringErr == nil {
		// A crash the runtime wrote since the last start becomes a record.
		_, _ = ring.ImportCrashes()
	}
	in := bugreport.Inputs{
		Root: c.root, FailureID: opts.id, Settings: reportSettings(),
		Security: opts.security, Environ: os.Environ(),
	}
	if ringErr == nil {
		in.Ring = ring
	}
	collectCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	report := bugreport.Collect(collectCtx, in)
	cancel()
	if ringErr != nil {
		report.Problems = append(report.Problems, "failure records: no state folder")
	}
	data := bugreport.Render(report)

	path := opts.output
	if path == "" {
		dir, err := bugReportDir()
		if err != nil {
			return fmt.Errorf("choose where to save the report: %w; pass --output PATH", err)
		}
		path = filepath.Join(dir, "reports", "marshal-report-"+report.ID+".md")
	} else if !filepath.IsAbs(path) {
		path = filepath.Join(c.root, path)
	}
	if err := bugreport.WriteReportFile(path, data); err != nil {
		return fmt.Errorf("save the report: %w", err)
	}

	if c.json {
		return c.print(map[string]any{"path": path, "report_id": report.ID, "sig": report.Sig, "bytes": len(data), "security": opts.security}, "")
	}
	out := c.stdout
	if !bugreport.PublicSharing {
		fmt.Fprintf(out, "Saved the problem report %s to:\n  %s\nGive this file to your administrator. Marshal sent nothing.\n", report.ID, path)
		return nil
	}
	if !reportIsTerminal(c) {
		fmt.Fprintf(out, "Saved the problem report %s to:\n  %s\nRead it, then run `marshal report` in a terminal to share it, or attach the file yourself. Marshal sent nothing.\n", report.ID, path)
		return nil
	}
	return c.reportMenu(ctx, path, data, report, opts.security)
}

// reportMenu shows the exact bytes of the saved file and lets the person
// choose what happens next. Every outbound step reads the file again, so an
// edit is what is shared.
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
	if security {
		fmt.Fprintf(out, "\nThis is a security problem: do not open a public issue. Report it privately at\n  %s\nand attach this file there.\n", bugreport.SecurityAdvisoryURL())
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
			fmt.Fprintf(out, "\nOpening this sends these fields to github.com now: Marshal version and edition, OS and architecture, WSL, the error kind and class, the report id %s and its signature. The report text is not sent; you attach the file yourself after reading it.\n", parsed.ID)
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
			answer, ok := ask("Copying puts the whole report on your clipboard. Clipboard history and sync may keep it, also on other devices. Copy? [y/N] ")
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
	fmt.Fprintf(out, "Saved the problem report %s to %s. These are its exact bytes:\n\n", report.ID, path)
	fmt.Fprintf(out, "----- begin %s -----\n", filepath.Base(path))
	out.Write(data)
	if len(data) > 0 && data[len(data)-1] != '\n' {
		fmt.Fprintln(out)
	}
	fmt.Fprintf(out, "----- end %s -----\n", filepath.Base(path))
	if leftovers := bugreport.Leftovers(data, report); len(leftovers) > 0 {
		fmt.Fprintln(out, "\nCheck these before you share it:")
		for _, l := range leftovers {
			fmt.Fprintf(out, "  %s\n", l)
		}
	}
	fmt.Fprintf(out, "\nScrubbing removed %d known secrets and %d secret patterns, dropped %d lines and anonymised %d paths and names. To change the file, edit it and choose [e].\n",
		report.Scrub.KnownSecrets, report.Scrub.Redacted, report.Scrub.LinesDropped, report.Scrub.Anonymised)
}

// copyReport puts data on the clipboard: pbcopy on macOS, OSC 52 to the
// terminal elsewhere.
func copyReport(c *command, data []byte) error {
	if runtime.GOOS == "darwin" {
		if path, err := exec.LookPath("pbcopy"); err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, path)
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
