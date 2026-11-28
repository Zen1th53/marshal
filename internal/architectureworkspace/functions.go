package architectureworkspace

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Capability describes inventory evidence, independently of a finding's lifecycle.
type Capability struct {
	ID        string `yaml:"id" json:"id"`
	Name      string `yaml:"name" json:"title"`
	Status    string `yaml:"status" json:"status"`
	Component string `yaml:"component" json:"component"`
}

func FunctionStatus(status string) string {
	switch status {
	case "works", "partial", "stub", "dead", "unknown":
		return status
	}
	return "unknown"
}

// LoadFunctions uses only explicit inventory ownership; missing owners use root.
func LoadFunctions(root string, s *Snapshot) error {
	raw, err := os.ReadFile(filepath.Join(root, "docs", "features.yaml"))
	if err != nil {
		return err
	}
	var inventory struct {
		Features []Capability `yaml:"features"`
	}
	if err = yaml.Unmarshal(raw, &inventory); err != nil {
		return err
	}
	owners := map[string]bool{}
	for _, layout := range s.Layouts {
		for _, node := range layout.Nodes {
			owners[node.ID] = true
		}
	}
	s.Functions = map[string][]Capability{}
	for _, f := range inventory.Features {
		f.Status = FunctionStatus(f.Status)
		if !owners[f.Component] {
			f.Component = ""
		}
		s.Functions[f.Component] = append(s.Functions[f.Component], f)
	}
	return nil
}

// FindingList is a deterministic read-only representation for terminal clients.
func FindingList(s Snapshot) string {
	groups := map[string][]Finding{}
	for area, items := range s.Areas {
		groups[area] = append(groups[area], items...)
	}
	seen := map[string]bool{}
	for _, items := range groups {
		for _, f := range items {
			seen[f.ID] = true
		}
	}
	for _, items := range s.Findings {
		for _, f := range items {
			if !seen[f.ID] {
				groups[""] = append(groups[""], f)
				seen[f.ID] = true
			}
		}
	}
	keys := []string{}
	for key := range groups {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var out strings.Builder
	for _, key := range keys {
		label := key
		if label == "" {
			label = "Whole contract"
		}
		fmt.Fprintln(&out, label)
		sortFindings(groups[key])
		listed := map[string]bool{}
		for _, f := range groups[key] {
			if listed[f.ID] {
				continue
			}
			listed[f.ID] = true
			status := f.Status
			if f.Stale {
				status = "stale · " + status
			}
			fmt.Fprintf(&out, "  [%s / %s] %s — %s\n", f.Severity, status, f.Title, f.Evidence)
		}
	}
	if out.Len() == 0 {
		return "No architecture findings. " + s.Notice
	}
	return out.String()
}
