package driver

import (
	"encoding/json"
	"errors"
	"os"
)

type permissionRules struct {
	Allow []string `json:"allow,omitempty"`
	Ask   []string `json:"ask,omitempty"`
	Deny  []string `json:"deny,omitempty"`
}

type sessionSettings struct {
	Permissions permissionRules `json:"permissions"`
}

func readPermissionRules(path string) (permissionRules, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return permissionRules{}, nil
	}
	if err != nil {
		var pathErr *os.PathError
		if errors.As(err, &pathErr) {
			return permissionRules{}, pathErr.Err
		}
		return permissionRules{}, err
	}
	var settings sessionSettings
	if err := json.Unmarshal(raw, &settings); err != nil {
		return permissionRules{}, err
	}
	return settings.Permissions, nil
}

func (p *permissionRules) merge(path string) error {
	own, err := readPermissionRules(path)
	if err != nil {
		return err
	}
	p.Allow = append(p.Allow, own.Allow...)
	p.Deny = append(p.Deny, own.Deny...)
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
