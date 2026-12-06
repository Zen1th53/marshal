package cli

import (
	"context"
	"flag"
	"fmt"
	"strings"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/archconform"
	"github.com/Zen1th53/marshal/internal/model"
)

// allowedUses collects --allow from:to flags.
type allowedUses []archconform.Pair

func (a *allowedUses) String() string { return fmt.Sprint([]archconform.Pair(*a)) }

func (a *allowedUses) Set(v string) error {
	from, to, ok := strings.Cut(v, ":")
	if !ok || from == "" || to == "" {
		return fmt.Errorf("write --allow as from:to, the two part identifiers")
	}
	*a = append(*a, archconform.Pair{From: from, To: to})
	return nil
}

// architectureSync writes the next revision of the accepted architecture
// from the code with no model: it prints what the revision changes, or
// with --register makes it the pending architecture for the owner's Accept.
func (c *command) architectureSync(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("architecture sync", flag.ContinueOnError)
	flags.SetOutput(c.stderr)
	var allow allowedUses
	flags.Var(&allow, "allow", "allow a new use in this revision, as from:to (repeatable)")
	register := flags.Bool("register", false, "make the revision the pending architecture")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("%w: unexpected architecture sync arguments", model.ErrInvalid)
	}
	root, err := c.projectRoot(ctx)
	if err != nil {
		return err
	}
	// Like the check, the revision never takes lifecycle ownership.
	rt, err := app.OpenWithOptions(ctx, root, app.Options{ClientOnly: true, KnowledgeReadOnly: true})
	if err != nil {
		return err
	}
	defer rt.Close()
	var revision app.GeneratedRevision
	if *register {
		revision, err = rt.RegisterProjectGeneratedRevision(ctx, allow)
	} else {
		revision, err = rt.ProjectGeneratedRevision(ctx, "", allow)
	}
	if err != nil {
		return err
	}
	return c.print(revision, architectureSyncText(revision, *register))
}

// architectureSyncText is the generated revision for a terminal.
func architectureSyncText(r app.GeneratedRevision, register bool) string {
	var b strings.Builder
	list := func(title string, items []string) {
		if len(items) == 0 {
			return
		}
		fmt.Fprintf(&b, "%s: %d\n", title, len(items))
		for i, item := range items {
			if i == architectureShown {
				fmt.Fprintf(&b, "  and %d more\n", len(items)-architectureShown)
				break
			}
			fmt.Fprintf(&b, "  %s\n", item)
		}
	}
	pairs := func(in []archconform.Pair) []string {
		out := make([]string, len(in))
		for i, p := range in {
			out[i] = p.From + " → " + p.To
		}
		return out
	}
	switch {
	case !r.Changed && len(r.NewUses) == 0:
		return "The accepted architecture already says what the code does. There is no revision to accept."
	case !r.Changed:
		b.WriteString("The accepted architecture says what the code does, except for the new uses below. A revision is written once you decide them.\n")
	default:
		fmt.Fprintf(&b, "Revision %d of the architecture, written from the code with no model.\n", r.Contract.Revision)
		b.WriteString("Grouping, names and texts are the accepted ones; dependencies and counts are what the code has.\n")
	}
	if r.Adopted {
		b.WriteString("The accepted architecture was a legacy one: this revision holds it to the exact rules, with the dependencies the code has.\n")
	}
	list("Dependencies no import uses any more (dropped)", pairs(r.Dropped))
	list("Planned dependencies the code now has", pairs(r.Built))
	list("New dependencies you allowed", pairs(r.Allowed))
	list("Parts with no source left (removed)", r.Removed)
	list("Declared paths that match no file (dropped)", r.DroppedPaths)
	var proposed []string
	for _, p := range r.Proposed {
		proposed = append(proposed, fmt.Sprintf("%s  %s (%d files)", p.ID, p.Path, p.Files))
	}
	list("Parts added for source no part owned", proposed)
	var counts []string
	for _, n := range r.Counts {
		counts = append(counts, fmt.Sprintf("%s: %d source files, was %d", n.Part, n.Now, n.Was))
	}
	list("Source-file counts", counts)
	list("Sentences that need review", r.NeedsReview)
	if r.NewMemory > 0 {
		fmt.Fprintf(&b, "Memory entries added since the last Accept, kept as context only: %d\n", r.NewMemory)
	}
	if len(r.NewUses) > 0 {
		fmt.Fprintf(&b, "New uses the accepted architecture does not allow: %d. Marshal does not decide these.\n", len(r.NewUses))
		for i, use := range r.NewUses {
			if i == architectureShown {
				fmt.Fprintf(&b, "  and %d more\n", len(r.NewUses)-architectureShown)
				break
			}
			fmt.Fprintf(&b, "  %s → %s\n", use.From, use.To)
			for j, site := range use.Sites {
				if j == 3 {
					fmt.Fprintf(&b, "      and %d more import sites\n", len(use.Sites)-3)
					break
				}
				only := ""
				if site.Constraint != "" {
					only = " (only in builds with " + site.Constraint + ")"
				}
				fmt.Fprintf(&b, "      %s:%d imports %s%s\n", site.File, site.Line, site.Import, only)
			}
		}
		b.WriteString("  Allow one in this revision with --allow from:to, or return the change to the worker.\n")
	}
	list("Submit would refuse this revision", r.Problems)
	fmt.Fprintf(&b, "Checked against the same files: %s, %d failed rule(s).\n", r.Status, r.Failures)
	if len(r.Unknown) > 0 {
		fmt.Fprintf(&b, "Undecided rules: %d\n", len(r.Unknown))
		for i, f := range r.Unknown {
			if i == architectureShown {
				fmt.Fprintf(&b, "  and %d more\n", len(r.Unknown)-architectureShown)
				break
			}
			fmt.Fprintf(&b, "  - %s\n", f)
		}
	}
	switch {
	case r.Registered:
		b.WriteString("Registered as the pending architecture: open the architecture to review and accept it.")
	case register && len(r.NewUses) > 0:
		b.WriteString("Not registered: decide the new uses first.")
	case register && len(r.Problems) > 0:
		b.WriteString("Not registered: submit would refuse it.")
	case register && !r.Changed:
		b.WriteString("Not registered: nothing changed.")
	case register:
		b.WriteString("Not registered: another architecture is already waiting for you.")
	default:
		b.WriteString("Printed only. Pass --register to make it the pending architecture.")
	}
	return b.String()
}
