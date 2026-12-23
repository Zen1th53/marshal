// acp-standin plays the world around the two adapters in a box without a
// network and without a sign-in: the registry, npm, node, the vendors' own
// programs and the adapters themselves. A folder, the kit, says what each of
// them does. internal/chattransport/acp/acptest/README.md describes it.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/Zen1th53/marshal/internal/chattransport/acp/acptest"
)

const usage = `acp-standin new DIR             make a kit: DIR/bin goes on PATH, DIR/kit.json says what happens
acp-standin serve DIR [ADDR]    serve the registry; the first line it prints is the address
acp-standin scenarios [NAME]    list the scenarios, or print one
acp-standin check FILE          read a scenario and say what is wrong with it
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	code, err := run(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr)
	stop()
	if err != nil {
		_, _ = fmt.Fprintln(os.Stderr, "acp-standin:", err)
		code = max(code, 1)
	}
	os.Exit(code)
}

func run(ctx context.Context, args []string, in io.Reader, out, diagnostics io.Writer) (int, error) {
	if len(args) == 0 {
		_, _ = io.WriteString(diagnostics, usage)
		return 2, nil
	}
	name, rest := args[0], args[1:]
	switch name {
	case "new":
		if len(rest) != 1 {
			return 2, errors.New("new needs the folder of the kit")
		}
		return 0, newKit(rest[0])
	case "serve":
		if len(rest) < 1 || len(rest) > 2 {
			return 2, errors.New("serve needs the folder of the kit")
		}
		k, err := openKit(rest[0])
		if err != nil {
			return 1, err
		}
		address := "127.0.0.1:0"
		if len(rest) == 2 {
			address = rest[1]
		}
		return 0, serve(ctx, k, address, out)
	case "scenarios":
		if len(rest) == 1 {
			raw, err := acptest.Source(rest[0])
			_, _ = out.Write(raw)
			return 0, err
		}
		for _, name := range acptest.Names() {
			s, err := acptest.Named(name)
			if err != nil {
				return 1, err
			}
			_, _ = fmt.Fprintf(out, "%-32s %s\n", name, s.About)
		}
		return 0, nil
	case "check":
		if len(rest) != 1 {
			return 2, errors.New("check needs a file")
		}
		raw, err := os.ReadFile(rest[0])
		if err == nil {
			_, err = acptest.Read(raw)
		}
		return 0, err
	case "child":
		return child(ctx, rest, in), nil
	case "as": // as KIT NAME ARGS...: how the scripts in the kit's bin call it
		if len(rest) < 2 {
			return 2, errors.New("as needs a kit and a name")
		}
		k, err := openKit(rest[0])
		if err != nil {
			return 1, err
		}
		k.record("called", map[string]any{"program": rest[1], "args": rest[2:], "pid": os.Getpid()})
		switch rest[1] {
		case "npm":
			return npm(ctx, k, rest[2:], out, diagnostics)
		case "node":
			return node(ctx, k, rest[2:], in, out, diagnostics)
		case "claude", "codex":
			return vendor(k, rest[1], rest[2:], out)
		}
		return 2, fmt.Errorf("the kit has no program named %q", rest[1])
	}
	_, _ = io.WriteString(diagnostics, usage)
	return 2, nil
}

// node answers for its version and runs the entry file of an installed adapter.
func node(ctx context.Context, k *kit, args []string, in io.Reader, out, diagnostics io.Writer) (int, error) {
	switch {
	case len(args) == 1 && (args[0] == "--version" || args[0] == "-v"):
		_, _ = fmt.Fprintln(out, k.Node)
		return 0, nil
	case len(args) == 2 && args[0] == "-p" && args[1] == "process.execPath":
		_, _ = fmt.Fprintln(out, filepath.Join(k.dir, "bin", "node"))
		return 0, nil
	case len(args) == 0 || args[0][0] == '-':
		return 9, fmt.Errorf("this node only runs an adapter; it was called with %q", args)
	}
	return adapter(ctx, k, args[0], args[1:], in, out, diagnostics)
}

// vendor answers for the version of claude or codex. Everything else goes to
// the program that the kit names, if it names one.
func vendor(k *kit, name string, args []string, out io.Writer) (int, error) {
	v := k.Vendors[name]
	if len(args) == 1 && (args[0] == "--version" || args[0] == "-v") {
		text := v.Version + " (Claude Code)"
		if name == "codex" {
			text = "codex-cli " + v.Version
		}
		_, _ = fmt.Fprintln(out, text)
		return 0, nil
	}
	if v.Run == "" {
		return 1, fmt.Errorf("this %s only says its version; kit.json can name a program for the rest", name)
	}
	return 1, syscall.Exec(v.Run, append([]string{v.Run}, args...), os.Environ())
}
