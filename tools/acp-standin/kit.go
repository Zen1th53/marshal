package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/Zen1th53/marshal/internal/chattransport/acp/acptest"
)

// kit is what kit.json says. It is read at every call, so a change counts from
// the next call on.
type kit struct {
	dir string

	// Network "down" makes npm fail and the registry unreachable.
	Network  string   `json:"network"`
	Registry registry `json:"registry"`
	NPM      npmSays  `json:"npm"`
	Node     string   `json:"node"` // what node --version prints
	// Vendors are claude and codex themselves.
	Vendors  map[string]vendorSays `json:"vendors"`
	Adapters map[string]published  `json:"adapters"`
}

type registry struct {
	Answer string `json:"answer"` // "", error, broken, huge, silent
}

type npmSays struct {
	// Mode is "" for a good install, fail, hang (nothing written), half (some
	// files, then it hangs), wrong-version or no-entry.
	Mode    string `json:"mode"`
	Seconds int    `json:"seconds"` // how long an install takes
}

type vendorSays struct {
	Version string `json:"version"`
	Run     string `json:"run"` // the program that gets every other call
}

// published is one adapter: the version the registry names, and what each
// version that npm knows does. The value is the name of a scenario or a file
// in the kit that ends in .json.
type published struct {
	Registry string            `json:"registry"`
	Versions map[string]string `json:"versions"`
}

var registryIDs = map[string]string{acptest.Claude: "claude-acp", acptest.Codex: "codex-acp"}

func newKit(dir string) error {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(filepath.Join(dir, "kit.json")); err == nil {
		return fmt.Errorf("%s is a kit already", dir)
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	k := kit{Network: "up", Node: "v22.20.0",
		Vendors:  map[string]vendorSays{"claude": {Version: "2.1.341"}, "codex": {Version: "0.179.0"}},
		Adapters: map[string]published{}}
	for name := range registryIDs {
		_, version, err := acptest.Package(name)
		if err != nil {
			return err
		}
		k.Adapters[name] = published{Registry: version, Versions: map[string]string{version: "plain"}}
	}
	if err := os.MkdirAll(filepath.Join(dir, "bin"), 0o755); err != nil {
		return err
	}
	// The kit has a copy of its own, so that it does not depend on where this
	// program was built. The scripts name the folder: a kit cannot be moved.
	program := filepath.Join(dir, "acp-standin")
	if err := copyProgram(self, program); err != nil {
		return err
	}
	for _, name := range []string{"npm", "node", "claude", "codex"} {
		script := "#!/bin/sh\nexec " + quote(program) + " as " + quote(dir) + " " + name + ` "$@"` + "\n"
		if err := os.WriteFile(filepath.Join(dir, "bin", name), []byte(script), 0o755); err != nil {
			return err
		}
	}
	raw, err := json.MarshalIndent(k, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "kit.json"), append(raw, '\n'), 0o644)
}

func quote(text string) string { return "'" + strings.ReplaceAll(text, "'", `'\''`) + "'" }

func copyProgram(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	return errors.Join(err, out.Close())
}

func openKit(dir string) (*kit, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(filepath.Join(dir, "kit.json"))
	if err != nil {
		return nil, err
	}
	k := &kit{dir: dir}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(k); err != nil {
		return nil, fmt.Errorf("kit.json: %w", err)
	}
	for _, c := range []struct {
		what, is string
		allowed  string
	}{
		{"network", k.Network, "|up|down|"},
		{"registry.answer", k.Registry.Answer, "||error|broken|huge|silent|"},
		{"npm.mode", k.NPM.Mode, "||fail|hang|half|wrong-version|no-entry|"},
	} {
		if !strings.Contains(c.allowed, "|"+c.is+"|") {
			return nil, fmt.Errorf("kit.json: %s cannot be %q", c.what, c.is)
		}
	}
	return k, nil
}

// scenario is what this version of an adapter does.
func (k *kit) scenario(name, version string) (acptest.Scenario, error) {
	value, ok := k.Adapters[name].Versions[version]
	switch {
	case !ok:
		return acptest.Scenario{}, fmt.Errorf("kit.json knows no version %s of %s", version, name)
	case value == "":
		value = "plain"
	case strings.HasSuffix(value, ".json"):
		raw, err := os.ReadFile(filepath.Join(k.dir, value))
		if err != nil {
			return acptest.Scenario{}, err
		}
		return acptest.Read(raw)
	}
	return acptest.Named(value)
}

// record adds a line to the journal of the kit. Many programs write to it at
// one time, and one write is one line.
func (k *kit) record(kind string, data any) {
	raw, err := json.Marshal(data)
	if err != nil {
		return
	}
	k.write(acptest.Entry{At: time.Now(), Kind: kind, Data: raw}, 0)
}

func (k *kit) write(e acptest.Entry, pid int) {
	line, err := json.Marshal(struct {
		acptest.Entry
		PID int `json:"pid,omitempty"`
	}{e, pid})
	if err != nil {
		return
	}
	f, err := os.OpenFile(filepath.Join(k.dir, "journal.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write(append(line, '\n'))
}

// Get and Put keep the sessions of all adapters in the kit.
func (k *kit) Get(key string) ([]byte, bool) {
	raw, err := os.ReadFile(k.kept(key))
	return raw, err == nil
}

func (k *kit) Put(key string, value []byte) {
	path := k.kept(key)
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	part := fmt.Sprintf("%s.%d", path, syscall.Getpid())
	if os.WriteFile(part, value, 0o644) == nil {
		_ = os.Rename(part, path)
	}
}

func (k *kit) kept(key string) string { return filepath.Join(k.dir, "kept", url.QueryEscape(key)) }
