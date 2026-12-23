package tui

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/constitution"
	"github.com/Zen1th53/marshal/internal/nativehistory"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/usage"
	"github.com/Zen1th53/marshal/internal/workerlaunch"
)

func resumeArgsForProvider(provider, sessionID string) []string {
	switch provider {
	case "codex":
		if sessionID != "" {
			return []string{"resume", sessionID}
		}
		return nil
	case "claude":
		if sessionID != "" {
			return []string{"--resume", sessionID}
		}
		return nil
	case "opencode":
		if sessionID != "" {
			return []string{"session", "resume", sessionID}
		}
		return nil
	case "antigravity", "agy":
		if sessionID != "" {
			return []string{"--conversation", sessionID}
		}
		return []string{"resume"}
	default:
		if sessionID != "" {
			return []string{"resume", sessionID}
		}
		return []string{"resume"}
	}
}

// chatBinding pins restart to the conversation observed for this project.
type chatBinding struct {
	// Launch identity detects a broker from a previous TUI; scope pins the
	// binding to the exact project and, in files of earlier versions, to the
	// tmux session and pane it ran in.
	MCPLaunchID string `json:"mcp_launch_id,omitempty"`
	// Conversation is the Marshal host's own ID of the conversation. An attached
	// terminal follows it, and a new host continues it.
	Conversation    string          `json:"conversation,omitempty"`
	Project         string          `json:"project,omitempty"`
	TmuxSession     string          `json:"tmux_session,omitempty"`
	PaneID          string          `json:"pane_id,omitempty"`
	Namespace       string          `json:"state_namespace,omitempty"`
	HistoryBaseline []string        `json:"history_baseline"`
	Provider        string          `json:"provider"`
	Binary          string          `json:"binary"`
	Args            []string        `json:"args"`
	Env             []string        `json:"env"`
	CodexHomeID     string          `json:"codex_home_id,omitempty"`
	SessionID       string          `json:"session_id"`
	HistoryPath     string          `json:"history_path,omitempty"`
	RunID           string          `json:"run_id"`
	Confinement     chatConfinement `json:"confinement,omitempty"`
	// Sessions keeps the last conversation of every provider the Marshal
	// ran on, by provider: switching the Marshal back to a provider resumes
	// its own conversation instead of starting a blank one.
	Sessions map[string]chatProviderSession `json:"sessions,omitempty"`
	// Chosen is the provider's session that the owner picked from the list of
	// conversations. The next start continues exactly this one or fails; it
	// never begins a new conversation instead.
	Chosen string `json:"chosen,omitempty"`
	// Earlier is the conversation that an earlier version left. saveChatBinding
	// keeps it, so no writer can lose its name.
	Earlier *earlierChat `json:"earlier,omitempty"`
}

// chatProviderSession is one provider's Marshal conversation.
type chatProviderSession struct {
	SessionID      string          `json:"session_id"`
	HistoryPath    string          `json:"history_path,omitempty"`
	Confinement    chatConfinement `json:"confinement,omitempty"`
	ManualProtocol string          `json:"manual_protocol,omitempty"`
	CodexHomeID    string          `json:"codex_home_id,omitempty"`
}

type chatConfinement string

const (
	chatFree     chatConfinement = "provider"
	chatConfined chatConfinement = "marshal"
)

func chatLaunchConfinement(policy marshalChatPolicy, provider string, args []string) chatConfinement {
	if policy.ManualFree && !marshalChatArgsConfined(provider, args) {
		return chatFree
	}
	return chatConfined
}

func (b chatBinding) hasProviderPermissions(provider string) bool {
	return canonicalNeutralProvider(b.Provider) == canonicalNeutralProvider(provider) &&
		b.Confinement == chatFree && !marshalChatArgsConfined(provider, b.Args)
}

func (b chatBinding) chatBindingCurrent(provider string, policy marshalChatPolicy) bool {
	if !policy.ManualFree {
		return !editionExtreme || b.Confinement != chatFree
	}
	// The rules for Codex change with nearly every version. That is no reason to
	// drop the conversation the owner had when this version took over, as long as
	// it was given the rules of its own version.
	return b.hasProviderPermissions(provider) &&
		(canonicalNeutralProvider(provider) != "codex" || manualCodexProtocol(b.Args) != "" || b.withoutJournal() && codexHadManualRules(b.Args))
}

// plannerSessionFor keeps a Codex resume attached to its original home.
func (b chatBinding) plannerSessionFor(provider, root, home string, policy marshalChatPolicy) (id, history string) {
	if b.Chosen != "" && b.Chosen == b.SessionID && canonicalNeutralProvider(b.Provider) == canonicalNeutralProvider(provider) {
		return b.SessionID, b.HistoryPath
	}
	id, history = b.sessionFor(provider, policy)
	if b.withoutJournal() && id == b.SessionID && canonicalNeutralProvider(provider) == "claude" && claudeDeleted(root, id) {
		return "", ""
	}
	if id == "" || canonicalNeutralProvider(provider) != "codex" {
		return id, history
	}
	prior := b.CodexHomeID
	if canonicalNeutralProvider(b.Provider) != "codex" {
		prior = b.Sessions["codex"].CodexHomeID
	} else if prior == "" {
		prior = usage.CodexHomeID(codexHomeFromEnv(root, b.Env))
	}
	if prior != "" && prior != usage.CodexHomeID(home) {
		return "", ""
	}
	if history == "" {
		return id, ""
	}
	if home == "" {
		return "", ""
	}
	dir := filepath.Join(home, "sessions")
	if !filepath.IsAbs(history) {
		if prior == "" {
			return "", ""
		}
		history = filepath.Join(dir, history)
	}
	if relativeChatHistory(dir, history) == "" {
		return "", ""
	}
	if prior != "" {
		if _, err := os.Stat(history); err != nil {
			return "", ""
		}
	}
	return id, history
}

func relativeChatHistory(dir, history string) string {
	rel, err := filepath.Rel(dir, history)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return ""
	}
	return rel
}

// sessionFor is the conversation a Marshal chat on provider resumes: the
// binding's own when it is that provider's, else the one provider last had,
// while its history is still on disk (a conversation the provider no longer
// keeps would fail to resume, so the chat starts fresh with a handoff).
func (b chatBinding) sessionFor(provider string, policy marshalChatPolicy) (id, history string) {
	want := canonicalNeutralProvider(provider)
	// Codex can resume without emitting updated developer instructions.
	// A launch with an older Manual protocol needs a fresh conversation.
	checkBriefing := want == "codex" && policy.ManualFree
	if canonicalNeutralProvider(b.Provider) == want {
		if !b.chatBindingCurrent(provider, policy) {
			return "", ""
		}
		return b.SessionID, b.HistoryPath
	}
	prev, ok := b.Sessions[want]
	if !ok || prev.SessionID == "" || editionExtreme && policy.ManualFree != (prev.Confinement == chatFree) {
		return "", ""
	}
	if checkBriefing {
		protocol, err := constitution.ManualPlanningProtocol()
		if err != nil || prev.ManualProtocol != fmt.Sprintf("%x", sha256.Sum256([]byte(protocol))) {
			return "", ""
		}
	}
	if prev.HistoryPath != "" {
		if want != "codex" || filepath.IsAbs(prev.HistoryPath) {
			if _, err := os.Stat(prev.HistoryPath); err != nil {
				return "", ""
			}
		}
	} else if want != "opencode" {
		// OpenCode keeps sessions in its own store and --session opens
		// one by ID; the other CLIs are resumed only from a known file.
		return "", ""
	}
	return prev.SessionID, prev.HistoryPath
}

// codexHadManualRules reports a launch with the Manual rules of any version.
func codexHadManualRules(args []string) bool {
	return slices.ContainsFunc(args, func(arg string) bool {
		return strings.HasPrefix(arg, "developer_instructions=") && constitution.HoldsManualPlanningProtocol(arg)
	})
}

func manualCodexProtocol(args []string) string {
	protocol, err := constitution.ManualPlanningProtocol()
	if err != nil || !slices.ContainsFunc(args, func(arg string) bool {
		return strings.HasPrefix(arg, "developer_instructions=") && strings.Contains(arg, protocol)
	}) {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(protocol)))
}

func saveChatBinding(root string, binding chatBinding) error {
	binding.Namespace = statepath.DirName
	if canonicalNeutralProvider(binding.Provider) == "codex" {
		home := codexHomeFromEnv(root, binding.Env)
		if home != "" {
			binding.CodexHomeID = usage.CodexHomeID(home)
			if filepath.IsAbs(binding.HistoryPath) {
				binding.HistoryPath = relativeChatHistory(filepath.Join(home, "sessions"), binding.HistoryPath)
			}
		}
	}
	binding.Env = slices.DeleteFunc(slices.Clone(binding.Env), func(entry string) bool {
		return strings.HasPrefix(entry, "CODEX_HOME=")
	})
	if err := statepath.CheckPath(root, statepath.Path(root, "tmux-chat.json")); err != nil {
		return err
	}
	// Every provider's last conversation is kept across saves: a binding
	// built for the current provider carries only its own.
	before := loadChatBinding(root)
	binding.Earlier = before.earlierAfter(binding)
	sessions := map[string]chatProviderSession{}
	for k, v := range before.Sessions {
		sessions[k] = v
	}
	for k, v := range binding.Sessions {
		sessions[k] = v
	}
	if p := canonicalNeutralProvider(binding.Provider); p != "" && binding.SessionID != "" {
		saved := chatProviderSession{SessionID: binding.SessionID, HistoryPath: binding.HistoryPath, Confinement: binding.Confinement, CodexHomeID: binding.CodexHomeID}
		if p == "codex" && binding.Confinement == chatFree {
			saved.ManualProtocol = manualCodexProtocol(binding.Args)
		}
		sessions[p] = saved
	}
	binding.Sessions = nil
	if len(sessions) > 0 {
		binding.Sessions = sessions
	}
	data, err := json.Marshal(binding)
	if err != nil {
		return err
	}
	dir := statepath.Path(root)
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".tmux-chat-")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, err = file.Write(data)
	if err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err := os.Rename(file.Name(), filepath.Join(dir, "tmux-chat.json")); err != nil {
		return err
	}
	return nil
}

func (w *Workspace) chatHistoryWatch(root, provider, binary, home string) *nativeHistoryWatch {
	var watch *nativeHistoryWatch
	switch provider {
	case "opencode":
		watch = newOpenCodeHistoryWatch(binary, root)
	case "antigravity", "agy":
		watch, _ = newAntigravityHistoryWatch(root)
	default:
		history, _ := nativehistory.HistoryDir(nativehistory.Provider(provider), root)
		if provider == "codex" && home != "" {
			history = filepath.Join(home, "sessions")
		}
		watch = newNativeHistoryWatch(history, root)
		watch.claude = provider == "claude"
		if !workerlaunch.OSConfinement && provider == "codex" {
			watch.codexAdditionalCWD = statepath.Path(watch.root, "marshal")
		}
	}
	if watch == nil {
		watch = newNativeHistoryWatch("", root)
	}
	return watch
}
