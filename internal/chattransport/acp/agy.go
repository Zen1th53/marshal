package acp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/chattransport"
)

const (
	// agyMin is the first agy that speaks the protocol. agyTested is the one
	// whose recorded sessions the tests play. A newer one is used until it
	// fails, not refused for its number.
	agyMin    = "1.5.9"
	agyTested = "1.5.10"

	// agyVersionWait bounds the question for the version. Without an answer
	// the greeting decides.
	agyVersionWait = 30 * time.Second

	// agyRefused is said because agy ends its turn without a word when a
	// request is refused, which would look like an empty answer.
	agyRefused = "You refused; the turn ended."
)

// AgyOptions is what a host decides for a conversation with agy.
type AgyOptions struct {
	// Version is Marshal's version, which agy is told.
	Version string
	// Instructions are added to agy's own instructions in a new session.
	Instructions string
	// MCPServers are the servers agy connects to in every session.
	MCPServers []MCPServer
	// Folders are more folders the agent may work in.
	Folders []string
	// Choices are set in every new process; see Options.Choices.
	Choices []chattransport.Choice
}

// NewAgy returns an unstarted session driver for agy. It is also a
// chattransport.Configurer.
//
// agy asks before every call of a tool, those of Marshal's own server included.
// The driver puts every request on Events and answers none; see AgyToolName.
func NewAgy(o AgyOptions, d chattransport.DriverOptions) (chattransport.SessionDriver, error) {
	options := Options{
		Name: "agy", Command: []string{"acp", "--stdio"}, Version: o.Version,
		MCPServers:  o.MCPServers,
		Folders:     o.Folders,
		KnownResume: true,
		ResumeOnly:  true, // its session/load reports success for any ID
		Choices:     o.Choices,
		Check:       checkAgy,
		Accept:      acceptAgy,
		Plan:        agyPlan,
		Refused:     agyRefused,
	}
	if o.Instructions != "" {
		options.Meta = map[string]any{"antigravity": map[string]any{"systemPrompt": map[string]any{"append": o.Instructions}}}
		options.TakesMeta = agyTakesInstructions
	}
	return New(options, d), nil
}

// checkAgy asks for the version before agy runs: one that is too old does not
// know the command and would end without a greeting.
func checkAgy(ctx context.Context, runner chattransport.Runner, binary string) error {
	ctx, cancel := context.WithTimeout(ctx, agyVersionWait)
	defer cancel()
	out, err := runner.Output(ctx, binary, "--version")
	if err != nil {
		return nil // the greeting names the version too
	}
	return acceptAgy(string(out))
}

// acceptAgy refuses a version that is known to be too old.
func acceptAgy(version string) error {
	version = chattransport.OneLine(version, 80)
	if (chattransport.Range{}).Qualify(version) != nil {
		return nil // not a version, so nothing is known
	}
	if (chattransport.Range{Min: agyMin}).Qualify(version) != nil {
		return fmt.Errorf("version %s is too old: a conversation needs %s or newer (tested with %s). Update it with: agy update", version, agyMin, agyTested)
	}
	return nil
}

// agyTakesInstructions refuses an agy that would silently drop them.
func agyTakesInstructions(meta json.RawMessage) error {
	var in struct {
		Agy struct {
			Prompt struct {
				Append bool `json:"append"`
			} `json:"systemPrompt"`
		} `json:"antigravity"`
	}
	if json.Unmarshal(meta, &in) != nil || !in.Agy.Prompt.Append {
		return errors.New("this version does not take Marshal's instructions. Update it with: agy update")
	}
	return nil
}

func agyPlan(meta json.RawMessage) string {
	var in struct {
		Agy struct {
			Tier struct {
				Name string `json:"name"`
			} `json:"tier"`
		} `json:"antigravity"`
	}
	if json.Unmarshal(meta, &in) != nil {
		return ""
	}
	return in.Agy.Tier.Name
}

// AgyChoices are the choices that mean a model name as `agy models` lists it,
// such as "gemini-4-neon-high". In a session the thinking level at its end is
// an option of its own.
func AgyChoices(model string) []chattransport.Choice {
	model = strings.TrimSpace(model)
	if model == "" {
		return nil
	}
	for _, level := range []string{"low", "medium", "high", "xhigh"} {
		if name, ok := strings.CutSuffix(model, "-"+level); ok && name != "" {
			return []chattransport.Choice{{Option: chattransport.OptionModel, Value: name}, {Option: chattransport.OptionLevel, Value: level}}
		}
	}
	return []chattransport.Choice{{Option: chattransport.OptionModel, Value: model}}
}

// AgyToolName is the PermissionAsk.ToolName of a tool of an MCP server. A host
// that answers for its own tools compares the whole name with each of them: the
// beginning alone also fits a server whose name only starts in the same way.
func AgyToolName(server, tool string) string { return "mcp_" + server + "_" + tool }

// AgyNotReported says in one line what agy does not offer and what these facts
// of a session lack because agy does not report it.
func AgyNotReported(f chattransport.Facts) string {
	missing := []string{"the limits of the account"}
	if f.Account == "" {
		missing = append(missing, "the account")
	}
	if f.Plan == "" {
		missing = append(missing, "the name of its plan")
	}
	if f.Servers == nil {
		missing = append(missing, "the state of its tool servers")
	}
	if f.Steps == nil {
		missing = append(missing, "a to-do list")
	}
	return "agy does not report " + strings.Join(missing, ", ") + ". It does not always send its thinking text, and it does not offer going back to an earlier message."
}
