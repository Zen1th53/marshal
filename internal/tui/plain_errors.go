package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	providerspec "github.com/Zen1th53/marshal/internal/adapter/provider"
	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/netpolicy"
	"github.com/Zen1th53/marshal/internal/redaction"
	"github.com/Zen1th53/marshal/internal/statepath"
)

// tuiErrorLog is where the technical side of a plain-English message goes,
// relative to the project's state directory.
var tuiErrorLog = []string{"logs", "tui-errors.log"}

// logTUIError appends one line with the full error to the project's
// .marshal/logs/tui-errors.log, so the screen can stay plain while the
// detail is kept. Only err.Error() is written; failures to log are ignored.
func (w *Workspace) logTUIError(what string, err error) {
	var launch *marshalStartError
	if w == nil || err == nil || err == context.Canceled || errors.Is(err, errProposalWorkspaceClosed) ||
		(errors.Is(err, context.Canceled) && errors.As(err, &launch)) {
		return
	}
	root := w.providerRoot()
	if strings.TrimSpace(root) == "" {
		return
	}
	path := statepath.Path(root, tuiErrorLog...)
	if mkErr := os.MkdirAll(filepath.Dir(path), 0o700); mkErr != nil {
		return
	}
	f, openErr := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if openErr != nil {
		return
	}
	defer f.Close()
	text := err.Error()
	var plain *plainSentenceError
	if errors.As(err, &plain) && plain.cause != nil {
		text += " (cause: " + plain.cause.Error() + ")"
	}
	if cause := marshalStartCause(err); cause != nil {
		text += " (cause: " + cause.Error() + ")"
	}
	// Remove wrapped credentials before flattening their line breaks.
	text = redaction.RedactBoardLinks(text)
	detail := strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\n", " | ")
	// The log is local and private (0600), but a command line or a raw error
	// can still carry a secret or Marshal protocol text: redact both, as every
	// other place the TUI writes them does.
	_, _ = fmt.Fprintf(f, "%s %s: %s\n", time.Now().Format(time.RFC3339), w.redactedLabel(what), w.redactedLabel(detail))
}

// plainSentenceError is an error whose text is already written for people;
// the technical cause stays reachable for errors.Is and goes to the log.
type plainSentenceError struct {
	text  string
	cause error
}

func (e *plainSentenceError) Error() string { return e.text }
func (e *plainSentenceError) Unwrap() error { return e.cause }

func plainSentence(text string, cause error) error {
	return &plainSentenceError{text: redaction.Diagnostic(text), cause: cause}
}

// plainCommandError is the one-line answer shown when a command fails: what
// failed and what to do, never the raw error chain (that goes to the log).
func plainCommandError(line string, err error) (answer string) {
	defer func() { answer = redaction.Diagnostic(answer) }()
	c := "That"
	if fields := strings.Fields(line); len(fields) > 0 {
		c = fields[0]
	}
	// What failed is named by its step, never by the /marshal prefix: an
	// owner who pressed y typed no command (dogfood D6).
	subject := c
	if fields := strings.Fields(line); c == "/marshal" && len(fields) >= 2 && !strings.HasPrefix(fields[1], "-") {
		subject = strings.ToUpper(fields[1][:1]) + fields[1][1:]
		if len(fields) >= 3 && !strings.HasPrefix(fields[2], "-") && len(fields[2]) <= 80 {
			subject += " " + fields[2]
		}
	}
	// The worker-only refusal exceeds the plain sentence length limit.
	// Only the complete known message is safe to show.
	if err.Error() == providerspec.OpenCodeWorkerOnly {
		return providerspec.OpenCodeWorkerOnly
	}
	// So are the refusals that name the command to use instead. They can come
	// from the host as text, with or without more around them.
	for _, known := range []string{app.DropNeedsAmendedPlan, app.EditNeedsAmendedPlan, providerspec.AgyNotGovernedMarshal, netpolicy.OpenCodeKeyMissing} {
		if strings.Contains(err.Error(), known) {
			return strings.ToUpper(known[:1]) + known[1:]
		}
	}
	var folder *marshal.WorkerReadDirError
	if errors.As(err, &folder) {
		return folder.Error()
	}
	// A failed Marshal launch already says why in plain words.
	var start *marshalStartError
	if errors.As(err, &start) {
		return start.Error()
	}
	// A sentence written for people at its source is shown as written.
	var plain *plainSentenceError
	if errors.As(err, &plain) {
		return plain.text
	}
	// A provider that has not been checked says which one and how to check it.
	var unchecked *app.ProviderNotCheckedError
	if errors.As(err, &unchecked) {
		return unchecked.Error()
	}
	// The same refusal crossing the local control boundary as text.
	if loc := uncheckedProviderText.FindStringIndex(err.Error()); loc != nil {
		text, _, _ := strings.Cut(err.Error()[loc[0]:], "\n")
		return strings.TrimSpace(text)
	}
	if unanswered := app.CredentialUseSentence(err); unanswered != "" {
		return unanswered
	}
	if taken := app.OwnerConversationSentence(err.Error()); taken != "" {
		return taken
	}
	// A build refused because the provider the owner chose cannot run says
	// why and which providers can: it is shown whole.
	var chosen *app.OwnerWorkerError
	if errors.As(err, &chosen) {
		return ownerWorkerText(chosen)
	}
	if receipt, ok := marshal.RefusalOf(err); ok {
		return RedactContent(receipt.Summary(), nil)
	}
	// A hand-in that does not compile is refused with the Board's own
	// one-line reason, whole: "does not compile: <first error>; <what to do>".
	if reason := doesNotCompileReason(err.Error()); reason != "" {
		return subject + " didn't work: " + reason
	}
	switch {
	case errors.Is(err, model.ErrNotFound), errors.Is(err, model.ErrGoalNotFound):
		return subject + " didn't work: nothing by that name was found."
	case errors.Is(err, model.ErrConflict), errors.Is(err, model.ErrGoalConflict):
		return subject + " didn't work: something changed at the same moment. Try again."
	case errors.Is(err, model.ErrApprovalRequired):
		return subject + " needs your approval first. Look at the inbox on the Board."
	case c == "/marshal" && errors.Is(err, model.ErrUnauthorized):
		return "Marshal could not verify your permission to control this project. Restart Marshal from the project folder, or use the Board that already owns it."
	case c == "/marshal" && errors.Is(err, model.ErrPolicyDenied):
		return "The project policy does not allow this Marshal command. Check the project policy or use a command listed by /help all."
	case errors.Is(err, model.ErrPolicyDenied), errors.Is(err, model.ErrUnauthorized):
		return c + " isn't allowed here."
	case errors.Is(err, errNoRuntime), errors.Is(err, model.ErrUnavailable) && strings.HasSuffix(err.Error(), model.ErrUnavailable.Error()):
		// Only without a reason of its own: another part can be unavailable
		// while the project's data is loaded.
		return subject + " didn't work: your project data isn't loaded. Restart Marshal from your project folder."
	case errors.Is(err, context.DeadlineExceeded):
		return subject + " took too long and was stopped. Try again."
	case errors.Is(err, context.Canceled):
		return subject + " was canceled."
	case errors.Is(err, model.ErrInvalid):
		if reason := invalidInputReason(err); reason != "" {
			return subject + " didn't work: " + reason
		}
	}
	text := err.Error()
	if usage, ok := strings.CutPrefix(text, "usage: "); ok && strings.HasPrefix(usage, "/") && isPlainSentence(usage) {
		return "Use " + usage
	}
	if isPlainSentence(text) {
		return text
	}
	// The innermost plain part of the chain is still worth showing: the
	// owner should not have to open the log to learn what went wrong.
	if cause := plainCause(err.Error()); cause != "" {
		return subject + " didn't work: " + cause + " The details are in .marshal/logs/tui-errors.log."
	}
	return subject + " didn't work. The details are in .marshal/logs/tui-errors.log."
}

// plainCause is the last ": "-separated part of an error chain's first line
// when that part is a plain sentence, ending in punctuation; "" otherwise.
func plainCause(text string) string {
	text, _, _ = strings.Cut(text, "\n")
	i := strings.LastIndex(text, ": ")
	if i < 0 {
		return ""
	}
	cause := strings.TrimSpace(text[i+2:])
	if cause == "" || strings.HasPrefix(cause, "/") || !isPlainSentence(cause) || strings.ContainsAny(cause, "()") && strings.Contains(cause, "_") {
		return ""
	}
	if !strings.ContainsAny(cause[len(cause)-1:], ".!?") {
		cause += "."
	}
	return cause
}

// Board commands can appear in an actionable sentence. Filesystem paths
// still go to the diagnostic log.
var (
	pathAfterFirstWord = regexp.MustCompile(`\s/[A-Za-z]`)
	boardCommandInText = regexp.MustCompile(`/(marshal|goal|provider|harness|doctor|help|tasks|status)([ \t]|$)`)
)

// isPlainSentence reports whether an error's own text can be shown as is: one
// short line with no wrapped chain, no file path and no internal ID.
func isPlainSentence(text string) bool {
	if text == "" || strings.ContainsAny(text, "\r\n") || utf8.RuneCountInString(text) > 160 {
		return false
	}
	if strings.Contains(text, ": ") || strings.HasPrefix(text, "Error") {
		return false
	}
	for _, bad := range []string{".go", ".log", "~/", "/home", "/tmp", "RUN-", "PLAN-", "INSTANCE-", "CONST_"} {
		if strings.Contains(text, bad) {
			return false
		}
	}
	return !pathAfterFirstWord.MatchString(boardCommandInText.ReplaceAllString(text, "$1$2"))
}

// doesNotCompileReason is the first line of a refusal that carries the
// compile gate's line ("order-N does not compile: <error>; <action>") from
// "does not compile:" on, "" for any other error. It works on the text, as
// the refusal may have crossed the control boundary as text.
func doesNotCompileReason(text string) string {
	i := strings.Index(text, "does not compile: ")
	if i < 0 {
		return ""
	}
	line, _, _ := strings.Cut(text[i:], "\n")
	return strings.TrimSpace(line)
}

// invalidInputReason is the explanation after the last "invalid input: " in
// the error: its first line, at most 120 characters, ending in punctuation.
// It is empty when the error carries no explanation.
func invalidInputReason(err error) string {
	const marker = "invalid input: "
	text := err.Error()
	i := strings.LastIndex(text, marker)
	if i < 0 {
		return ""
	}
	reason, _, _ := strings.Cut(text[i+len(marker):], "\n")
	reason = strings.TrimSpace(reason)
	if utf8.RuneCountInString(reason) > 120 {
		reason = strings.TrimSpace(string([]rune(reason)[:120]))
	}
	if reason == "" {
		return ""
	}
	if !strings.ContainsAny(reason[len(reason)-1:], ".!?") {
		reason += "."
	}
	return reason
}

// ownerWorkerText is the refusal of a build whose provider the owner chose,
// as written at its source: the reason, then the choices.
func ownerWorkerText(e *app.OwnerWorkerError) string {
	reason, next := e.StopReason()
	return strings.TrimSpace(reason + " " + next)
}

// uncheckedProviderText matches app.ProviderNotCheckedError's sentence, for
// a refusal that crossed the local control boundary as text.
var uncheckedProviderText = regexp.MustCompile(`\b([a-z][a-z0-9-]*) (?:has not been checked yet|needs to be checked again|could not be checked), so the work did not start[.:]`)

// uncheckedProvider is the provider whose missing check refused err, "" for
// any other error.
func uncheckedProvider(err error) string {
	if err == nil {
		return ""
	}
	var unchecked *app.ProviderNotCheckedError
	if errors.As(err, &unchecked) {
		return unchecked.Provider
	}
	if m := uncheckedProviderText.FindStringSubmatch(err.Error()); m != nil {
		return m[1]
	}
	return ""
}
