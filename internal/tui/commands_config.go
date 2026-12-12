package tui

import "strings"

// Validate advertised configuration syntax before looking up a dependency or
// performing a side effect. Malformed input must never become a default action.
func configCommandUsage(parts []string) string {
	cmd, args := strings.ToLower(parts[0]), parts[1:]
	sub := ""
	if len(args) > 0 {
		sub = strings.ToLower(args[0])
	}
	valid, usage := true, ""
	switch cmd {
	case "/policy":
		usage = "/policy [network|sandbox|capability|scope|write|audit]"
		valid = len(args) == 0 || len(args) == 1 && oneOf(sub, "network", "sandbox", "capability", "scope", "write", "audit")
	case "/doctor":
		usage = "/doctor [--verbose|codex|provider]"
		valid = len(args) == 0 || len(args) == 1 && oneOf(sub, "codex", "provider", "--verbose", "-v")
	case "/provider", "/providers":
		usage = "/provider [status|use <name>|check <name> [model]|config <name>] (credentials must stay in the provider's own login flow)"
		valid = len(args) == 0 || sub == "status" && len(args) == 1 || sub == "use" && len(args) <= 2 || sub == "check" && (len(args) == 2 || len(args) == 3) || sub == "config" && len(args) >= 2 // The handler explicitly refuses inline credentials.
	case "/harness":
		usage = "/harness [probe|status|verify <provider> [model]|verify-native agy [model]|select <role> <harness>]"
		valid = len(args) == 0 || oneOf(sub, "probe", "status") && len(args) == 1 || sub == "select" && len(args) == 3 || oneOf(sub, "verify", "verify-native") && (len(args) == 2 || len(args) == 3)
	case "/model":
		usage = modelUsage
		switch sub {
		case "", "show":
			valid = len(args) <= 1
		case "list":
			valid = len(args) == 1 || len(args) == 2 && canonicalNeutralProvider(args[1]) != ""
		case "select":
			valid = len(args) == 3
		case "effort":
			valid = len(args) == 2
		default:
			valid = len(args) == 1 || canonicalNeutralProvider(sub) != "" && len(args) == 3
		}
	case "/effort":
		usage = "/effort [minimal|low|medium|high|xhigh|max|ultra|default] (an alias of /model effort <level>)"
		valid = len(args) == 0 || len(args) == 1 && oneOf(sub, "minimal", "low", "medium", "high", "xhigh", "max", "ultra", "default")
	case "/backup":
		usage = "/backup [create|restore <backup_path> [confirm <digest>]]"
		valid = len(args) == 0 || sub == "create" && len(args) == 1 || sub == "restore" && (len(args) == 2 || len(args) == 4 && strings.EqualFold(args[2], "confirm")) && args[1] != ""
	case "/alignment":
		usage = "/alignment [scope|violations|blast|deletions|status] | /alignment resolve run:<run>/<task>#<n> <acknowledged|goal-amendment-needed> <reason>"
		valid = len(args) == 0 || sub == "resolve" && len(args) >= 4 || len(args) == 1 && oneOf(sub, "scope", "violations", "blast", "deletions", "status")
	case "/features":
		usage = "/features [list|enable <feature>|disable <feature>]"
		valid = len(args) == 0 || sub == "list" && len(args) == 1 || oneOf(sub, "enable", "disable") && len(args) == 2
	case "/search":
		usage = "/search [on|off]"
		valid = len(args) == 0 || len(args) == 1 && oneOf(sub, "on", "off", "enable", "disable", "true", "false")
	case "/store":
		usage = "/store [check quick|check full|counts] (full can take long; 5s timeout)"
		valid = len(args) == 0 || len(args) == 1 && sub == "counts" || len(args) == 2 && sub == "check" && oneOf(strings.ToLower(args[1]), "quick", "full")
	case "/models", "/login", "/logout":
		usage, valid = cmd+" [codex|claude|opencode|agy]", len(args) <= 1
		if cmd == "/models" {
			usage += " (an alias of /model list)"
		}
	case "/export":
		usage, valid = cmd, len(args) == 0
	}
	if !valid {
		return "Usage: " + usage
	}
	return ""
}

func oneOf(value string, options ...string) bool {
	for _, option := range options {
		if value == option {
			return true
		}
	}
	return false
}

const configStoreUnavailable = msgNoProjectData

const modelUsage = "/model [show|list [provider]|<provider> <model> <effort>|effort <level>|select <provider> <model>|<model_slug>] (/models and /effort are aliases)"
