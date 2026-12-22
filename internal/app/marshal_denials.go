package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/redaction"
)

// Existing runs can predate the project grants. Dispatch also reads the
// current project settings, so a retry must preserve those same entries.
func (s *MarshalService) denialReason(ctx context.Context, task string, h marshal.HandIn, settings marshal.Settings) string {
	if len(h.PermissionDenials) == 0 {
		return ""
	}
	if marshal.ManualSafeguardsOptional && s.Store != nil {
		if saved, err := s.Store.GetMarshalSettings(ctx, s.ProjectID); err == nil {
			settings = saved.Value
		}
	}
	return deniedBuildReason(task, h, settings)
}

// A denial is the build failure only when there is no work to keep.
func deniedBuildReason(task string, h marshal.HandIn, settings marshal.Settings) string {
	if len(h.PermissionDenials) == 0 || !h.Unchanged() && (len(h.FilesTouched) != 0 || strings.TrimSpace(h.Diff) != "") {
		return ""
	}
	provider := marshal.WorkerProviderID(firstNonEmpty(h.Provider, h.Worker))
	if provider == "claude" {
		provider = "Claude"
	}
	if provider == "" {
		provider = "the worker"
	}
	var lines []string
	for i, entry := range h.PermissionDenials {
		if i == 3 {
			lines = append(lines, fmt.Sprintf("and %d more; see the task's details", len(h.PermissionDenials)-i))
			break
		}
		lines = append(lines, deniedToolLine(provider, task, redaction.Private(entry), settings))
	}
	// The worker's own blocking sentence, as for a build that stopped
	// without changes: a long report would push it past the preview.
	reason := workerScopeBlocker(h)
	if reason == "" {
		reason = workerReason(h)
	}
	if reason != "" {
		lines[len(lines)-1] = strings.TrimSuffix(lines[len(lines)-1], ".") + redaction.Private(reason) + "."
	}
	return strings.Join(lines, "\n")
}

func deniedToolLine(provider, task, entry string, settings marshal.Settings) string {
	tool, detail, _ := strings.Cut(entry, ": ")
	verb, key, value := "use", "", ""
	switch tool {
	case "Bash":
		verb = "run"
		key, value = "worker-allow-commands", deniedPrefix(detail)
	case "Read", "read_file", "list_dir", "LS":
		verb = "read"
		folder := filepath.Dir(detail)
		if tool == "list_dir" || tool == "LS" {
			verb = "list"
			folder = filepath.Clean(detail)
		}
		key, value = "worker-read-dirs", folder
	case "Write", "write_file":
		verb = "write"
	case "Edit":
		verb = "edit"
	case "WebFetch", "web_fetch":
		verb = "fetch"
	}
	action := "use " + tool
	if detail != "" {
		action = verb + " " + detail + " (" + tool + ")"
	} else {
		value = ""
	}
	line := provider + " was not allowed to " + action
	if tool == "Bash" && marshal.RunsAsRoot(detail, nil) {
		return line + ". " + marshal.RootCommandRefusal
	}
	if !marshal.ManualSafeguardsOptional {
		return line + ", so it stopped without changes. This edition does not let workers run commands; Marshal runs the checks at hand-in."
	}
	if key == "worker-read-dirs" && value != "" && refusedReadFolder(value) {
		return line + ". Marshal will not grant this folder to workers; put the text into the order instead."
	}
	if key == "worker-allow-commands" {
		if _, err := marshal.WorkerGrants(value, false); err != nil {
			value = ""
		}
	}
	if value == "" {
		return line + ". Marshal cannot allow this for workers; allow it in your " + provider + " settings or put the text into the order."
	}
	existing := settings.WorkerAllowCommands
	if key == "worker-read-dirs" {
		existing = settings.WorkerReadDirs
	}
	return line + ", so it stopped without changes. To allow it: /marshal settings " + key + " " + deniedSetting(existing, value) + ", then /marshal build " + task + "."
}

func deniedSetting(existing, value string) string {
	var values []string
	for _, v := range strings.Split(redaction.Private(existing), ",") {
		if v = strings.TrimSpace(v); v != "" {
			values = append(values, v)
		}
	}
	if !slices.Contains(values, value) {
		values = append(values, value)
	}
	return strings.Join(values, ", ")
}

var deniedWord = regexp.MustCompile(`^[a-zA-Z0-9_./@+~-]+$`)

func deniedPrefix(command string) string {
	words := strings.Fields(command)
	if len(words) == 0 || !deniedWord.MatchString(words[0]) {
		return ""
	}
	if len(words) > 1 && (words[0] == "npx" || words[0] == "composer" || words[0] == "php" && strings.HasPrefix(words[1], "vendor/bin/")) {
		if !deniedWord.MatchString(words[1]) {
			return ""
		}
		return strings.Join(words[:2], " ")
	}
	return words[0]
}

func refusedReadFolder(dir string) bool {
	if dir == "/" || dir == "~" || dir == "." || strings.ContainsAny(dir, ",\r\n") || !filepath.IsAbs(dir) && !strings.HasPrefix(dir, "~/") {
		return true
	}
	if home, err := os.UserHomeDir(); err == nil {
		if home == dir || strings.HasPrefix(home, dir+"/") {
			return true
		}
		path := dir
		if strings.HasPrefix(path, "~/") {
			path = filepath.Join(home, path[2:])
		}
		if _, err := os.Lstat(path); err == nil {
			_, err = marshal.WorkerGrants(dir, true)
			return err != nil
		}
	}
	if strings.HasPrefix(dir, "~/.codex") {
		return true
	}
	for _, part := range strings.Split(dir, "/") {
		switch part {
		case ".ssh", ".marshal", ".claude", ".codex", ".gemini", ".agy", ".antigravity", ".opencode":
			return true
		}
	}
	for _, state := range []string{"~/.config/opencode", "~/.local/share/opencode", "~/.local/state/opencode", "~/.cache/opencode", "~/.config/agy", "~/.config/claude"} {
		if dir == state || strings.HasPrefix(dir, state+"/") || strings.HasPrefix(state, dir+"/") {
			return true
		}
	}
	return false
}
