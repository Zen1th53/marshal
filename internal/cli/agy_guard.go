package cli

import (
	"flag"
	"io"
	"os"

	"github.com/Zen1th53/marshal/internal/app"
)

// maxAgyGuardInput is far more than a tool call. A longer one is refused.
const maxAgyGuardInput = 64 << 20

// isAgyGuard reports whether args are `mcp agy-guard …`, the hook that agy runs
// before each tool of a conversation in Marshal. Like the states hook it is
// answered first in Execute and opens no store.
func isAgyGuard(args []string) bool {
	return len(args) >= 2 && args[0] == "mcp" && args[1] == "agy-guard"
}

// runAgyGuard answers one tool call. A failure ends with an error and no words:
// the command in the hooks file then says no.
func runAgyGuard(args []string, stdin io.Reader, stdout io.Writer) (code int) {
	defer func() {
		if recover() != nil {
			code = 1
		}
	}()
	flags := flag.NewFlagSet("mcp agy-guard", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	root := flags.String("project", "", "")
	dir := flags.String("dir", "", "")
	flags.Int("owner-pid", 0, "") // read by Marshal, to find a file that was left behind
	if flags.Parse(args[2:]) != nil {
		return 1
	}
	payload, err := io.ReadAll(io.LimitReader(stdin, maxAgyGuardInput+1))
	if err != nil || len(payload) > maxAgyGuardInput {
		return 1
	}
	if _, err := io.WriteString(stdout, app.AgyGuardAnswer(*root, *dir, os.Getenv(app.AgyGuardRoleVar), os.Getenv(app.AgyGuardToolsVar), payload)+"\n"); err != nil {
		return 1
	}
	return 0
}
