package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/archconform"
	"github.com/Zen1th53/marshal/internal/archtree"
	"github.com/Zen1th53/marshal/internal/store"
)

func runAccuracy(args []string) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command("python3", append([]string{"tools/archbench/accuracy.py", self}, args...)...)
	cmd.Env = append(os.Environ(), "PYTHONDONTWRITEBYTECODE=1")
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}

// Only the diagnostic side calls Marshal internals. The reference graphs never
// use this command, the architecture contract, or Marshal's extraction.
func accuracyEvidence(repo, contractPath string) error {
	ctx := context.Background()
	contract, err := readContract(contractPath)
	if err != nil {
		return err
	}
	tree, err := archtree.WorkingTree(ctx, repo)
	if err != nil {
		return err
	}
	x, err := archconform.Extract(tree, archconform.ExtractOptions{Names: true})
	if err != nil {
		return err
	}
	// Remove the allow-lists from this diagnostic copy so the check lists
	// evidence for each observed edge. The measured draft is never changed.
	for i := range contract.Components {
		contract.Components[i].Dependencies = nil
	}
	report, err := archconform.CheckExtraction(contract, x)
	if err != nil {
		return err
	}
	out := struct {
		Report archconform.Report   `json:"report"`
		Scope  map[string]string    `json:"excluded"`
		Files  map[string]*dumpFile `json:"files"`
	}{report, map[string]string{}, map[string]*dumpFile{}}
	snap := x.Snapshot()
	for _, file := range snap.Files() {
		if reason := snap.Scope().Excluded(file); reason != "" {
			out.Scope[file] = reason
		}
		if facts := x.Files[file]; facts != nil {
			out.Files[file] = &dumpFile{Language: facts.Language, Read: facts.Read, Problem: facts.Problem, Sites: facts.Imports}
		}
	}
	return json.NewEncoder(os.Stdout).Encode(out)
}

// Bootstrap normally schedules a knowledge index that neither command reads.
// Use the same deferred initialization as the first-start screen.
func accuracyBootstrap(repo string) error {
	_, err := app.BootstrapWithOptions(context.Background(), repo, app.BootstrapOptions{DeferKnowledgeIndex: true})
	return err
}

func accuracyAccept(repo string) error {
	ctx := context.Background()
	root, err := filepath.Abs(repo)
	if err != nil {
		return err
	}
	rt, err := app.OpenWithOptions(ctx, root, app.Options{KnowledgeReadOnly: true})
	if err != nil {
		return err
	}
	defer rt.Close()
	// Mirror the acceptance used by the release's integration tests for
	// a registered structure draft in an isolated benchmark project.
	if _, _, err := rt.RecordProjectContractOperatorInstruction(ctx, "archbench", "structure",
		"browser:archbench", store.BrowserAcceptanceInstruction, time.Now().UTC()); err != nil {
		return err
	}
	applied, err := rt.ApplyOwnerAcceptedProjectContract(ctx)
	if err != nil {
		return err
	}
	if !applied {
		return fmt.Errorf("registered draft was not activated")
	}
	_, digest := rt.AcceptedArchitecture(ctx)
	if digest == "" {
		return fmt.Errorf("no accepted architecture after review")
	}
	fmt.Println(digest)
	return nil
}
