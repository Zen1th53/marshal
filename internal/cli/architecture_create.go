package cli

import (
	"context"
	"flag"
	"fmt"
	"strings"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/model"
)

// architectureCreate drafts the architecture from the code with no model:
// it prints the draft, or with --register makes it the pending architecture
// when none is accepted or waiting.
func (c *command) architectureCreate(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("architecture create", flag.ContinueOnError)
	flags.SetOutput(c.stderr)
	register := flags.Bool("register", false, "make the draft the pending architecture when none is accepted or waiting")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("%w: unexpected architecture create arguments", model.ErrInvalid)
	}
	root, err := c.projectRoot(ctx)
	if err != nil {
		return err
	}
	// Like the check, the draft never takes lifecycle ownership.
	rt, err := app.OpenWithOptions(ctx, root, app.Options{ClientOnly: true, KnowledgeReadOnly: true})
	if err != nil {
		return err
	}
	defer rt.Close()
	var draft app.StructureDraft
	if *register {
		draft, err = rt.RegisterProjectStructureDraft(ctx)
	} else {
		draft, err = rt.ProjectStructureDraft(ctx, "")
	}
	if err != nil {
		return err
	}
	return c.print(draft, architectureDraftText(draft, *register))
}

// architectureDraftText is the structure-only draft for a terminal.
func architectureDraftText(d app.StructureDraft, register bool) string {
	if d.Digest == "" {
		return "An architecture is already accepted or waiting for you, so no draft was registered. Run it without --register to see the draft."
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Structure-only architecture draft: %d parts, drafted from the code with no model (%d bytes).\n", d.Parts, d.Bytes)
	b.WriteString("Parts are directories, dependencies are the imports the code has, and no part is described yet.\n")
	if text := d.Grouping.Text(); text != "" {
		b.WriteString(text + ".\n")
	}
	fmt.Fprintf(&b, "Checked against the same files: %s.\n", d.Status)
	width := 0
	for _, v := range d.Contract.Components {
		width = max(width, len(v.ID))
	}
	for _, v := range d.Contract.Components {
		uses := ""
		if len(v.Dependencies) > 0 {
			uses = "  uses " + strings.Join(v.Dependencies, ", ")
		}
		fmt.Fprintf(&b, "  %-*s  %s (%d files)%s\n", width, v.ID, strings.Join(v.Paths, " "), v.SourceFiles, uses)
	}
	switch {
	case d.Registered:
		b.WriteString("Registered as the pending architecture: open the architecture to review it. You can accept it as structure only, or ask the Marshal to name and describe the parts first.")
	case register:
		b.WriteString("Not registered.")
	default:
		b.WriteString("Printed only. Pass --register to make it the pending architecture when none is accepted or waiting.")
	}
	return b.String()
}
