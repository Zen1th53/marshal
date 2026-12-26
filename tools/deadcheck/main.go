// Command deadcheck refuses functions that the joined program can never reach.
//
// Usage: go run ./tools/deadcheck
//
// It runs in the module folder and asks the dead-code tool of the Go project, at a fixed
// version, about the program for macOS and for Linux. What is unreachable on purpose stands
// in unreachable.txt with its reason. The first run fetches the tool.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
)

const (
	tool    = "golang.org/x/tools/cmd/deadcode@v0.54.0"
	program = "./cmd/marshal"
	allowed = "unreachable.txt"
)

// systems are those that Marshal is built for.
var systems = []string{"darwin", "linux"}

func main() {
	problems, err := look()
	if err != nil {
		fmt.Fprintln(os.Stderr, "deadcheck:", err)
		os.Exit(2)
	}
	for _, p := range problems {
		fmt.Println(p)
	}
	if len(problems) > 0 {
		fmt.Fprintf(os.Stderr, "deadcheck: %d problem(s); remove what nothing reaches, or give its reason in %s\n", len(problems), allowed)
		os.Exit(1)
	}
	fmt.Println("deadcheck: ok")
}

func look() ([]string, error) {
	module, err := exec.Command("go", "list", "-m").Output()
	if err != nil {
		return nil, fmt.Errorf("the name of the module: %w", err)
	}
	list, err := os.ReadFile(allowed)
	if err != nil {
		return nil, err
	}
	allow, err := readAllowed(string(list))
	if err != nil {
		return nil, err
	}
	found, failed := make([][]function, len(systems)), make([]error, len(systems))
	var asked sync.WaitGroup
	for i, system := range systems {
		asked.Go(func() { found[i], failed[i] = unreachable(system, strings.TrimSpace(string(module))) })
	}
	asked.Wait()
	bySystem := map[string][]function{}
	for i, system := range systems {
		if failed[i] != nil {
			return nil, fmt.Errorf("the dead-code tool for %s: %w", system, failed[i])
		}
		bySystem[system] = found[i]
	}
	return judge(onEvery(bySystem, isBuilt), allow), nil
}

// unreachable asks the tool about the program for one system. The tool itself is built for
// this computer: only its run gets the other system.
func unreachable(system, module string) ([]function, error) {
	cmd := exec.Command("go", "run", "-exec", "env GOOS="+system+" CGO_ENABLED=0", tool, "-json", program)
	var says strings.Builder
	cmd.Stderr = &says
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("%w\n%s", err, says.String())
	}
	var packages []struct {
		Path  string
		Funcs []struct {
			Name     string
			Position struct {
				File string
				Line int
			}
		}
	}
	if err := json.Unmarshal(out, &packages); err != nil {
		return nil, err
	}
	var all []function
	for _, p := range packages {
		for _, f := range p.Funcs {
			all = append(all, function{strings.TrimPrefix(p.Path, module+"/"), f.Name, f.Position.File, f.Position.Line})
		}
	}
	return all, nil
}
