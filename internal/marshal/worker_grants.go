package marshal

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/adapter/provider"
)

// AgySettingsPath resolves the owner settings through the provider registry.
func AgySettingsPath() (string, error) {
	dir, _, err := provider.Must("agy").StateDir(nil)
	return filepath.Join(dir, "settings.json"), err
}

// WorkerReadDirError carries only the refusal written for the owner, never
// the underlying filesystem error or the resolved path.
type WorkerReadDirError struct{ reason string }

func (e *WorkerReadDirError) Error() string { return e.reason }

// WorkerGrants validates both when the owner saves a list and when a build
// starts. A directory may have disappeared or changed targets in between.
func WorkerGrants(raw string, dirs bool) ([]string, error) {
	if (dirs || !strings.ContainsAny(raw, "\r\n")) && (strings.TrimSpace(raw) == "" || strings.TrimSpace(raw) == `""`) {
		return nil, nil
	}
	var entries []string
	for _, part := range strings.Split(raw, ",") {
		p := strings.TrimSpace(part)
		if dirs {
			if p == "" {
				return nil, &WorkerReadDirError{"worker-read-dirs: empty entry. Give each folder as its own entry, separated by commas."}
			}
			d, err := workerReadDir(p)
			if err != nil {
				return nil, &WorkerReadDirError{err.Error()}
			}
			p = d
		} else {
			for _, op := range []string{"&&", "||", ";", "&", "|", "<", ">", "`", "$(", "*", "?", "\n", "\r"} {
				if strings.Contains(part, op) {
					return nil, fmt.Errorf("worker-allow-commands: %q contains %q. Give each program as its own entry, separated by commas.", DisplayWorkerGrant(p), op)
				}
			}
			if p == "" {
				return nil, fmt.Errorf("worker-allow-commands: empty entry. Give each program as its own entry, separated by commas.")
			}
			program := strings.Map(func(r rune) rune {
				if r == '\'' || r == '"' || r == '\\' {
					return -1
				}
				return r
			}, strings.Fields(p)[0])
			name := filepath.Base(program)
			if slices.Contains(rootCommandNames, name) {
				// The store refuses them in the same words.
				return nil, fmt.Errorf("worker-allow-commands cannot use %s. Marshal never uses sudo; run that command yourself.", name)
			}
			switch name {
			case "sh", "bash", "zsh", "rm":
				return nil, fmt.Errorf("worker-allow-commands: %q cannot be granted to workers.", DisplayWorkerGrant(p))
			}
		}
		entries = append(entries, p)
	}
	return entries, nil
}

func DisplayWorkerGrant(p string) string {
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		if p == home {
			return "~"
		}
		return strings.ReplaceAll(p, home+"/", "~/")
	}
	return p
}

func workerReadDir(p string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("worker-read-dirs: cannot locate the home folder")
	}
	shown := strings.NewReplacer("\r", `\r`, "\n", `\n`).Replace(DisplayWorkerGrant(p))
	refused := fmt.Errorf("worker-read-dirs: %s holds credentials or Marshal's own state and cannot be granted to workers.", shown)
	missing := fmt.Errorf("worker-read-dirs: %s is not a folder.", shown)
	if p == "~" || strings.HasPrefix(p, "~/") {
		p = home + p[1:]
	}
	if !filepath.IsAbs(p) {
		return "", missing
	}
	if strings.Contains(p, "..") {
		return "", fmt.Errorf(`worker-read-dirs: %s must be a full path without "..".`, shown)
	}
	p = filepath.Clean(p)
	// Check both the requested spelling and the resolved target, including
	// protected parents that may not exist yet.
	// macOS commonly resolves alternate case spellings to the same directory.
	fold := func(path string) string {
		if runtime.GOOS == "darwin" {
			return strings.ToLower(path)
		}
		return path
	}
	check := func(dir, base string) error {
		dir, base = fold(dir), fold(base)
		if dir == base {
			return fmt.Errorf("worker-read-dirs: the home folder itself cannot be granted; name the folder inside it.")
		}
		if dir == "/" || strings.Contains(dir+"/", "/.marshal/") || strings.HasPrefix(dir, base+"/.codex") {
			return refused
		}
		for _, name := range []string{".ssh", ".claude", ".gemini", ".config/opencode", ".local/share/opencode"} {
			protected := filepath.Join(base, name)
			if strings.HasPrefix(dir+"/", protected+"/") || strings.HasPrefix(protected+"/", dir+"/") {
				return refused
			}
		}
		return nil
	}
	if err := check(p, home); err != nil {
		return "", err
	}
	dir, err := filepath.EvalSymlinks(p)
	if err != nil {
		return "", missing
	}
	realHome, err := filepath.EvalSymlinks(home)
	if err != nil {
		return "", refused
	}
	if err := check(dir, realHome); err != nil {
		return "", err
	}
	if strings.ContainsAny(dir, "*?[]{}()\\\r\n") {
		return "", refused
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return "", missing
	}
	err = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if fold(d.Name()) == ".marshal" && (d.IsDir() || d.Type()&fs.ModeSymlink != 0) {
			return refused
		}
		return nil
	})
	if err != nil {
		return "", refused
	}
	return dir, nil
}
