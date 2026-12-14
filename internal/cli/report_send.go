package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/reportbuild"
)

// `marshal report --send` is Report a problem for a terminal, and for when
// the TUI cannot start:
//
//	marshal report --send [--message TEXT | --message-file PATH | -]
//	                      [--contact TEXT] [--no-report] [--id MR-XXXXXXXX] [--security]
//
// The message's first line is the summary and the rest the details (a pasted
// log goes there). It builds the same payload as the Web Board's form,
// prints exactly what would be sent, asks "Send this report? [y/N]" in a
// terminal and prints the same result line. Without a terminal to answer on
// nothing is sent.

// reportSendTimeout bounds one send.
const reportSendTimeout = 30 * time.Second

// reportAnswerInput is where the y/N answer is read when stdin carried the
// message; tests replace it.
var reportAnswerInput = func() (io.ReadCloser, error) { return os.Open("/dev/tty") }

// reportMaxMessage bounds a message read from a file or stdin: well over the
// 32 KiB details limit, which cuts the rest with a note.
const reportMaxMessage = 1 << 20

func (c *command) reportSend(ctx context.Context, o reportOptions) error {
	out := c.stdout
	interactive := reportIsTerminal(c)
	message := o.message
	switch {
	case o.messageFile != "":
		data, err := readBounded(o.messageFile, nil)
		if err != nil {
			return fmt.Errorf("read the message file: %w", err)
		}
		message = data
	case o.stdinText:
		data, err := readBounded("", c.stdin)
		if err != nil {
			return fmt.Errorf("read the message from standard input: %w", err)
		}
		message = data
	case !o.messageSet && interactive:
		var err error
		if message, err = c.askMessage(); err != nil {
			return err
		}
	}
	summary, details := splitMessage(message)
	if summary == "" {
		return fmt.Errorf("%w: write what happened: marshal report --send --message \"what happened\" (the first line is the summary)", model.ErrInvalid)
	}
	draft, err := reportbuild.PrepareProblem(ctx, reportbuild.ProblemInput{
		Root: c.root, FailureID: o.id, Dir: bugReportDir,
		Summary: summary, Details: details, Contact: o.contact,
		Attach: !o.noReport, Security: o.security,
	})
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "This is exactly what would be sent for %s:\n\n", draft.Payload.ID)
	fmt.Fprintln(out, "----- begin problem report -----")
	fmt.Fprint(out, draft.PreviewText())
	fmt.Fprintln(out, "----- end problem report -----")
	fmt.Fprintln(out, "(The request body is the same fields as one JSON object; --json prints it.)")
	if c.json {
		fmt.Fprintf(out, "%s\n", draft.Body)
	}

	answer, asked := "", false
	switch {
	case o.stdinText:
		// stdin carried the message: the answer comes from the terminal.
		if in, err := reportAnswerInput(); err == nil {
			fmt.Fprint(out, "Send this report? [y/N] ")
			answer, asked = readAnswer(in), true
			in.Close()
		}
	case interactive:
		fmt.Fprint(out, "Send this report? [y/N] ")
		answer, asked = readAnswer(c.stdin), true
	}
	if !asked {
		fmt.Fprintf(out, "Not sent: there is no terminal to answer \"Send this report? [y/N]\". Run marshal report --send in a terminal. Marshal sent nothing.\n")
		return nil
	}
	if answer != "y" && answer != "yes" {
		fmt.Fprintln(out, "Not sent. Marshal sent nothing.")
		return nil
	}
	sendCtx, cancel := context.WithTimeout(ctx, reportSendTimeout)
	defer cancel()
	result, err := reportbuild.SendProblem(sendCtx, draft, reportbuild.SendOptions{Root: c.root, Dir: bugReportDir})
	if err != nil {
		return err
	}
	fmt.Fprintln(out, result.Line)
	return nil
}

// askMessage asks for the summary and the details at a terminal.
func (c *command) askMessage() (string, error) {
	out := c.stdout
	reader := bufio.NewReader(c.stdin)
	fmt.Fprint(out, "Summary (one line, up to 200 characters): ")
	summary, err := reader.ReadString('\n')
	if err != nil && strings.TrimSpace(summary) == "" {
		fmt.Fprintln(out)
		return "", nil
	}
	fmt.Fprintln(out, "Details: what you did and what you expected; paste a log if you have one. End with a line holding only a single dot (.).")
	var details strings.Builder
	for details.Len() < reportMaxMessage {
		line, err := reader.ReadString('\n')
		if strings.TrimRight(line, "\r\n") == "." {
			break
		}
		details.WriteString(line)
		if err != nil {
			break
		}
	}
	return strings.TrimRight(summary, "\r\n") + "\n" + details.String(), nil
}

// splitMessage takes the first non-empty line as the summary, the rest as
// the details.
func splitMessage(message string) (string, string) {
	message = strings.ReplaceAll(message, "\r\n", "\n")
	message = strings.TrimLeft(message, "\n \t")
	first, rest, _ := strings.Cut(message, "\n")
	return strings.TrimSpace(first), strings.Trim(rest, "\n")
}

func readBounded(path string, r io.Reader) (string, error) {
	if r == nil {
		f, err := os.Open(path)
		if err != nil {
			return "", err
		}
		defer f.Close()
		r = f
	}
	data, err := io.ReadAll(io.LimitReader(r, reportMaxMessage+1))
	if err != nil {
		return "", err
	}
	if len(data) > reportMaxMessage {
		return "", errors.New("the message is larger than 1 MiB")
	}
	return string(data), nil
}

// readAnswer reads one answer line, lower case.
func readAnswer(r io.Reader) string {
	return strings.ToLower(readLine(r))
}

// offerProblemReports offers each queued problem report once, at the next
// start in a terminal: send now, keep or delete.
func (c *command) offerProblemReports(ctx context.Context) {
	pending := reportbuild.OfferPending(bugReportDir)
	if len(pending) == 0 {
		return
	}
	fmt.Fprintln(c.stderr, reportbuild.OfferQuestion(len(pending)))
	for _, q := range pending {
		fmt.Fprintf(c.stderr, "  %s: %s\n", q.Draft.Payload.ID, q.Draft.Payload.Summary)
	}
	prompt := func() { fmt.Fprint(c.stderr, "[s] send now  [k] keep  [d] delete  (Enter: keep) ") }
	answer := ""
	if in, ok := c.stdin.(*os.File); ok {
		var ready bool
		answer, ready = readOfferKey(ctx, in, 30*time.Second, prompt)
		if !ready {
			return
		}
		fmt.Fprintln(c.stderr)
	} else {
		prompt()
		answer = strings.ToLower(readLine(c.stdin))
	}
	switch answer {
	case "s", "send", "send now":
		for _, q := range pending {
			sendCtx, cancel := context.WithTimeout(ctx, reportSendTimeout)
			// No root: the saved text was scrubbed for the project it was
			// written in; this folder's name must not change it again.
			result, err := reportbuild.SendProblem(sendCtx, q.Draft, reportbuild.SendOptions{Dir: bugReportDir, Queued: q.Path})
			cancel()
			if err != nil {
				fmt.Fprintf(c.stderr, "%s: %v\n", q.Draft.Payload.ID, err)
				continue
			}
			fmt.Fprintln(c.stderr, result.Line)
		}
	case "d", "delete":
		for _, q := range pending {
			if err := reportbuild.DeleteProblem(q); err != nil {
				fmt.Fprintf(c.stderr, "%s: could not delete %s: %v\n", q.Draft.Payload.ID, q.Path, err)
				continue
			}
			fmt.Fprintf(c.stderr, "Deleted %s.\n", q.Draft.Payload.ID)
		}
	default:
		for _, q := range pending {
			path, err := reportbuild.KeepProblem(q)
			if err != nil {
				fmt.Fprintf(c.stderr, "%s stays at %s.\n", q.Draft.Payload.ID, q.Path)
				continue
			}
			fmt.Fprintf(c.stderr, "Kept %s at %s; it is not sent by itself. marshal report --send writes a new one.\n", q.Draft.Payload.ID, path)
		}
	}
}
