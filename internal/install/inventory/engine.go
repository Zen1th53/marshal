package inventory

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// programs holds the program of each engine known here.
var programs = map[string]string{"Claude Code": "claude", "Codex": "codex", "Antigravity": "agy"}

// engine reads the version of an engine from where it is installed, since no
// engine is started here.
func (c Computer) engine(e Engine) Item {
	if !e.Found {
		return Item{Name: e.Name, Value: notThere, From: searched}
	}
	item := Item{Name: e.Name, Value: notKnown, From: "where it is installed"}
	program := programs[e.Name]
	if program == "" {
		return item
	}
	if path, err := c.Look(program); err == nil {
		if version := onDisk(path, program); version != "" {
			item.Value = version
		}
	}
	return item
}

var whole = regexp.MustCompile(`^[0-9]+(?:\.[0-9]+)+$`)

// onDisk finds the version of a program in the package it belongs to, or in the
// name of its folder, such as claude/versions/2.1.0 or Cellar/codex/0.9.0.
func onDisk(path, program string) string {
	path, err := filepath.EvalSymlinks(path)
	if err != nil {
		return ""
	}
	folder := path
	for range 4 {
		folder = filepath.Dir(folder)
		data, err := os.ReadFile(filepath.Join(folder, "package.json"))
		if err != nil {
			continue
		}
		var pack struct{ Name, Version string }
		if json.Unmarshal(data, &pack) == nil && strings.Contains(pack.Name, program) && whole.MatchString(pack.Version) {
			return pack.Version
		}
		break // it belongs to something else
	}
	parts := strings.Split(filepath.ToSlash(path), "/")
	for i := len(parts) - 1; i > 1; i-- {
		of := parts[i-1]
		if of == "versions" {
			of = parts[i-2]
		}
		if whole.MatchString(parts[i]) && strings.Contains(of, program) {
			return parts[i]
		}
	}
	return ""
}
