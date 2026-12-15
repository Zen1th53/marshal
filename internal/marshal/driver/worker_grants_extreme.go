//go:build !governed

package driver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/Zen1th53/marshal/internal/marshal"
)

type permissionRules struct {
	Allow []string `json:"allow"`
	Deny  []string `json:"deny,omitempty"`
}

type sessionSettings struct {
	Permissions permissionRules `json:"permissions"`
}

func (p *permissionRules) merge(path string) error {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		var pathErr *os.PathError
		if errors.As(err, &pathErr) {
			return pathErr.Err
		}
		return err
	}
	var settings sessionSettings
	if err := json.Unmarshal(raw, &settings); err != nil {
		return err
	}
	p.Allow = append(p.Allow, settings.Permissions.Allow...)
	p.Deny = append(p.Deny, settings.Permissions.Deny...)
	return nil
}

func uniqueRules(list []string) []string {
	seen := make(map[string]bool, len(list))
	out := list[:0]
	for _, r := range list {
		if !seen[r] {
			seen[r] = true
			out = append(out, r)
		}
	}
	return out
}

func (p permissionRules) args() []string {
	p.Allow = uniqueRules(p.Allow)
	p.Deny = uniqueRules(p.Deny)
	raw, _ := json.Marshal(sessionSettings{Permissions: p})
	return []string{"--settings", string(raw)}
}

var agySettingsWarning sync.Once
var claudeSettingsFiles = []struct {
	name    string
	warning sync.Once
}{
	{name: "settings.json"},
	{name: "settings.local.json"},
}

func agySettings(r Request, allow []string) []string {
	rules := permissionRules{Allow: allow}
	path, err := marshal.AgySettingsPath()
	if err == nil {
		err = rules.merge(path)
	}
	if err != nil && r.RecordActivity != nil {
		agySettingsWarning.Do(func() {
			r.RecordActivity(fmt.Sprintf("agy settings at ~/.gemini/antigravity-cli/settings.json could not be read (%v); agy workers use Marshal's rules only.", err))
		})
	}
	return rules.args()
}

func claudeSettings(r Request, allow []string) []string {
	rules := permissionRules{Allow: allow}
	for _, d := range r.WorkerReadDirs {
		path := "/" + filepath.ToSlash(d) + "/**)"
		rules.Allow = append(rules.Allow, "Read("+path)
		rules.Deny = append(rules.Deny, "Edit("+path, "Write("+path)
	}
	if r.Repository != "" {
		for i := range claudeSettingsFiles {
			file := &claudeSettingsFiles[i]
			if err := rules.merge(filepath.Join(r.Repository, ".claude", file.name)); err != nil && r.RecordActivity != nil {
				file.warning.Do(func() {
					r.RecordActivity(fmt.Sprintf("Claude permissions in .claude/%s could not be read (%v).", file.name, err))
				})
			}
		}
	}
	return rules.args()
}

const unsafeShellPath = " \t\r\n\"'`;&|<>()*?[]{}\\$!"

// WorkerChecks prepares the worker's invocation for each nonliteral check.
// The index refers to the original list, including any literal checks.
func WorkerChecks(ctx context.Context, tree string, checks []marshal.Check) ([]string, string) {
	var scripts []string
	var note strings.Builder
	for i, c := range checks {
		if cmd := strings.TrimSpace(c.Command); cmd == "" || literalCheck(cmd) {
			continue
		}
		name := fmt.Sprintf("marshal-check-%d.sh", i+1)
		path, err := git(ctx, tree, "rev-parse", "--git-path", name)
		path = strings.TrimSuffix(path, "\n")
		if !filepath.IsAbs(path) {
			path = filepath.Join(tree, path)
		}
		if err != nil || !filepath.IsAbs(path) || strings.ContainsAny(path, unsafeShellPath) || writeCheck(path, tree, c.Command) != nil {
			fmt.Fprintf(&note, "Marshal runs this check itself when you hand in; you need not run it: %s.\n", c.Command)
			continue
		}
		if scripts == nil {
			scripts = make([]string, len(checks))
		}
		scripts[i] = "sh " + path
		fmt.Fprintf(&note, "Run the task's check with: %s (it runs: %s).\n", scripts[i], c.Command)
	}
	return scripts, note.String()
}

func writeCheck(path, tree, command string) error {
	// Replace a previous attempt atomically without following a stale symlink.
	f, err := os.CreateTemp(filepath.Dir(path), ".marshal-check-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = fmt.Fprintf(f, "#!/bin/sh\ncd -- '%s' || exit 1\n%s\n", strings.ReplaceAll(tree, "'", "'\\''"), command)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}
