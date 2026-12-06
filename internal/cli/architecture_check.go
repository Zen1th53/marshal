package cli

import (
	"context"
	"flag"
	"fmt"
	"sort"
	"strings"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/archconform"
	"github.com/Zen1th53/marshal/internal/model"
)

// Exit statuses of `marshal architecture check`. Only VERIFIED exits 0: an
// undecided rule is never reported as a pass.
const (
	architectureExitPartial   = 10
	architectureExitDrifted   = 11
	architectureExitUnchecked = 12
)

// exitStatus ends a command with its own exit status after the command has
// already reported its result.
type exitStatus struct {
	code int
	text string
}

func (e exitStatus) Error() string { return e.text }

// architectureShown bounds each list in the text report; the counts are
// always complete.
const architectureShown = 20

// architectureCheck runs the whole-tree check of a commit (HEAD by default)
// against the accepted architecture. It reads the code from Git objects,
// needs no provider and changes nothing: it opens the project's Marshal
// state read-only, as a client, since the accepted architecture lives there.
// That state is local, so this is a local check, not a CI gate.
func (c *command) architectureCheck(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("architecture check", flag.ContinueOnError)
	flags.SetOutput(c.stderr)
	commit := flags.String("commit", "HEAD", "commit, branch or tag to check")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("%w: unexpected architecture check arguments", model.ErrInvalid)
	}
	// A bad revision is refused before anything is opened.
	if !app.ValidCommitArgument(*commit) {
		return fmt.Errorf("%w: --commit must be a commit id, branch, tag or HEAD expression", model.ErrInvalid)
	}
	root, err := c.projectRoot(ctx)
	if err != nil {
		return err
	}
	// The check only reads: it never takes lifecycle ownership, so it never
	// runs recovery (which could publish a journaled merge) and never
	// rebuilds the knowledge index.
	rt, err := app.OpenWithOptions(ctx, root, app.Options{ClientOnly: true, KnowledgeReadOnly: true})
	if err != nil {
		return err
	}
	defer rt.Close()
	report, err := rt.ArchitectureCheck(ctx, *commit)
	if err != nil {
		return err
	}
	if err := c.print(report, architectureReportText(report)); err != nil {
		return err
	}
	switch report.Status {
	case archconform.Verified:
		return nil
	case archconform.Partial:
		return exitStatus{architectureExitPartial, ""}
	case archconform.Drifted:
		return exitStatus{architectureExitDrifted, ""}
	}
	return exitStatus{architectureExitUnchecked, ""}
}

func architectureReportText(r archconform.Report) string {
	var b strings.Builder
	if r.Status == archconform.Unchecked || r.Status == archconform.Pending || r.Status == "" {
		fmt.Fprintf(&b, "Architecture %s: %s", orUnchecked(r.Status), r.Reason)
		return b.String()
	}
	fmt.Fprintf(&b, "Architecture %s at %s (%s)\n", r.Status, shortCommit(r.Commit), r.Contract)
	if r.Legacy {
		b.WriteString("Rules: legacy. This architecture was accepted before Marshal held architectures to exact ownership, so it is checked under the earlier rules; the next accepted revision is held to the exact ones.\n")
	}
	fmt.Fprintf(&b, "Source files held to the ownership rule: %d; imports read: %d; files in the tree: %d\n", r.InScope, r.Checked, r.Files)
	if text := r.Grouping.Text(); text != "" {
		b.WriteString(text + "\n")
	}
	if len(r.Languages) > 0 {
		var names []string
		for name := range r.Languages {
			names = append(names, name)
		}
		sort.Strings(names)
		var parts []string
		for _, name := range names {
			l := r.Languages[name]
			if l.Adapter {
				parts = append(parts, fmt.Sprintf("%s %d/%d", name, l.Checked, l.Files))
			} else {
				parts = append(parts, fmt.Sprintf("%s %d (imports not read)", name, l.Files))
			}
		}
		fmt.Fprintf(&b, "By language (imports read/files): %s\n", strings.Join(parts, ", "))
	}
	fmt.Fprintf(&b, "Failed rules: %d\n", len(r.Findings))
	for i, f := range r.Findings {
		if i == architectureShown {
			fmt.Fprintf(&b, "  and %d more\n", len(r.Findings)-architectureShown)
			break
		}
		fmt.Fprintf(&b, "  %s: %s\n", f.Kind, f)
	}
	fmt.Fprintf(&b, "Undecided rules: %d\n", len(r.Unknown))
	if len(r.Unknown) > 0 {
		var kinds []string
		for kind := range r.UnknownCounts {
			kinds = append(kinds, kind)
		}
		sort.Strings(kinds)
		for _, kind := range kinds {
			fmt.Fprintf(&b, "  %s: %d\n", kind, r.UnknownCounts[kind])
		}
		for i, f := range r.Unknown {
			if i == architectureShown {
				fmt.Fprintf(&b, "  and %d more\n", len(r.Unknown)-architectureShown)
				break
			}
			fmt.Fprintf(&b, "  - %s\n", f)
		}
	}
	if len(r.Sync) > 0 {
		fmt.Fprintf(&b, "Out of date (not a failure; the next revision drops them): %d\n", len(r.Sync))
		for i, f := range r.Sync {
			if i == architectureShown {
				fmt.Fprintf(&b, "  and %d more\n", len(r.Sync)-architectureShown)
				break
			}
			fmt.Fprintf(&b, "  %s: %s\n", f.Kind, f)
		}
	}
	if r.UnownedOther > 0 {
		fmt.Fprintf(&b, "Other files with no part (documentation, configuration; not a failure): %d\n", r.UnownedOther)
	}
	if r.SkippedSource > 0 {
		fmt.Fprintf(&b, "Source files not held to the ownership rule: %d\n", r.SkippedSource)
		for _, note := range r.Notes {
			if note.Kind == archconform.KindExcludedSource {
				fmt.Fprintf(&b, "  - %s\n", note)
			}
		}
	}
	switch r.Status {
	case archconform.Verified:
		// The same limit the Board's badge names: imports are read from
		// source text, not resolved the way a build resolves them.
		b.WriteString("Every rule Marshal checks passed for this tree. Imports are read from source text, so a use only a build tool's own resolution reveals is not covered.")
	case archconform.Partial:
		b.WriteString("No rule failed, but the rules above could not be decided, so this tree is not verified.")
	case archconform.Drifted:
		b.WriteString("The code does not match the accepted architecture.")
	}
	return b.String()
}

func orUnchecked(s archconform.Status) archconform.Status {
	if s == "" {
		return archconform.Unchecked
	}
	return s
}

func shortCommit(c string) string {
	if len(c) > 12 {
		return c[:12]
	}
	return c
}
