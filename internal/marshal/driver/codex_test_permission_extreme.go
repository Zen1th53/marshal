//go:build !governed

package driver

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/Zen1th53/marshal/internal/marshal"
)

const codexTestHomePrefix = ".marshal-codex-test-"

var codexAuthUpdate sync.Mutex

// Codex loads exec-policy files at startup. Give this worker a private rules
// directory while keeping the existing home entries available via symlinks.
// The rule disappears with the launch and cannot affect another Codex worker.
func codexWorkerTestEnvironment(req Request, env []string) ([]string, func() error, error) {
	words, err := marshal.ParseWorkerTestPrefix(req.WorkerTestCommand)
	if err != nil {
		return nil, nil, err
	}
	if len(words) == 0 {
		return env, func() error { return nil }, nil
	}
	var userHome string
	for _, entry := range slices.Backward(env) {
		if value, ok := strings.CutPrefix(entry, "HOME="); ok && value != "" {
			userHome = value
			break
		}
	}
	if userHome == "" {
		userHome, err = os.UserHomeDir()
		if err != nil && strings.HasPrefix(words[0], "~/") {
			return nil, nil, err
		}
	}
	var home string
	for _, entry := range slices.Backward(env) {
		if value, ok := strings.CutPrefix(entry, "CODEX_HOME="); ok {
			home = value
			break
		}
	}
	if home == "" {
		userHome, err := os.UserHomeDir()
		if err != nil {
			return nil, nil, err
		}
		home = filepath.Join(userHome, ".codex")
	}
	if !filepath.IsAbs(home) {
		home = filepath.Join(req.Worktree, home)
	}
	if err := os.MkdirAll(home, 0700); err != nil {
		return nil, nil, err
	}
	// Keep the private home on the account's filesystem so auth can be
	// moved back atomically without opening or copying credentials.
	session, err := os.MkdirTemp(home, codexTestHomePrefix)
	if err != nil {
		return nil, nil, err
	}
	if err := writeCodexWorkerTestRules(home, session, words, userHome); err != nil {
		_ = os.RemoveAll(session)
		return nil, nil, err
	}
	cleanup := func() error {
		if err := preserveCodexWorkerAuth(home, session); err != nil {
			return fmt.Errorf("preserve refreshed Codex auth (private home retained): %w", err)
		}
		return os.RemoveAll(session)
	}
	env = slices.DeleteFunc(slices.Clone(env), func(entry string) bool { return strings.HasPrefix(entry, "CODEX_HOME=") })
	return append(env, "CODEX_HOME="+session), cleanup, nil
}

func preserveCodexWorkerAuth(home, session string) error {
	workerAuth := filepath.Join(session, "auth.json")
	refreshed, err := os.Lstat(workerAuth)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	// The original symlink survives unless Codex replaced it with a file.
	if !refreshed.Mode().IsRegular() {
		return nil
	}
	codexAuthUpdate.Lock()
	defer codexAuthUpdate.Unlock()
	accountAuth := filepath.Join(home, "auth.json")
	current, err := os.Stat(accountAuth)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	// Several workers can finish out of order. Keep a later refresh.
	if err == nil && current.ModTime().After(refreshed.ModTime()) {
		return nil
	}
	return os.Rename(workerAuth, accountAuth)
}

func writeCodexWorkerTestRules(home, session string, words []string, userHome string) error {
	rules := filepath.Join(session, "rules")
	if err := os.Mkdir(rules, 0700); err != nil {
		return err
	}
	if err := linkCodexHomeEntries(home, session, "rules"); err != nil {
		return err
	}
	if err := copyCodexRules(filepath.Join(home, "rules"), rules); err != nil {
		return err
	}
	f, err := os.CreateTemp(rules, "marshal-test-*.rules")
	if err != nil {
		return err
	}
	programs := marshal.WorkerTestExecutables(words[0], userHome)
	if len(programs) == 0 {
		programs = []string{words[0]}
	}
	for _, program := range programs {
		words[0] = program
		pattern, _ := json.Marshal(words)
		if _, err := f.WriteString("prefix_rule(pattern = " + string(pattern) + ", decision = \"allow\")\n"); err != nil {
			return errors.Join(err, f.Close())
		}
	}
	// The strictest matching rule wins in Codex, so this holds over the rules
	// above and over the owner's own.
	pattern, _ := json.Marshal([][]string{marshal.RootCommandPrograms()})
	if _, err := fmt.Fprintf(f, "prefix_rule(pattern = %s, decision = \"forbidden\", justification = %q)\n", pattern, marshal.RootCommandRefusal); err != nil {
		return errors.Join(err, f.Close())
	}
	return f.Close()
}

func linkCodexHomeEntries(source, target, skip string) error {
	entries, err := os.ReadDir(source)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		if name != skip && !strings.HasPrefix(name, codexTestHomePrefix) {
			if err := os.Symlink(filepath.Join(source, name), filepath.Join(target, name)); err != nil {
				return err
			}
		}
	}
	return nil
}

// Codex loads regular .rules files and skips symbolic links.
func copyCodexRules(source, target string) error {
	entries, err := os.ReadDir(source)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		if !entry.Type().IsRegular() || filepath.Ext(name) != ".rules" {
			continue
		}
		data, err := os.ReadFile(filepath.Join(source, name))
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(target, name), data, 0600); err != nil {
			return err
		}
	}
	return nil
}
