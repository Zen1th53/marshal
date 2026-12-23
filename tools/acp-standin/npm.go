package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/chattransport/acp/acptest"
)

// npm installs a published adapter. A flag it does not know is an error, so
// that a change of the command is seen.
func npm(ctx context.Context, k *kit, args []string, out, diagnostics io.Writer) (int, error) {
	if len(args) == 1 && (args[0] == "--version" || args[0] == "-v") {
		_, _ = fmt.Fprintln(out, "10.9.3")
		return 0, nil
	}
	fail := func(lines ...string) (int, error) {
		for _, line := range lines {
			_, _ = fmt.Fprintln(diagnostics, "npm error "+line)
		}
		return 1, nil
	}
	if len(args) == 0 || args[0] != "install" {
		return fail(fmt.Sprintf("the stand-in only installs; it was called with %q", args))
	}
	var prefix, wanted string
	for i := 1; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--prefix" && i+1 < len(args):
			i++
			prefix = args[i]
		case strings.HasPrefix(arg, "--prefix="):
			prefix = strings.TrimPrefix(arg, "--prefix=")
		case slices.Contains([]string{"--save-exact", "--omit=optional", "--ignore-scripts", "--no-audit", "--no-fund", "--no-update-notifier", "--loglevel=error",
			"--fetch-retries=2", "--fetch-retry-mintimeout=1000", "--fetch-retry-maxtimeout=2000"}, arg):
		case !strings.HasPrefix(arg, "-") && wanted == "":
			wanted = arg
		default:
			return fail(fmt.Sprintf("the stand-in does not know %q", arg))
		}
	}
	at := strings.LastIndex(wanted, "@")
	if prefix == "" || at <= 0 {
		return fail("the stand-in needs --prefix and name@version")
	}
	pkg, version := wanted[:at], wanted[at+1:]
	if !wait(ctx, time.Duration(k.NPM.Seconds)*time.Second) {
		return 130, nil
	}
	if k.Network == "down" {
		return fail("code ENOTFOUND", "syscall getaddrinfo", "errno ENOTFOUND",
			"network request to https://registry.npmjs.org/"+strings.ReplaceAll(pkg, "/", "%2f")+" failed, reason: getaddrinfo ENOTFOUND registry.npmjs.org",
			"network This is a problem related to network connectivity.")
	}
	name := adapterOf(pkg)
	if name == "" {
		return fail("code E404", "404 Not Found - GET https://registry.npmjs.org/"+pkg+" - Not found")
	}
	if _, ok := k.Adapters[name].Versions[version]; !ok {
		return fail("code ETARGET", "notarget No matching version found for "+wanted+".")
	}
	switch k.NPM.Mode {
	case "fail":
		return fail("code EACCES", "syscall mkdir", "Error: EACCES: permission denied, mkdir '"+prefix+"/node_modules'")
	case "hang":
		wait(ctx, longest)
		return 130, nil
	}
	folder := filepath.Join(prefix, "node_modules", filepath.FromSlash(pkg))
	if err := os.MkdirAll(filepath.Join(folder, "dist"), 0o755); err != nil {
		return 1, err
	}
	installed := version
	if k.NPM.Mode == "wrong-version" {
		installed = "0.0.1"
	}
	bin := pkg[strings.LastIndex(pkg, "/")+1:]
	about := map[string]any{"name": pkg, "version": installed, "type": "module", "bin": map[string]string{bin: "dist/index.js"}}
	if err := writeJSON(filepath.Join(folder, "package.json"), about); err != nil {
		return 1, err
	}
	if k.NPM.Mode == "half" {
		wait(ctx, longest)
		return 130, nil
	}
	if k.NPM.Mode != "no-entry" {
		if err := os.WriteFile(filepath.Join(folder, "dist", "index.js"), []byte(entry(k)), 0o755); err != nil {
			return 1, err
		}
	}
	err := writeJSON(filepath.Join(prefix, "package.json"), map[string]any{"dependencies": map[string]string{pkg: version}})
	k.record("installed", map[string]any{"package": pkg, "version": version, "prefix": prefix})
	_, _ = fmt.Fprintln(out, "\nadded 1 package in 1s")
	return 0, err
}

// entry is the program file of an installed adapter. The kit's own node knows
// it by its folder. A real node runs it as it stands.
func entry(k *kit) string {
	program, _ := json.Marshal(filepath.Join(k.dir, "acp-standin"))
	dir, _ := json.Marshal(k.dir)
	return `#!/usr/bin/env node
import { spawn } from "node:child_process";
import { fileURLToPath } from "node:url";
const args = ["as", ` + string(dir) + `, "node", fileURLToPath(import.meta.url), ...process.argv.slice(2)];
const child = spawn(` + string(program) + `, args, { stdio: "inherit" });
child.on("error", (error) => { console.error(error.message); process.exit(1); });
child.on("exit", (code) => process.exit(code ?? 1));
`
}

func writeJSON(path string, value any) error {
	raw, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(raw, '\n'), 0o644)
}

func adapterOf(pkg string) string {
	for name := range registryIDs {
		if have, _, err := acptest.Package(name); err == nil && have == pkg {
			return name
		}
	}
	return ""
}

func wait(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return true
	case <-ctx.Done():
		return false
	}
}

// readPackage says which adapter an entry file belongs to.
func readPackage(entry string) (name, version string, err error) {
	entry, err = filepath.EvalSymlinks(entry)
	if err != nil {
		return "", "", fmt.Errorf("Cannot find module: %w", err)
	}
	raw, err := os.ReadFile(filepath.Join(filepath.Dir(filepath.Dir(entry)), "package.json"))
	if err != nil {
		return "", "", err
	}
	var about struct{ Name, Version string }
	if err := json.Unmarshal(raw, &about); err != nil {
		return "", "", err
	}
	if name = adapterOf(about.Name); name == "" {
		return "", "", errors.New(entry + " is not the entry file of an adapter")
	}
	return name, about.Version, nil
}
