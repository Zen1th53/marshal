package driver

import (
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/redaction"
)

type denialList []string

var agyPermissionHint = regexp.MustCompile(`a tool required the "([^"\r\n]+)" permission`)
var agyDeniedPath = regexp.MustCompile(`permission check failed for [^ ]+ "([^"\r\n]+)"`)
var privateCommandArgument = regexp.MustCompile(`(?:^|\s)(?:--user|-u|--header|-H)(?:=|\s)|://[^/\s]+@`)

func (d *denialList) agyHints(stderr string) {
	for _, match := range agyPermissionHint.FindAllStringSubmatch(stderr, -1) {
		d.add(match[1], "")
	}
}

func field(input map[string]any, names ...string) string {
	for _, key := range names {
		if v, ok := input[key].(string); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// Result summaries and stderr can repeat a more specific step denial.
func (d *denialList) add(tool, detail string) {
	switch tool {
	case "run_command", "RunCommand":
		tool = "Bash"
	case "ReadFile":
		tool = "read_file"
	case "WriteFile":
		tool = "write_file"
	case "ListDir":
		tool = "list_dir"
	}
	if name, ok := strings.CutPrefix(tool, "mcp__"); ok {
		tool = "MCP " + strings.Replace(name, "__", "/", 1)
	} else if name, ok := strings.CutPrefix(tool, "mcp_"); ok {
		tool = "MCP " + strings.Replace(name, "_", "/", 1)
	}
	tool = redaction.Private(strings.Join(strings.Fields(tool), " "))
	if tool == "" {
		return
	}
	if strings.HasPrefix(tool, "MCP ") {
		detail = ""
	}
	if tool == "WebFetch" || tool == "web_fetch" {
		// Query strings and fragments can contain signed or private values.
		if u, err := url.Parse(detail); err == nil && u.Host != "" {
			u.User, u.RawQuery, u.Fragment, u.ForceQuery = nil, "", "", false
			detail = u.String()
		} else {
			detail = ""
		}
	}
	if tool == "Bash" {
		detail = strings.Join(strings.Fields(detail), " ")
		if privateCommandArgument.MatchString(detail) {
			detail = marshal.DisplayDeniedCommand(detail, "")
		}
	}
	entry := tool
	if detail != "" {
		entry += ": " + redaction.Private(strings.NewReplacer("\r", " ", "\n", " ").Replace(detail))
	}
	for i, old := range *d {
		if old == entry || detail == "" && strings.HasPrefix(old, tool+": ") {
			return
		}
		if old == tool {
			(*d)[i] = entry
			return
		}
	}
	*d = append(*d, entry)
}

func claudePermissionDenials(stream []byte, _ bool, _ string) []string {
	var out denialList
	eachJSON(stream, func(event map[string]any) {
		if event["type"] != "result" {
			return
		}
		items, _ := event["permission_denials"].([]any)
		for _, item := range items {
			denial, _ := item.(map[string]any)
			input, _ := denial["tool_input"].(map[string]any)
			out.add(field(denial, "tool_name"), field(input, "command", "file_path", "path", "url", "query", "pattern", "notebook_path"))
		}
	})
	return out
}

func agyPermissionDenials(stream []byte, _ bool) []string {
	var out denialList
	eachJSON(stream, out.agyEvent)
	return out
}

func deniedDetail(input map[string]any) string {
	return field(input, "CommandLine", "AbsolutePath", "TargetFile", "DirectoryPath", "FilePath", "Path", "path", "file_path", "command", "url", "URL", "Query", "detail")
}

func (d *denialList) agyEvent(event map[string]any) {
	result, _ := event["result"].(map[string]any)
	for _, src := range []map[string]any{event, result} {
		items, _ := src["denied_actions"].([]any)
		for _, item := range items {
			if name, ok := item.(string); ok {
				d.add(name, "")
				continue
			}
			action, _ := item.(map[string]any)
			d.add(field(action, "tool_name", "name", "action", "type"), deniedDetail(action))
		}
	}
	step, _ := event["step_update"].(map[string]any)
	if step["state"] != "ERROR" {
		return
	}
	info, _ := step["tool_info"].(map[string]any)
	failure, _ := info["error"].(map[string]any)
	msg := field(failure, "message")
	lower := strings.ToLower(msg)
	if !slices.ContainsFunc([]string{"denied permission", "auto-denied", "permission check failed", "permission denied"}, func(s string) bool { return strings.Contains(lower, s) }) {
		return
	}
	name := field(step, "tool_name")
	if name == "" {
		name = field(info, "name")
	}
	params, _ := info["parameters"].(map[string]any)
	detail := deniedDetail(params)
	if detail == "" {
		if m := agyDeniedPath.FindStringSubmatch(msg); m != nil {
			detail = m[1]
		}
	}
	d.add(name, detail)
}
