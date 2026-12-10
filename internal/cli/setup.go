package cli

import (
	"context"
	"fmt"
	"strings"

	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/startup"
)

// setup reports readiness, and then offers to carry out the blocking steps it
// just reported. `setup status` keeps the old behaviour of reporting only, and
// so does any run whose output is not going to a terminal: nothing here acts
// without an answer from the user.
func (c *command) setup(ctx context.Context, args []string) error {
	report := true
	if len(args) > 0 {
		if args[0] != "status" {
			return fmt.Errorf("%w: unknown setup subcommand %s", model.ErrInvalid, args[0])
		}
		report = false
	}
	assessment := startup.Assess(ctx, startup.NewSystemProber(), c.startupEnvironment())

	if c.json {
		return c.print(assessment, "")
	}

	fmt.Fprint(c.stdout, renderAssessment(assessment))
	if !report {
		return nil
	}

	// One step changes what the next one is, so the assessment offering is
	// re-run rather than reused, and what is printed at the end is what the
	// final one found.
	after := c.offerSetupFixes(ctx, assessment)
	if after.Phase != assessment.Phase || len(after.Blocking()) != len(assessment.Blocking()) {
		fmt.Fprint(c.stdout, "\n"+renderAssessment(after))
	}
	return nil
}

// renderAssessment writes readiness as text: every check, what is available,
// and what still blocks work.
func renderAssessment(assessment startup.Assessment) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Readiness: %s\n\n", assessment.Phase)
	for _, check := range assessment.Checks {
		fmt.Fprintf(&b, "  [%-15s] %-24s %s\n", check.Status, check.ID, check.Summary)
		if check.Impact != "" && !check.Status.Healthy() && check.Status != startup.StatusOptional {
			fmt.Fprintf(&b, "  %-18s%-24s %s\n", "", "", check.Impact)
		}
	}

	// What is unavailable is stated positively rather than left for the user
	// to infer from a list of statuses.
	fmt.Fprintf(&b, "\nAvailable: %s\n", joinCapabilities(assessment.Capabilities))
	if blocking := assessment.Blocking(); len(blocking) > 0 {
		b.WriteString("\nWork cannot run until these are resolved:\n")
		for _, check := range blocking {
			fmt.Fprintf(&b, "  - %s\n", check.Summary)
			if check.Remedy != "" && check.Remedy != check.Summary {
				fmt.Fprintf(&b, "    %s\n", check.Remedy)
			}
		}
	}
	return b.String()
}

func joinCapabilities(capabilities []startup.Capability) string {
	if len(capabilities) == 0 {
		return "nothing"
	}
	names := make([]string, 0, len(capabilities))
	for _, capability := range capabilities {
		names = append(names, string(capability))
	}
	return strings.Join(names, ", ")
}
