package session

import (
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// Server is a tool server that the engine starts and talks to over its pipes.
type Server struct {
	Name    string
	Command string   // an absolute path, or a name that is found in PATH
	Args    []string //
	Env     []string // NAME=value
}

// The forms of the protocol. Its lists are never null.
type (
	mcpServer struct {
		Name    string        `json:"name"`
		Command string        `json:"command"`
		Args    []string      `json:"args"`
		Env     []mcpVariable `json:"env"`
	}
	mcpVariable struct {
		Name  string `json:"name"`
		Value string `json:"value"`
	}
)

// reachable are the servers whose command is there. notes has a sentence for
// each of the others, which the engine is not told of.
func reachable(servers []Server) (found []mcpServer, notes []string) {
	found = []mcpServer{}
	for _, server := range servers {
		path, err := exec.LookPath(server.Command)
		if err != nil || !filepath.IsAbs(path) { // the engine works in another folder
			notes = append(notes, "The tools of "+first(oneLine(server.Name, 80), "a tool server")+" are not available.")
			continue
		}
		one := mcpServer{Name: server.Name, Command: path, Args: append([]string{}, server.Args...), Env: []mcpVariable{}}
		for _, entry := range server.Env {
			name, value, _ := strings.Cut(entry, "=")
			one.Env = append(one.Env, mcpVariable{name, value})
		}
		found = append(found, one)
	}
	return found, notes
}

// Notes are sentences for the user about what the open session goes without.
func (s *Session) Notes() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	notes := slices.Concat(s.absent, s.notes)
	if s.readOnlyCodex() {
		notes = append(notes, "In Read-only, Codex needs your approval to edit files. It may decline a change without asking.")
	}
	return notes
}
