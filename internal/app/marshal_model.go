package app

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/adapter"
	providerspec "github.com/Zen1th53/marshal/internal/adapter/provider"
	"github.com/Zen1th53/marshal/internal/adapter/providers"
	"github.com/Zen1th53/marshal/internal/constitution"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/marshal/driver/acpworker"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/opencodecli"
	"github.com/Zen1th53/marshal/internal/plan"
	"github.com/Zen1th53/marshal/internal/processgroup"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/projectcontext"
	"github.com/Zen1th53/marshal/internal/projectid"
	"github.com/Zen1th53/marshal/internal/projectknowledge"
	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/verification"
	"github.com/Zen1th53/marshal/internal/worker"
	"github.com/Zen1th53/marshal/internal/workerenv"
	"github.com/Zen1th53/marshal/internal/workerlaunch"
)

// MarshalCLI runs one structured, noninteractive model turn at a time.
type MarshalCLI struct {
	manualPlanning             bool // owner-scoped read-only planning turn
	taskWorkers                *manualTaskWorkers
	designReview               bool // runtime-owned pre-approval read-only critique
	ProjectContext             func(context.Context, string, string) (string, error)
	runtime                    *Runtime
	service                    *MarshalService
	requiredTurnPreparation    *requiredMarshalTurnPreparation
	requiredTurnCapture        *requiredMarshalTurnCapture
	requiredArchitectureTarget *requiredArchitectureTurnTarget
	requiredGoalSession        string
	Provider                   string
	Binary                     string
	Dir                        string
	ProjectID                  string
	ConversationID             string
	AllowedModes               []marshal.WorkerMode
	AllowNativeException       bool
	ConfigureKnowledgeMCP      func(context.Context, string, string, []string, []string) ([]string, []string, func(), error)
	// TurnModel is the surface's model choice for a turn (see
	// MarshalService.TurnModel).
	TurnModel          func(ctx context.Context, provider string) string
	beforeReviewLaunch func(context.Context) error
	roleModel          string
	// boundary is why the last turn's engine could not use its own tools
	// inside the governed boundary, or "".
	boundary string
}

func (m *MarshalCLI) MarshalConversationID() string {
	if m == nil {
		return ""
	}
	return m.ConversationID
}
func (m *MarshalCLI) SetMarshalConversationID(id string) {
	if m != nil {
		m.ConversationID = id
	}
}

const marshalDraftSchema = `{"type":"object","additionalProperties":false,"properties":{"tasks":{"type":"array","items":{"type":"object","additionalProperties":false,"properties":{"id":{"type":"string"},"title":{"type":"string"},"criteria":{"type":"array","items":{"type":"string"}},"paths":{"type":"array","items":{"type":"string"}},"depends_on":{"type":"array","items":{"type":"string"}},"documents_or_tests":{"type":"array","items":{"type":"string"}},"components":{"type":"array","items":{"type":"string"}},"worker":{"type":"string"},"model":{"type":"string"},"effort":{"type":"string"},"mode":{"type":"string","enum":["native","governed"]},"type":{"type":"string","enum":["change","inspection","verification"]},"checks":{"type":"array","items":{"type":"object","additionalProperties":false,"properties":{"command":{"type":"string"},"criteria":{"type":"array","items":{"type":"string"}}},"required":["command","criteria"]}},"instructions":{"type":"string"},"expected_output":{"type":"string"},"control":{"type":"string","enum":["strict","free"]}},"required":["id","title","criteria","paths","depends_on","documents_or_tests","components","worker","model","effort","mode","type","checks","instructions","expected_output","control"]}}},"required":["tasks"]}`
const marshalReviewSchema = `{"type":"object","additionalProperties":false,"properties":{"ArchitectureVerdict":{"type":"string"},"ArchitectureMismatches":{"type":"array","items":{"type":"string"}},"Verdict":{"type":"string","enum":["accept","return","reassign","escalate"]},"Reviewer":{"type":"string"},"Blockers":{"type":"array","items":{"type":"object","additionalProperties":false,"properties":{"Kind":{"type":"string","enum":["criterion","check","requirement","safety"]},"Subject":{"type":"string"},"Reason":{"type":"string"},"EvidenceRef":{"type":"string"}},"required":["Kind","Subject","Reason","EvidenceRef"]}},"Notes":{"type":"array","items":{"type":"string"}},"Reasons":{"type":"array","items":{"type":"string"}},"EvidenceRefs":{"type":"array","items":{"type":"string"}},"BrokenCheck":{"type":"string"},"CheckEvidenceOnly":{"type":"boolean"},"MissingTask":{"type":"string"},"MissingPath":{"type":"string"}},"required":["ArchitectureVerdict","ArchitectureMismatches","Verdict","Reviewer","Blockers","Notes","Reasons","EvidenceRefs","BrokenCheck","CheckEvidenceOnly","MissingTask","MissingPath"]}`
const marshalVerifySchema = `{"type":"object","additionalProperties":false,"properties":{"head":{"type":"string"},"verdict":{"type":"string","enum":["pass","fail"]},"findings":{"type":"array","items":{"type":"string"}}},"required":["head","verdict","findings"]}`

const marshalPermissionSchema = `{"type":"object","additionalProperties":false,"properties":{"action":{"type":"string","enum":["decide"]},"id":{"type":"string"},"allow":{"type":"boolean"},"reason":{"type":"string"}},"required":["action","id","allow","reason"]}`

// marshalKnowledgeRecallNote replaces observed project knowledge that does not
// fit one Marshal request. The knowledge is unchanged and still current; the
// Marshal reads it through its MARSHAL MCP tools.
const marshalKnowledgeRecallNote = "PROJECT KNOWLEDGE (current observations): not inlined because this request is large. Read it through the MARSHAL MCP tools (project_context, memory_recall) before relying on project facts it does not state."

// marshalKnowledgeOversizedNote replaces observed project knowledge whose
// documentation is too large to assemble at all (its budget error). The
// project_context tool hits the same budget, so it names the smaller reads.
const marshalKnowledgeOversizedNote = "PROJECT KNOWLEDGE (current observations): not included because the project's documentation is larger than one context packet. Where MARSHAL MCP tools are available, read the parts you need with project_overview, project_search and memory_recall before relying on project facts it does not state."

// marshalKnowledgeIndexingNote stands in for project knowledge while the
// first index is being built, with its progress.
func marshalKnowledgeIndexingNote(err error) string {
	return "PROJECT KNOWLEDGE (current observations): not included yet: " + err.Error() + ". Where MARSHAL MCP tools are available, read the parts you need with project_overview and project_search once indexing finishes; read the files themselves meanwhile."
}

// marshalRoleTurnMarker opens every noninteractive Marshal role turn
// (planning, review, verification, permission decisions). The provider
// records the turn in its own session history in the project folder; the
// marker lets continuation capture decline that session deterministically
// instead of proposing it to the Marshal as a memory candidate.
const marshalRoleTurnMarker = "[MARSHAL noninteractive role turn: runtime-owned, not session memory]\n"

// marshalRoleTurnAgyPreamble opens Antigravity role turns, which precede the
// marker with their own instruction.
const marshalRoleTurnAgyPreamble = "This is a noninteractive Marshal role turn. "

func (m *MarshalCLI) turn(ctx context.Context, prompt, schema string, out any) error {
	return m.turnWithReviewPages(ctx, prompt, schema, out, "")
}

func (m *MarshalCLI) turnKnowledge(ctx context.Context, prompt, schema string) (string, error) {
	knowledge := ""
	if m.ProjectContext != nil && schema != marshalPermissionSchema {
		var err error
		knowledge, err = m.ProjectContext(ctx, m.Dir, prompt)
		if errors.Is(err, projectknowledge.ErrContextBudget) {
			// Observed project knowledge is not mandatory context: a docs
			// folder too large for one packet never fails the turn.
			knowledge, err = marshalKnowledgeOversizedNote, nil
		} else if errors.Is(err, ErrKnowledgeIndexing) {
			// Nor does a first index still being built.
			knowledge, err = marshalKnowledgeIndexingNote(err), nil
		}
		if err != nil {
			return "", fmt.Errorf("Marshal project knowledge: %w", err)
		}
	}
	return knowledge, nil
}

func (m *MarshalCLI) turnWithReviewPages(ctx context.Context, prompt, schema string, out any, reviewDir string) error {
	if m == nil {
		return errors.New("Marshal CLI is unavailable")
	}
	if m.manualPlanning && m.service != nil && m.service.Store != nil {
		settings, err := m.service.Store.GetMarshalSettings(ctx, m.service.ProjectID)
		if err != nil {
			return err
		}
		if !settings.Value.ProviderEnabled(m.Provider) {
			return &ProviderDisabledError{Provider: m.Provider}
		}
	}
	knowledge, err := m.turnKnowledge(ctx, prompt, schema)
	if err != nil {
		return err
	}
	// The marker opens the provider session's first prompt, so history capture
	// recognizes this runtime-owned turn and never asks the Marshal to review
	// it as session memory.
	shortenedArchitecture := m.shortenedArchitecture(prompt)
	base := marshalRoleTurnMarker + prompt
	priorConversation := m.ConversationID
	// Observed project knowledge is not mandatory context. When it would push
	// the request past the required envelope, the private edition hands it to
	// MCP recall instead of refusing the turn; the mandatory packet is never
	// shortened. The size is judged before any admission, because a one-shot
	// review or verification target cannot be prepared twice.
	if marshalKnowledgeViaRecall && knowledge != "" && !m.marshalKnowledgeFits(base+"\n"+knowledge, schema) {
		knowledge = marshalKnowledgeRecallNote
	}
	// Resolve and record outside folders before the sealed turn starts: the
	// evidence write must not happen inside the required-context window.
	var outsideArgs []string
	if m.Provider == "claude" || m.Provider == "agy" {
		outsidePrompt := base
		if original, ok := ctx.Value(finalOutsideKey{}).(string); ok {
			outsidePrompt = original
		}
		if reviewDir != "" {
			outsidePrompt = strings.ReplaceAll(outsidePrompt, reviewDir, "")
		}
		outsideArgs = m.outsideReadDirArgs(ctx, outsidePrompt)
	}
	binary := m.Binary
	if binary == "" {
		binary = m.Provider
	}
	modelID := m.roleModel
	if modelID == "" {
		modelID = m.ownerTurnModel(ctx)
		service := m.service
		if service == nil && m.runtime != nil {
			service = m.runtime.Marshal()
		}
		if m.Provider == "codex" && modelID != "" && (service == nil || m.Binary != "") {
			provider, _ := providers.Get("codex")
			runner := reviewCatalogRunner{worker.New(nativeModelListTimeout, 2*time.Second, 8<<20), m.Dir}
			if catalog, err := provider.Models(ctx, binary, runner); err == nil {
				modelID = service.accountModel(m.Provider, modelID, catalog)
			}
		}
		if schema != marshalPermissionSchema && service != nil {
			role := "architecture"
			switch {
			case schema == marshalDraftSchema || schema == manualPlanSchema:
				role = "planner"
			case schema == marshalArchitectureSchema:
				role = "architecture drafter"
			case schema == marshalReviewSchema:
				role = "primary reviewer"
			case verifierSchemaReadsFiles(schema):
				role = "final checker"
			}
			settings, err := service.reviewSettings(ctx)
			if err != nil {
				return err
			}
			chosen, err := service.selectRoleModel(ctx, settings, role, m.Provider, modelID, "", nil)
			if err != nil {
				return err
			}
			service.warnRoleModel(role, m.Provider, modelID)
			modelID = chosen
		}
	}
	if m.Provider == "agy" && m.runtime != nil && !m.runtime.reviewProviderHasRoom(m.Provider, modelID) {
		return errAgyGroupLimit
	}
	var finishContext func() error
	for {
		prompt = base
		if knowledge != "" {
			prompt += "\n" + knowledge
		}
		prompt = marshalStructuredResultPrompt(m.Provider, prompt, schema)
		m.resetRequiredMarshalTurn()
		oneShot := m.requiredArchitectureTarget != nil
		turnCtx, admitted, finish, err := m.prepareRequiredMarshalModelTurn(ctx, prompt)
		if err == nil {
			if page, ok := ctx.Value(finalPacketKey{}).(*finalPage); ok {
				admitted, err = page.write(admitted)
			}
			if err == nil {
				err = m.validateRequiredMarshalModelEnvelope(admitted, schema)
			}
			if err != nil {
				_ = finish()
			}
		}
		if err != nil && !oneShot && marshalKnowledgeViaRecall && errors.Is(err, projectcontext.ErrBudget) && knowledge != "" && knowledge != marshalKnowledgeRecallNote {
			knowledge = marshalKnowledgeRecallNote
			continue
		}
		if err != nil {
			return err
		}
		ctx, prompt, finishContext = turnCtx, admitted, finish
		break
	}
	defer finishContext()

	var args []string
	const adapter = "its ACP adapter"
	over, way := roleTurnOverACP(m.Provider), m.Provider
	if over {
		way = adapter
	}
	switch way {
	case adapter: // its options go with the session, see roleTurn
	case "claude":
		args = []string{"-p", prompt, "--output-format", "json", "--json-schema", schema, "--restricted", "--strict-mcp-config"}
		if reviewDir != "" {
			args = append(args, "--add-dir="+reviewDir, "--allowedTools", claudePagesRule(reviewDir))
		}
		if modelID != "" {
			args = append(args, "--model", modelID)
		}
		if m.ConversationID != "" {
			args = append(args, "--resume", m.ConversationID)
		}
		// A reviewer or verifier judging "copy the first line of <outside
		// file>" must be able to read that file; Claude's print mode refuses
		// reads outside its directory unless it is added.
		args = append(args, outsideArgs...)
	case "agy":
		prompt = agyRolePrompt(prompt, schema, shortenedArchitecture, reviewDir != "")
		args = []string{"-p", prompt, "--output-format", "json", "--json-schema", schema, "--mode", "plan"}
		if modelID != "" {
			args = append(args, "--model", modelID)
		}
		if m.ConversationID != "" {
			args = append(args, "--conversation", m.ConversationID)
		}
		// The final check's proof files sit in a temporary folder outside
		// the project. agy's headless mode denies read_file outside its
		// workspace, so every final check on agy failed with "read_file
		// permission denied"; the folders the prompt names are added to
		// its workspace, as for Claude.
		args = append(args, agyAddDirArgs(outsideArgs)...)
		args = append(args, driver.AgyRootDenyArgs()...)
		if reviewDir != "" {
			args = append(args, "--add-dir", reviewDir)
		}
	case "codex":
		file, err := os.CreateTemp("", "marshal-model-schema-*.json")
		if err != nil {
			return err
		}
		defer os.Remove(file.Name())
		if _, err = file.WriteString(schema); err != nil {
			file.Close()
			return err
		}
		if err = file.Close(); err != nil {
			return err
		}
		var modelFlag []string
		if modelID != "" {
			modelFlag = []string{"-m", modelID}
		}
		if m.ConversationID == "" {
			args = append(append([]string{"exec"}, modelFlag...), "--json", "-s", "read-only", "--output-schema", file.Name(), "-")
		} else {
			args = append(append([]string{"exec", "resume"}, modelFlag...), "--json", "-c", `sandbox_mode="read-only"`, "--output-schema", file.Name(), m.ConversationID, "-")
		}
	default:
		var ok bool
		args, ok = buildMarshalTurn(m.Provider, binary, modelID, prompt, schema, m.ConversationID)
		if !ok {
			return fmt.Errorf("unsupported Marshal provider %q", m.Provider)
		}
	}
	var launchEnv []string
	if m.ConfigureKnowledgeMCP != nil {
		var cleanup func()
		var err error
		args, launchEnv, cleanup, err = m.ConfigureKnowledgeMCP(ctx, m.Provider, m.Dir, args, nil)
		if err != nil {
			return err
		}
		defer cleanup()
	}
	if m.Provider == "opencode" && reviewDir != "" {
		permission, err := openCodeReviewPagePermission(os.Getenv("OPENCODE_PERMISSION"), reviewDir)
		if err != nil {
			return err
		}
		launchEnv = append(launchEnv, permission)
	}
	// A provider that stalls (a dropped network, a hung login refresh) must
	// not hold the run in REVIEWING forever: the turn is bounded, and on
	// expiry the provider's whole session is killed.
	timeout := marshalRoleTurnTimeout()
	if schema == marshalArchitectureSchema {
		timeout = marshalTurnTimeout(architectureDraftLimit)
	}
	cmdCtx, cancelTurn := context.WithTimeoutCause(ctx, timeout, errMarshalTurnDeadline)
	defer cancelTurn()
	cmd := exec.CommandContext(cmdCtx, binary, args...)
	// A helper that inherited the output pipe must not keep Output waiting
	// after the provider itself is gone.
	cmd.WaitDelay = 5 * time.Second
	cmd.Dir = m.Dir
	if checkout, _ := ctx.Value(reviewCheckoutKey{}).(string); schema == marshalReviewSchema && checkout != "" {
		cmd.Dir = checkout
	}
	if m.Provider == "codex" {
		// Codex exec and exec resume accept '-' as the stdin prompt marker.
		// Keep canonical evidence out of argv, whose individual strings are
		// bounded by the operating system.
		cmd.Stdin = strings.NewReader(prompt)
	}
	if err := m.prepareRequiredMarshalBinary(cmd.Path); err != nil {
		return err
	}
	startedAt := time.Now().UTC()
	cmd.Env = append(append(os.Environ(), launchEnv...), workerenv.NoBytecode)
	if m.Provider == "claude" {
		cmd.Env = append(cmd.Env, workerenv.NoClaudeServices)
	}
	if m.Provider == "opencode" {
		// The plan agent still runs a command that the owner's own rules allow.
		env, err := opencodecli.DenyRootCommandsEnv(cmd.Env)
		if err != nil {
			return err
		}
		cmd.Env = env
	}
	var codexHome string
	if m.Provider == "codex" {
		home, err := providerspec.Must("codex").StateDirIn(providerspec.EnvSlice(cmd.Env), m.Dir)
		if err != nil {
			return fmt.Errorf("resolve Codex home for Marshal turn: %w", err)
		}
		codexHome = home
		cmd.Env = append(cmd.Env, "CODEX_HOME="+home)
		if m.requiredArchitectureTarget != nil {
			// Codex dates rollout directories in its local time. The verifier
			// and architecture reviewer look up native model proof by UTC day.
			cmd.Env = append(cmd.Env, "TZ=UTC")
		}
	}
	if !over { // the adapter's own start does this
		cleanup, err := workerlaunch.Prepare(cmd)
		if err != nil {
			return err
		}
		defer cleanup()
	}
	if m.beforeReviewLaunch != nil {
		if err := m.beforeReviewLaunch(ctx); err != nil {
			return err
		}
	}
	if m.service != nil && schema != marshalPermissionSchema {
		settings, err := m.service.reviewSettings(ctx)
		if err != nil {
			return err
		}
		if !settings.ProviderEnabled(m.Provider) {
			return &ProviderDisabledError{Provider: m.Provider}
		}
	}
	var data []byte
	var answer json.RawMessage
	if over {
		data, answer, err = m.overACP(cmdCtx, cmd, roleTurn{model: modelID, prompt: prompt, schema: schema, servers: args, folders: outsideArgs, pages: reviewDir,
			check: func(payload json.RawMessage) error { return m.decodeRequiredMarshalResult(payload, out) }})
	} else {
		// A session of its own keeps the provider away from the Board's terminal.
		data, err = processgroup.SessionOutput(cmd)
	}
	m.boundary = ""
	if m.Provider == "codex" {
		own, commands := codexDiagnostics(data)
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			own += "\n" + string(exit.Stderr)
		}
		m.boundary = EngineBoundaryRefusal(m.Provider, own, commands)
	}
	timedOut := err != nil && errors.Is(context.Cause(cmdCtx), errMarshalTurnDeadline)
	if !timedOut && errors.Is(err, exec.ErrWaitDelay) && cmd.ProcessState != nil && cmd.ProcessState.Success() {
		// The provider answered and exited; only a lingering descendant
		// held the pipe open. Its answer is complete.
		err = nil
	}
	if contextErr := finishContext(); contextErr != nil {
		if timedOut {
			return errors.Join(marshalTurnTimeoutError(timeout, err), contextErr)
		}
		return contextErr
	}
	if timedOut {
		return marshalTurnTimeoutError(timeout, err)
	}
	var wrongForm *acpworker.WrongFormError
	if errors.As(err, &wrongForm) {
		return fmt.Errorf("Marshal model JSON: %w", wrongForm)
	}
	if err != nil {
		if m.boundary != "" {
			return &cliLaunchFailure{cause: err, text: m.boundary}
		}
		if m.Provider == "agy" && m.runtime != nil {
			var exit *exec.ExitError
			if errors.As(err, &exit) {
				if reason := providerLimitReason(data, exit.Stderr); reason != "" {
					if m.runtime.rememberAgyLimit(modelID, reason, providerLimitText(string(data)+"\n"+string(exit.Stderr))) {
						return fmt.Errorf("%w: %w", errAgyGroupLimit, marshalTurnError(err, data))
					}
				}
			}
		}
		return marshalTurnError(err, data)
	}
	if err := m.validateRequiredMarshalBinary(); err != nil {
		return err
	}
	payload, id, err := marshalCLIOutput(m.Provider, data)
	if err != nil {
		return err
	}
	if payload, _ = marshalDraftFence(payload); over {
		payload = answer
	}
	if err = m.decodeRequiredMarshalResult(payload, out); err != nil {
		return fmt.Errorf("Marshal model JSON: %w", err)
	}
	m.captureRequiredMarshalTurn(prompt, schema, data, payload, priorConversation, id, startedAt, time.Now().UTC(), codexHome)
	if id != "" {
		m.ConversationID = id
	}
	return nil
}

// claudePagesRule lets Claude Code read the pages of a hand-in.
func claudePagesRule(dir string) string { return "Read(/" + filepath.ToSlash(dir) + "/*.txt)" }

// claudeResultEvent returns Claude's final result object. With verbose on
// (for example "verbose": true in the user's settings) --output-format json
// prints every event as one JSON array instead of the single result object.
func claudeResultEvent(data []byte) []byte {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || trimmed[0] != '[' {
		return data
	}
	var events []json.RawMessage
	if json.Unmarshal(trimmed, &events) != nil {
		return data
	}
	for i := len(events) - 1; i >= 0; i-- {
		var event struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(events[i], &event) == nil && event.Type == "result" {
			return events[i]
		}
	}
	return data
}

func marshalCLIOutput(provider string, data []byte) ([]byte, string, error) {
	if payload, session, handled, err := buildMarshalOutput(provider, data); handled {
		return payload, session, err
	}
	switch provider {
	case "claude":
		var result struct {
			SessionID  string          `json:"session_id"`
			Structured json.RawMessage `json:"structured_output"`
			Result     string          `json:"result"`
		}
		if err := json.Unmarshal(claudeResultEvent(data), &result); err != nil {
			return nil, "", err
		}
		if len(result.Structured) > 0 {
			return result.Structured, result.SessionID, nil
		}
		if result.Result != "" {
			return []byte(result.Result), result.SessionID, nil
		}
	case "agy":
		var result struct {
			ConversationID string          `json:"conversation_id"`
			Status         string          `json:"status"`
			Structured     json.RawMessage `json:"structured_output"`
			Response       string          `json:"response"`
			DeniedActions  []struct {
				Action string `json:"action"`
			} `json:"denied_actions"`
			Result struct {
				ConversationID string `json:"conversation_id"`
				Response       string `json:"response"`
			} `json:"result"`
		}
		if err := json.Unmarshal(data, &result); err != nil {
			return nil, "", err
		}
		if result.Status != "" && result.Status != "SUCCESS" {
			return nil, "", fmt.Errorf("agy Marshal turn failed: %s", redactWorkerDiagnostic(result.Status))
		}
		if len(result.Structured) > 0 && string(result.Structured) != "null" {
			return result.Structured, result.ConversationID, nil
		}
		if result.Result.Response != "" {
			return []byte(result.Result.Response), result.Result.ConversationID, nil
		}
		if result.Response != "" {
			return []byte(result.Response), result.ConversationID, nil
		}
		if len(result.DeniedActions) > 0 {
			return nil, "", fmt.Errorf("agy produced no structured Marshal output: %s permission denied", redactWorkerDiagnostic(result.DeniedActions[0].Action))
		}
	case "codex":
		var session, text string
		scanner := bufio.NewScanner(bytes.NewReader(data))
		scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
		for scanner.Scan() {
			var event struct {
				Type     string `json:"type"`
				ThreadID string `json:"thread_id"`
				Item     struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"item"`
			}
			if err := json.Unmarshal(scanner.Bytes(), &event); err != nil {
				return nil, "", err
			}
			if event.Type == "thread.started" {
				session = event.ThreadID
			}
			if event.Type == "item.completed" && event.Item.Type == "agent_message" {
				text = event.Item.Text
			}
		}
		if err := scanner.Err(); err != nil {
			return nil, "", err
		}
		if text != "" {
			return []byte(text), session, nil
		}
	}
	return nil, "", fmt.Errorf("%s produced no structured Marshal output", strings.TrimSpace(provider))
}

// MarshalTaskDecomposition guides both planners without imposing a task count.
const MarshalTaskDecomposition = "Create one task per independent requirement or component that needs a code change. Put checks of existing behavior in the plan acceptance criteria or the final check. Every new task declares type change and names the concrete edit it is expected to make. Split unrelated fixes and packages into separate tasks. You can assign the same provider and model to multiple tasks; each task gets its own worker. If a separate task documents or tests behavior another task introduces in this draft, list the implementing task IDs in documents_or_tests (use [] otherwise). Marshal adds those IDs to depends_on, so even disjoint files build after the implementation is merged. Put implementing tasks before their consumers. Declare explicit dependencies only for shared files or a result another task needs; leave independent tasks dependency-free so they can run in parallel and fail separately. Two tasks that change the same file never run side by side: Marshal does not combine their edits at merge, so make the later one depend on the earlier one (otherwise Marshal still runs them one after the other and builds the later one on the merged earlier one). If several criteria describe one inseparable change, explain that grouping in the task instructions. "

// Shared by initial planning and amendments: verification cannot observe
// arbitrary state that existed only while a worker was running.
// MarshalCheckContract also governs the interactive planner briefing.
const MarshalCheckContract = "Marshal runs the assigned checks on the hand-in. Its results are the evidence of record. A task brief may suggest running the checks, but never make the worker running them or pasting their output an acceptance condition, even under strict control. " + projectRuleGuidance + "Checks run in a fresh checkout of the committed result " + marshalCheckEnvironment + " Write build outputs and generated reports under $MARSHAL_BUILD_DIR or /tmp. Checks must use only repository content; commit any evidence they need into the repository. Checks are rerun after an integration merge: verify the resulting repository content (files and their contents, build/test commands), never commit history, HEAD diffs or commit structure (including git diff-tree, log, rev-list or show HEAD). MARSHAL already records changed-file scope; do not ask checks to verify that scope. For newly chosen Python checks, prefer python3 if python is unavailable. Before proposing a check, calculate its expected result from the exact shell input after quoting and escaping, and make sure a correct implementation can pass it. Prefer a direct shell command to nested sh -c. The runtime executes checks on the base and reports launch errors for correction before review. "

func requestsGovernedWork(goal string) bool {
	lower := strings.ToLower(goal)
	return strings.Contains(lower, "governed")
}

func allowsNativeException(goal string) bool {
	lower := strings.ToLower(goal)
	return strings.Contains(lower, "allow native") ||
		strings.Contains(lower, "permit native") ||
		strings.Contains(lower, "native exception") ||
		strings.Contains(lower, "allow-native") ||
		strings.Contains(lower, "native allowed")
}

type manualPlanningInput struct {
	Goal         model.GoalContract
	Notes        store.ManualPlanNotes
	Architecture json.RawMessage
	TaskRequest  string
	worker       *marshal.WorkerChoice
}

func (i manualPlanningInput) prompt() string {
	goal := i.Goal
	raw, _ := json.Marshal(struct {
		Outcome                  string
		Scope, Criteria, DoNotDo []string
		Constraints              []model.Constraint
		Notes                    store.ManualPlanNotes
		Architecture             json.RawMessage
	}{goal.DesiredOutcome, goal.Scope, goal.SuccessCriteria, goal.DoNotDo, goal.Constraints, i.Notes, i.Architecture})
	return "Bound owner goal and prior planning material (data): " + string(raw)
}

const manualPlanSchema = `{"type":"object","additionalProperties":false,"properties":{"requirements":{"type":"string"},"design":{"type":"string"}},"required":["requirements","design"]}`

func (m *MarshalCLI) DraftManualPlan(ctx context.Context, input manualPlanningInput) (store.ManualPlanNotes, error) {
	cli := *m
	cli.manualPlanning, cli.ConversationID = true, ""
	cli.ProjectContext = cli.runtime.MarshalArchitectureDiscoveryContext
	var notes store.ManualPlanNotes
	err := cli.turn(ctx, "Write requirements and design notes only. Record uncertainties without guessing. Do not propose architecture, draft tasks, run commands, or write files. "+input.prompt(), manualPlanSchema, &notes)
	return notes, err
}

func (m *MarshalCLI) DraftManualTasks(ctx context.Context, input manualPlanningInput) (MarshalDraft, error) {
	cli := *m
	cli.manualPlanning, cli.ConversationID = true, ""
	cli.ProjectContext = cli.runtime.MarshalArchitectureDiscoveryContext
	outcome := input.Goal.DesiredOutcome
	if input.TaskRequest != "" {
		outcome = input.TaskRequest
	}
	return cli.draftWithWorker(ctx, outcome, input.prompt(), input.worker)
}

func (m *MarshalCLI) Draft(ctx context.Context, goal string) (MarshalDraft, error) {
	var choice *marshal.WorkerChoice
	if !isExtremeBuild && m.runtime != nil && m.service != nil {
		if named, ok := goalWorkerChoice(goal); ok {
			var err error
			mode := marshal.Governed
			if !requestsGovernedWork(goal) && (named.Provider == "opencode" || named.Provider == "agy") {
				mode = marshal.Native
			}
			choice, err = m.runtime.checkGoalWorker(ctx, m.service, named, mode)
			if err != nil {
				return MarshalDraft{}, err
			}
		}
	}
	draft, err := m.draftWithWorker(ctx, goal, "", choice)
	if err == nil {
		keepOwnerOnlyModels(&draft, goal)
	}
	return draft, err
}

func (m *MarshalCLI) draftWithWorker(ctx context.Context, goal, planningContext string, choice *marshal.WorkerChoice) (MarshalDraft, error) {
	if m.ProjectID == "" {
		return MarshalDraft{}, errors.New("Marshal model has no project binding")
	}
	workers := m.availableWorkers()
	standalone := m.manualPlanning && marshal.ManualSafeguardsOptional
	offered := workers
	if !standalone {
		offered = m.assignableWorkers()
	}
	if choice != nil {
		offered = []string{choice.Provider}
	}
	modelContract := "Use model and effort for task worker choices. Use empty strings for unspecified values. "
	if m.manualPlanning {
		workerChoices, err := m.manualWorkers(ctx, offered, choice)
		if err != nil {
			return MarshalDraft{}, err
		}
		m.taskWorkers = workerChoices
		workers, offered = m.taskWorkers.names, m.taskWorkers.names
		modelContract = m.taskWorkers.modelContract()
		if len(offered) == 0 {
			return MarshalDraft{}, errors.New("no enabled worker CLI is available for tasks")
		}
	}
	if len(offered) == 0 {
		return MarshalDraft{}, errors.New("no worker CLI is available")
	}
	taskPolicy := marshalDraftTaskPolicy()
	if standalone {
		taskPolicy = "Use native mode for each task. Return at least one task for the request. Prior planning material provides context for the request."
	}
	if !standalone && requestsGovernedWork(goal) {
		m.AllowedModes = []marshal.WorkerMode{marshal.Governed}
		m.AllowNativeException = allowsNativeException(goal)
	} else {
		m.AllowedModes = nil
		m.AllowNativeException = false
	}
	if m.manualPlanning {
		if !standalone && m.service != nil && m.service.requiresCanonicalGovernedApproval() && !requestsGovernedWork(goal) {
			planningContext += "\nUse native task mode for this task graph."
		}
		planningContext = "\n" + planningContext
	}
	var proposal marshalTaskProposal
	err := m.turn(ctx, "Return JSON tasks for this goal. Use only worker names from "+strings.Join(offered, ", ")+". "+modelContract+MarshalTaskDecomposition+taskPolicy+" Each task needs a unique short id, precise acceptance criteria, exact files to change, dependencies, components (the ids of the accepted architecture parts the task builds, exactly as the architecture spells them; [] when there is no accepted architecture or no part fits), and executable checks with explicit command and criteria fields: copy each criterion string verbatim from the task criteria into the checks that prove it; cover every criterion without paraphrasing. "+MarshalCheckContract+"Instructions must refer to the runtime-assigned worktree, never hardcode this checkout path; file tools may use absolute paths inside that assigned worktree, and must carry instructions (purpose, approach, what to leave alone) and an expected output. A worker sees only its own task, never this goal or conversation: make each task self-contained, naming where the relevant code lives and the contract it must keep, and use the project's own build, test and lint commands as its checks. Each task sets control strict when the worker must follow its instructions exactly, otherwise free. Draft the tasks only; do not perform them. Keep tasks small. Goal: "+goal+planningContext, marshalDraftSchema, &proposal)
	if err != nil {
		return MarshalDraft{}, err
	}
	preferPython3ForDraft(&proposal, goal+planningContext, exec.LookPath)
	mode := draftPlanMode()
	draft, err := m.materializeWithMode(ctx, proposal, "", 1, workers, mode)
	if err == nil && choice != nil {
		bindGoalWorker(draft.Tasks, choice)
	}
	return draft, err
}

// Prefer the available Python interpreter in fresh proposals before approval.
func preferPython3ForDraft(proposal *marshalTaskProposal, ownerText string, lookPath func(string) (string, error)) {
	if _, err := lookPath("python"); err == nil {
		return
	}
	if _, err := lookPath("python3"); err != nil {
		return
	}
	for i := range proposal.Tasks {
		for j := range proposal.Tasks[i].Checks {
			check := &proposal.Tasks[i].Checks[j]
			cmd := strings.TrimSpace(check.Command)
			if strings.HasPrefix(cmd, "python -m ") && !strings.Contains(ownerText, cmd) {
				check.Command = "python3" + strings.TrimPrefix(cmd, "python")
			}
		}
	}
}

// Each overlapping Manual review owns its provider conversation and turn
// preparation. Copy only the CLI's wiring, which is fixed for the service.
func (m *MarshalCLI) manualReviewSession() *MarshalCLI {
	return &MarshalCLI{
		Provider: m.Provider, Binary: m.Binary, Dir: m.Dir, ProjectID: m.ProjectID,
		runtime: m.runtime, service: m.service, requiredGoalSession: m.requiredGoalSession,
		ProjectContext: m.ProjectContext, ConfigureKnowledgeMCP: m.ConfigureKnowledgeMCP, TurnModel: m.TurnModel,
	}
}

func (m *MarshalCLI) Review(ctx context.Context, task marshal.Task, handin marshal.HandIn, control marshal.Control) (marshal.Review, error) {
	source, ok := ctx.Value(reviewSourceKey{}).(reviewSource)
	if !ok || source.Commit == "" {
		return m.reviewHandIn(ctx, task, handin, control, source)
	}
	var out marshal.Review
	var reviewErr error
	err := source.service.withCommitCheckout(ctx, source.Commit, func(dir string) {
		out, reviewErr = m.reviewHandIn(context.WithValue(ctx, reviewCheckoutKey{}, dir), task, handin, control, source)
	})
	return out, errors.Join(err, reviewErr)
}

func (m *MarshalCLI) reviewHandIn(ctx context.Context, task marshal.Task, handin marshal.HandIn, control marshal.Control, source reviewSource) (marshal.Review, error) {
	if m.Provider == "agy" && m.ConversationID != "" {
		// A review can move to another quota group without changing the
		// conversation used for planning.
		reviewer := *m
		reviewer.ConversationID = ""
		m = &reviewer
	}
	var out marshal.Review
	prompt, paged := m.marshalReviewPacket(task, handin, control, "", source)
	dir := ""
	if paged {
		var err error
		dir, err = os.MkdirTemp("", "hand-in-review-")
		if err != nil {
			return out, fmt.Errorf("create hand-in brief pages: %w", err)
		}
		defer os.RemoveAll(dir)
		dir, err = filepath.EvalSymlinks(dir)
		if err != nil {
			return out, fmt.Errorf("resolve hand-in brief page directory: %w", err)
		}
		pageNote, err := writeReviewPages(dir, handin)
		if err != nil {
			return out, err
		}
		prompt, _ = m.marshalReviewPacket(task, handin, control, pageNote, source)
	}
	err := m.turnWithReviewPages(ctx, prompt, marshalReviewSchema, &out, dir)
	return out, err
}
func (m *MarshalCLI) Amend(ctx context.Context, run marshal.Run, reason string) (MarshalDraft, error) {
	workers := m.availableWorkers()
	var proposal marshalTaskProposal
	input, target, err := marshalAmendPacket(run, reason)
	if err != nil {
		return MarshalDraft{}, err
	}
	newTaskModes := "New tasks prefer governed for codex and claude; other workers use native."
	if privateAGYEnabled() {
		newTaskModes = "New tasks prefer governed for codex and claude; opencode and agy also support governed when requested and admitted by a current verified profile."
	}
	preamble := "Return the complete amended JSON task list. "
	if target >= 0 {
		preamble = "Return the amended target task and any new tasks needed. The runtime preserves every other existing task unchanged. "
	}
	err = m.turn(ctx, preamble+"Use only workers "+strings.Join(m.assignableWorkers(), ", ")+". Preserve each existing task model and effort unless the worker or its choice changes. Use empty strings for unspecified model and effort. Preserve each existing task mode and type unless the operator requests a change. Copy each existing task's criteria, checks and check criteria verbatim unless the operator asks to change them; each check criterion must be the exact text of one of its task's criteria. "+newTaskModes+" "+MarshalTaskDecomposition+MarshalCheckContract+"Amendment packet: "+string(input), marshalDraftSchema, &proposal)
	if err != nil {
		return MarshalDraft{}, err
	}
	if target >= 0 {
		found := false
		original := proposalFromRun(run)
		for _, item := range proposal.Tasks {
			if item.ID == run.Tasks[target].PlanTaskID {
				if found {
					return MarshalDraft{}, fmt.Errorf("amendment repeats target task %q", item.ID)
				}
				original.Tasks[target] = item
				found = true
				continue
			}
			for _, existing := range run.Tasks {
				if item.ID == existing.PlanTaskID {
					return MarshalDraft{}, fmt.Errorf("amendment may not change non-target task %q", item.ID)
				}
			}
			original.Tasks = append(original.Tasks, item)
		}
		if !found {
			return MarshalDraft{}, fmt.Errorf("amendment omitted target task %q", run.Tasks[target].PlanTaskID)
		}
		proposal = original
	}
	for i := range proposal.Tasks {
		item := &proposal.Tasks[i]
		if j := taskIndex(run, item.ID); j >= 0 && item.Type == run.Tasks[j].EffectiveType() {
			item.existingType = true
		}
	}
	if run.Pause == nil || run.Pause.Code != marshal.CodePlanCheckFix {
		bindAmendCriteria(&proposal, run.Tasks)
	}
	return m.materializeWithMode(ctx, proposal, run.PlanID, run.PlanVersion, workers, m.amendPlanMode(ctx, run))
}

type marshalTaskProposal struct {
	Tasks []marshalProposedTask `json:"tasks"`
}

type marshalProposedTask struct {
	ID               string   `json:"id"`
	Title            string   `json:"title"`
	Criteria         []string `json:"criteria"`
	Paths            []string `json:"paths"`
	DependsOn        []string `json:"depends_on"`
	DocumentsOrTests []string `json:"documents_or_tests,omitempty"`
	Components       []string `json:"components"`
	Worker           string   `json:"worker"`
	Model            string   `json:"model,omitempty"`
	Effort           string   `json:"effort,omitempty"`
	workerChoice     *marshal.WorkerChoice
	existingType     bool                   // The runtime matched this type to a task in the approved plan.
	Mode             marshal.WorkerMode     `json:"mode"`
	Type             marshal.TaskType       `json:"type"`
	Checks           []marshalProposedCheck `json:"checks"`
	// Instructions and ExpectedOutput become part of the approved plan
	// task. Strict control requires instructions for every task.
	Instructions   string `json:"instructions,omitempty"`
	ExpectedOutput string `json:"expected_output,omitempty"`
	// Control is the per-task control level: "strict" or "free". Empty means
	// free. Any other value refuses the draft.
	Control string `json:"control,omitempty"`
}

type marshalProposedCheck struct {
	Command  string   `json:"command"`
	Criteria []string `json:"criteria"`
	// ownerSet marks a command that did not come from the Marshal's own
	// proposal (the owner's order, or the runtime's build step). It is never
	// read from the Marshal's JSON.
	ownerSet bool
}

// MarshalWorkers lists the worker CLIs a Marshal of the given provider may
// assign tasks to.
func MarshalWorkers(provider string) []string {
	return (&MarshalCLI{Provider: provider}).assignableWorkers()
}

// agyAddDirArgs turns the "--add-dir=<folder>" form used for Claude into
// agy's "--add-dir <folder>" pairs.
func agyAddDirArgs(claudeStyle []string) []string {
	var args []string
	for _, arg := range claudeStyle {
		if dir, ok := strings.CutPrefix(arg, "--add-dir="); ok && dir != "" {
			args = append(args, "--add-dir", dir)
		}
	}
	return args
}

// draftComponentIDs keeps the architecture part ids of a proposed task's
// components, in order and once each, and drops anything else.
func draftComponentIDs(components []string) []string {
	var kept []string
	for _, id := range components {
		if marshalIdentifier(id) && !slices.Contains(kept, id) {
			kept = append(kept, id)
		}
	}
	return kept
}

// AGYAssignable reports whether the Marshal may give a task to agy in this
// edition on this host.
func AGYAssignable() bool { return draftAssignableWorker("agy") }

// marshalDraftFence unwraps one Markdown code fence only when the whole
// trimmed reply is that fence. Prose around it, multiple fences, an
// unterminated fence or trailing text stay untouched and are rejected by the
// normal strict JSON parsing.
func marshalDraftFence(data []byte) ([]byte, bool) {
	trimmed := bytes.TrimSpace(data)
	if !bytes.HasPrefix(trimmed, []byte("```")) {
		return data, false
	}
	lineEnd := bytes.IndexByte(trimmed, '\n')
	if lineEnd < 0 {
		return data, false
	}
	switch strings.TrimSpace(string(trimmed[:lineEnd])) {
	case "```", "```json":
	default:
		return data, false
	}
	body := trimmed[lineEnd+1:]
	lastLine := bytes.LastIndexByte(body, '\n')
	if lastLine < 0 || strings.TrimSpace(string(body[lastLine+1:])) != "```" {
		return data, false
	}
	content := body[:lastLine]
	for _, line := range bytes.Split(content, []byte("\n")) {
		if strings.HasPrefix(strings.TrimSpace(string(line)), "```") {
			return data, false
		}
	}
	return content, true
}

// DraftFromProposal turns the task list an interactive Marshal session wrote
// into a draft. The model supplies only the tasks, in the same form a
// headless draft turn returns; the runtime builds the plan around them. Plan
// identity, version, constitution binding and the graph digest are computed
// here, because a model cannot be relied on to reproduce them.
func (s *MarshalService) DraftFromProposal(data []byte, provider string, manual ...store.ManualGoalBinding) (MarshalDraft, error) {
	return s.draftFromProposal(context.Background(), data, provider, nil, manual...)
}

func (s *MarshalService) draftFromProposal(ctx context.Context, data []byte, provider string, bound *marshal.WorkerChoice, manual ...store.ManualGoalBinding) (MarshalDraft, error) {
	if len(manual) != 0 {
		var envelope struct {
			GoalID       string          `json:"goal_id"`
			GoalRevision int64           `json:"goal_revision"`
			Draft        json.RawMessage `json:"draft"`
		}
		if err := json.Unmarshal(data, &envelope); err != nil {
			return MarshalDraft{}, decodeDraftRejection(err)
		}
		if envelope.GoalID != manual[0].ID || envelope.GoalRevision != manual[0].Revision {
			return MarshalDraft{}, model.ErrGoalConflict
		}
		data = envelope.Draft
	}

	var proposal marshalTaskProposal
	payload, fenced := marshalDraftFence(data)
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&proposal); err != nil {
		return MarshalDraft{}, decodeDraftRejection(err)
	}
	if fenced {
		var extra json.RawMessage
		if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
			return MarshalDraft{}, rejectDraft(errors.New("invalid Marshal draft JSON: trailing data after fenced block"), "draft", "text follows the fenced JSON block")
		}
	}
	m := &MarshalCLI{
		Provider:  provider,
		ProjectID: string(s.CanonicalPlanProjectID()),
		runtime:   s.runtime,
		service:   s,
	}
	mode := draftPlanMode()
	workers := m.availableWorkers()
	if len(manual) != 0 {
		workerChoices, err := m.manualWorkers(ctx, workers, bound)
		if err != nil {
			return MarshalDraft{}, err
		}
		m.taskWorkers = workerChoices
		workers = m.taskWorkers.names
		if len(workers) == 0 {
			return MarshalDraft{}, errors.New("no enabled worker CLI is available for tasks")
		}
	}
	return m.materializeWithMode(ctx, proposal, "", 1, workers, mode)
}

func (m *MarshalCLI) availableWorkers() []string {
	var workers []string
	for _, provider := range marshal.DefaultProviderOrder() {
		if _, err := project.FindBinary(provider); err == nil {
			workers = append(workers, provider)
		}
	}
	return workers
}

// assignableWorkers are the installed workers a draft may name in this
// edition: the ones the Marshal is offered. A worker that is installed but
// can take no task here (agy outside private Linux in the default edition)
// is left out, so the Marshal is never told to use a worker the runtime then
// refuses. Admission (materialize) still checks the installed list, so a
// draft that names such a worker gets the specific refusal.
func (m *MarshalCLI) assignableWorkers() []string {
	var out []string
	for _, worker := range m.availableWorkers() {
		if draftAssignableWorker(worker) {
			out = append(out, worker)
		}
	}
	return out
}

// New plans use isolated task lanes in the default edition. Approved plans
// preserve their recorded layout, which is part of their approval scope.
func draftPlanMode() plan.Mode {
	if isExtremeBuild {
		return plan.ModeUltra
	}
	return plan.ModeStandard
}

func (m *MarshalCLI) amendPlanMode(ctx context.Context, run marshal.Run) plan.Mode {
	if m != nil && m.service != nil && m.service.Store != nil && run.PlanID != "" && run.PlanVersion > 0 {
		if existing, err := m.service.Store.GetPlan(ctx, run.PlanID, run.PlanVersion); err == nil && existing.Mode != "" {
			return existing.Mode
		}
	}
	if m != nil && m.runtime != nil && m.runtime.store != nil && run.PlanID != "" && run.PlanVersion > 0 {
		if existing, err := m.runtime.store.GetPlan(ctx, run.PlanID, run.PlanVersion); err == nil && existing.Mode != "" {
			return existing.Mode
		}
	}
	if run.Process05Bound {
		if run.Process05Parallel {
			return plan.ModeUltra
		}
		return plan.ModeStandard
	}
	return draftPlanMode()
}

func (m *MarshalCLI) materialize(proposal marshalTaskProposal, planID string, version int64, workers []string) (MarshalDraft, error) {
	return m.materializeWithMode(context.Background(), proposal, planID, version, workers, draftPlanMode())
}

func (m *MarshalCLI) materializeWithMode(ctx context.Context, proposal marshalTaskProposal, planID string, version int64, workers []string, mode plan.Mode) (MarshalDraft, error) {
	if len(proposal.Tasks) == 0 || !projectid.ID(m.ProjectID).Valid() {
		err := errors.New("invalid Marshal proposal or project")
		if len(proposal.Tasks) == 0 {
			return MarshalDraft{}, rejectDraft(err, "tasks", "at least one task is required")
		}
		return MarshalDraft{}, rejectDraft(err, "project", "the runtime has no valid project identity for this draft (not a draft error)")
	}
	if planID == "" {
		var err error
		planID, err = model.NewID("PLAN-")
		if err != nil {
			return MarshalDraft{}, err
		}
	}
	if mode != plan.ModeUltra {
		mode = plan.ModeStandard
	}
	p := plan.ExecutionPlan{ID: planID, ProjectID: projectid.ID(m.ProjectID), Goal: plan.GoalBinding{GoalID: "GOAL-" + planID, Revision: 1}, Version: version, State: plan.StateReady, Mode: mode, ConstitutionVersion: constitution.Current, Checks: map[string][]string{}}
	if m != nil && len(m.AllowedModes) > 0 {
		for _, am := range m.AllowedModes {
			p.HardConstraints = append(p.HardConstraints, "allowed-mode:"+string(am))
		}
		if m.AllowNativeException {
			p.HardConstraints = append(p.HardConstraints, "allow-native-exception")
		}
	}
	draft := MarshalDraft{Plan: p}
	for i := range proposal.Tasks {
		item := &proposal.Tasks[i]
		for j, producer := range item.DocumentsOrTests {
			if !slices.ContainsFunc(proposal.Tasks[:i], func(task marshalProposedTask) bool { return task.ID == producer }) {
				return MarshalDraft{}, rejectDraft(errors.New("invalid documentation or test dependency"),
					fmt.Sprintf("tasks[%d].documents_or_tests[%d]", i, j), "name an earlier implementing task in this draft")
			}
			if !slices.Contains(item.DependsOn, producer) {
				item.DependsOn = append(item.DependsOn, producer)
			}
		}
	}
	for i, item := range proposal.Tasks {
		at := func(field string) string { return fmt.Sprintf("tasks[%d].%s", i, field) }
		if w := m.taskWorkers; w != nil {
			switch {
			case item.Worker == "" || w.bound != nil:
				item.Worker = w.fallback
			case !slices.Contains(w.names, item.Worker):
				draft.workerNotes = append(draft.workerNotes, fmt.Sprintf("%s: Marshal assigned the draft to %s because %q is unavailable for tasks.", item.ID, w.fallback, item.Worker))
				item.Worker, item.Model, item.Effort = w.fallback, "", ""
			}
		}
		kind := item.Type
		if kind == "" {
			kind = marshal.TaskChange
		}
		switch kind {
		case marshal.TaskChange:
		case marshal.TaskInspection, marshal.TaskVerification:
			if !item.existingType {
				return MarshalDraft{}, rejectDraft(fmt.Errorf("task %q needs no code change", item.ID), at("type"), "move verification of existing code to plan acceptance or the final check")
			}
		default:
			return MarshalDraft{}, rejectDraft(errors.New("invalid task type"), at("type"), "new tasks must use type change")
		}
		allowed := false
		for _, worker := range workers {
			allowed = allowed || item.Worker == worker
		}
		if !allowed || item.ID == "" || item.Title == "" || len(item.Criteria) == 0 || len(item.Paths) == 0 || len(item.Checks) == 0 {
			err := fmt.Errorf("invalid proposed task %q", item.ID)
			switch {
			case !allowed && knownWorkerName(item.Worker) != "":
				return MarshalDraft{}, rejectDraft(err, at("worker"), "%s is not installed here; install its CLI and reopen Marshal, or use /goal edit to choose an installed worker", item.Worker)
			case !allowed:
				return MarshalDraft{}, rejectDraft(err, at("worker"), "not an installed worker; use one of: %s", strings.Join(workers, ", "))
			case item.ID == "":
				return MarshalDraft{}, rejectDraft(err, at("id"), "required")
			case item.Title == "":
				return MarshalDraft{}, rejectDraft(err, at("title"), "required")
			case len(item.Criteria) == 0:
				return MarshalDraft{}, rejectDraft(err, at("criteria"), "required: give the task its success criterion")
			case len(item.Paths) == 0:
				return MarshalDraft{}, rejectDraft(err, at("paths"), "required: name exact project-relative files the task changes")
			}
			return MarshalDraft{}, rejectDraft(err, at("checks"), "required: give at least one executable check")
		}
		// components names accepted architecture parts by id. A planner
		// with no accepted architecture filled it with free text such as
		// "todo JSON persistence", and refusing the whole draft for that
		// made every Manual tasks stage fail. A name that is not a part id,
		// or a repeat, is dropped: the task is then tied to the parts that
		// own its files, as a task with no components always was.
		item.Components = draftComponentIDs(item.Components)
		mode := item.Mode
		if mode == "" {
			mode = marshal.Native
			if item.Worker == "codex" || item.Worker == "claude" {
				mode = marshal.Governed
			}
		}
		if mode != marshal.Native && mode != marshal.Governed {
			return MarshalDraft{}, rejectDraft(fmt.Errorf("invalid task mode %q", mode), at("mode"), "must be native or governed")
		}
		if mode == marshal.Governed && (!providerspec.IsWorker(item.Worker) || item.Worker == "agy" && !privateAGYEnabled()) {
			rule := "worker %s does not support governed mode on this host"
			if !draftAssignableWorker(item.Worker) {
				rule += "; it cannot take tasks here, so give this task to another worker"
			} else {
				rule += "; use mode native or another worker"
			}
			return MarshalDraft{}, rejectDraft(fmt.Errorf("worker %s does not support governed mode", item.Worker), at("mode"), rule, item.Worker)
		}
		if mode == marshal.Native && m != nil && slices.Contains(m.AllowedModes, marshal.Governed) && !m.AllowNativeException {
			return MarshalDraft{}, rejectDraft(fmt.Errorf("task %s uses native mode in governed plan without explicit exception", item.ID), at("mode"), "native mode in a governed plan needs an explicit exception in the goal")
		}
		control := marshal.Control(item.Control)
		if control != "" && control != marshal.ControlStrict && control != marshal.ControlFree {
			return MarshalDraft{}, rejectDraft(fmt.Errorf("task %s: control must be strict or free", item.ID), at("control"), "must be strict or free")
		}
		draft.Plan.Tasks = append(draft.Plan.Tasks, plan.Task{ID: item.ID, Title: item.Title, Criteria: item.Criteria, Paths: item.Paths, DependsOn: item.DependsOn, Type: string(kind), Mutating: true, Weight: 1, Instructions: item.Instructions, Control: item.Control, ExpectedOutput: item.ExpectedOutput})
		task := marshal.Task{Type: kind, PlanTaskID: item.ID, Title: item.Title, Worker: item.Worker, Mode: mode, Criteria: item.Criteria, Files: item.Paths, DependsOn: item.DependsOn, Components: append([]string(nil), item.Components...), Instructions: item.Instructions, Control: control, ExpectedOutput: item.ExpectedOutput}
		task.WorkerChoice = item.workerChoice
		if m.taskWorkers != nil {
			choice, note := m.taskWorkers.resolve(item.Worker, item.Model, item.Effort)
			task.WorkerChoice = choice
			if note != "" {
				draft.workerNotes = append(draft.workerNotes, item.ID+": "+note)
			}
		} else if task.WorkerChoice == nil && (item.Model != "" || item.Effort != "") {
			choice, err := m.service.ResolveWorkerChoice(ctx, item.Worker, item.Model, item.Effort)
			if err != nil {
				return MarshalDraft{}, rejectDraft(err, at("worker"), "%v", err)
			}
			task.WorkerChoice = choice
		}
		for _, check := range item.Checks {
			task.Checks = append(task.Checks, marshal.Check{Command: check.Command, Criteria: check.Criteria, MarshalWritten: !check.ownerSet})
			draft.Plan.Checks[item.ID] = append(draft.Plan.Checks[item.ID], check.Command)
		}
		draft.Tasks = append(draft.Tasks, task)
	}
	graph, err := plan.BuildGraph(draft.Plan.Tasks)
	if err != nil {
		return MarshalDraft{}, placeDraftViolation(err, proposal)
	}
	draft.Plan.Graph = graph
	if err := validateDraft(draft); err != nil {
		return MarshalDraft{}, placeDraftViolation(err, proposal)
	}
	if warnings := DraftFileScopeWarnings(draft.Tasks); len(warnings) > 0 {
		draft.Plan.MarshalWarnings = append(draft.Plan.MarshalWarnings, warnings...)
	}
	draft.materializedPlan, err = json.Marshal(draft.Plan)
	if err != nil {
		return MarshalDraft{}, err
	}
	return draft, nil
}

// Verify independently inspects the integrated tree and binds its verdict to
// the exact commit that the runtime checked. The CLI turn is read only.
func (m *MarshalCLI) Verify(ctx context.Context, run marshal.Run, head string, session verification.Session) error {
	_, err := m.VerifyEvidence(ctx, run, head, session)
	return err
}

// droppedTasksInstruction keeps work the owner withdrew out of the final check.
const droppedTasksInstruction = "The owner dropped the tasks listed in DroppedTasks from this run. Their work is not part of the result. Do not require it or report it as missing, even where Goal mentions it. "

func (m *MarshalCLI) VerifyEvidence(ctx context.Context, run marshal.Run, head string, session verification.Session) (marshal.VerifierEvidence, error) {
	// The verifier starts clean: a CLI that already holds a conversation
	// is not a fresh session, and its evidence says so.
	record := marshal.VerifierEvidence{Reviewer: "verifier:" + m.Provider, Provider: m.Provider, Commit: head, Verdict: "incomplete", FreshSession: m.ConversationID == ""}
	type finalVerdict struct {
		Head     string   `json:"head"`
		Verdict  string   `json:"verdict"`
		Findings []string `json:"findings"`
	}
	input, err := verifierInput(run, head, session)
	if err != nil {
		return record, err
	}
	sum := sha256.Sum256(input)
	record.InputDigest = "sha256:" + hex.EncodeToString(sum[:])
	instruction := marshalRuntimeProofInstruction(session) + notRunChecksInstruction(session) + "Perform independent pre-delivery verification of the current integration tree. The target branch intentionally remains unchanged until this verification passes and the runtime applies close authorization. Verify the committed task artifacts and all goal constraints on those artifacts; do not require the subsequent delivery or closed state to have happened already. For a goal that names worker effort, use the runtime-verified Session.worker_start_efforts for recorded settings on integrated tasks. Treat absent settings as unknown and do not fail solely because a setting is absent. Compare HEAD with the supplied commit, review task changes against their criteria, and return JSON with head, verdict (pass or fail), and findings. Fail if evidence is insufficient: "
	if slices.ContainsFunc(run.Tasks, func(t marshal.Task) bool { return marshal.TaskDropped(run, t) }) {
		instruction += droppedTasksInstruction
	}
	parts, err := m.finalMaterial(ctx, instruction, string(input), marshalVerifySchema, head, run.BaseCommit, session.RuntimeProof)
	if err != nil {
		return record, err
	}
	defer parts.close()
	var refusal error
	refused := &finalCheckRefusedError{head: head}
	clear := m.boundary == ""
	for i := range parts.prompts {
		var verdict finalVerdict
		if err := parts.turn(ctx, m, i, &verdict); err != nil {
			return record, err
		}
		if refusal == nil {
			record.SessionID = m.ConversationID
		}
		record.Findings = append(record.Findings, verdict.Findings...)
		if verdict.Head != head || verdict.Verdict != "pass" {
			clear = clear && verdict.Head == head && verdict.Verdict == "fail"
			refused.findings = append(refused.findings, verdict.Findings...)
			if refusal == nil {
				record.Commit, record.Verdict = verdict.Head, verdict.Verdict
				refusal = fmt.Errorf("independent verification refused commit %s: verdict=%q findings=%v", head, verdict.Verdict, verdict.Findings)
				if m.boundary != "" {
					// The checker could not look for itself: that, and not
					// the commit, is what the owner has to know first.
					refusal = fmt.Errorf("The final check did not pass: %s\nThe checker wrote: %s", m.boundary, strings.Join(verdict.Findings, " "))
				}
			}
		}
	}
	if refusal == nil {
		record.Verdict = "pass"
	} else if clear {
		refused.text = refusal.Error()
		refusal = refused
	}
	return record, refusal
}

func verifierInput(run marshal.Run, head string, session verification.Session) ([]byte, error) {
	// A dropped task is no part of the result. Only its ID and title stay,
	// because the goal's own text can still name the work.
	tasks, dropped := run.Tasks, []string(nil)
	if slices.ContainsFunc(run.Tasks, func(t marshal.Task) bool { return marshal.TaskDropped(run, t) }) {
		tasks = nil
		for _, t := range run.Tasks {
			if marshal.TaskDropped(run, t) {
				dropped = append(dropped, t.PlanTaskID+": "+t.Title)
			} else {
				tasks = append(tasks, t)
			}
		}
	}
	return json.Marshal(struct {
		Stage        string
		Head         string
		Goal         string
		Tasks        []marshal.Task
		DroppedTasks []string `json:",omitempty"`
		Session      verification.Session
	}{"pre_delivery", head, run.GoalBinding, tasks, dropped, session})
}

func verifierInputDigest(run marshal.Run, head string, session verification.Session) string {
	input, err := verifierInput(run, head, session)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(input)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// defaultMarshalRoleTurnTimeout bounds one noninteractive Marshal role turn
// (planning, review, verification, permission decisions).
const defaultMarshalRoleTurnTimeout = 15 * time.Minute

// marshalRoleTurnTimeoutEnv overrides the bound with a time.ParseDuration
// value such as "30m"; a missing, malformed or non-positive value keeps the
// default.
const marshalRoleTurnTimeoutEnv = "MARSHAL_ROLE_TURN_TIMEOUT"

// ErrMarshalTurnTimeout marks a Marshal role turn the runtime stopped because
// the provider did not answer in time. Nothing was decided, so the run stops
// with the task where it was and continue repeats the turn.
var ErrMarshalTurnTimeout = errors.New("Marshal turn timed out")

// errMarshalTurnDeadline is the cancellation cause of the turn's own bound,
// telling it apart from a cancellation or deadline of the caller.
var errMarshalTurnDeadline = errors.New("Marshal role turn deadline")

func marshalRoleTurnTimeout() time.Duration {
	return marshalTurnTimeout(defaultMarshalRoleTurnTimeout)
}

func marshalTurnTimeout(fallback time.Duration) time.Duration {
	if value := strings.TrimSpace(os.Getenv(marshalRoleTurnTimeoutEnv)); value != "" {
		if d, err := time.ParseDuration(value); err == nil && d > 0 {
			return d
		}
	}
	return fallback
}

// manualBuildLimit is the time one Manual build attempt may take: the owner's
// manual-build-minutes setting, else MARSHAL_ROLE_TURN_TIMEOUT when it is set
// (as before), else marshal.DefaultManualBuildMinutes. Reviews, merges and
// checks keep marshalRoleTurnTimeout.
func (s *MarshalService) manualBuildLimit(ctx context.Context) time.Duration {
	if s != nil && s.Store != nil {
		if rec, err := s.Store.GetMarshalSettings(ctx, s.ProjectID); err == nil {
			return manualBuildLimitFor(rec.Value)
		}
	}
	return manualBuildLimitFor(marshal.Settings{})
}

func manualBuildLimitFor(settings marshal.Settings) time.Duration {
	if n := settings.EffectiveManualBuildMinutes(); n > 0 {
		return time.Duration(n) * time.Minute
	}
	if value := strings.TrimSpace(os.Getenv(marshalRoleTurnTimeoutEnv)); value != "" {
		if d, err := time.ParseDuration(value); err == nil && d > 0 {
			return d
		}
	}
	return marshal.DefaultManualBuildMinutes * time.Minute
}

func marshalTurnTimeoutError(timeout time.Duration, err error) error {
	return fmt.Errorf("%w after %s; the provider was stopped and nothing was decided; continue to retry the turn (set %s to change the limit): %w", ErrMarshalTurnTimeout, timeout, marshalRoleTurnTimeoutEnv, maskProviderError(err))
}

// marshalTurnError names a failed model turn with the provider's own output.
// A provider may report its quota or rate limit only on stdout (Codex exits 1
// with an empty stderr), and that message is what lets a limited reviewer be
// recognised and skipped.
func marshalTurnError(err error, stdout []byte) error {
	var stderr []byte
	if exit, ok := err.(*exec.ExitError); ok {
		stderr = exit.Stderr
	}
	detail := strings.TrimSpace(redactWorkerDiagnostic(string(stderr) + "\n" + string(stdout)))
	shown := maskProviderError(err)
	if detail == "" {
		return &cliLaunchFailure{cause: err, text: fmt.Sprintf("Marshal model turn: %v", shown)}
	}
	if len(detail) > 4096 {
		detail = strings.ToValidUTF8(detail[:4096], "") + " [truncated]"
	}
	return &cliLaunchFailure{cause: err, stderr: stderr, text: fmt.Sprintf("Marshal model turn: %v: %s", shown, detail)}
}

// IsMarshalTurnSignInFailure distinguishes a planner launch failure from
// worker validation errors and the planner's structured answer.
func IsMarshalTurnSignInFailure(err error) bool {
	var failure *cliLaunchFailure
	return errors.As(err, &failure) && isProviderAuthFailure(failure.text)
}

// ownerTurnModel reads a model explicitly chosen by the owner. A harness
// probe, provider default, or model suggested by the planner is not a choice.
func (m *MarshalCLI) ownerTurnModel(ctx context.Context) string {
	if m.TurnModel != nil {
		if id := strings.TrimSpace(m.TurnModel(ctx, m.Provider)); id != "" {
			return id
		}
	}
	if m.runtime == nil {
		return ""
	}
	switch m.Provider {
	case "opencode":
		return m.runtime.ExplicitOpenCodeModel(ctx)
	case "claude":
		if pref, err := m.runtime.ClaudeModelPreference(ctx); err == nil {
			return strings.TrimSpace(pref.Model)
		}
	case "codex":
		if pref, err := m.runtime.CodexModelPreference(ctx); err == nil {
			return strings.TrimSpace(pref.Model)
		}
	}
	return ""
}

func (m *MarshalCLI) shortenedArchitecture(body string) bool {
	return m.requiredArchitectureTarget != nil && strings.HasPrefix(body, "Shortened material: ")
}

func agyRolePrompt(prompt, schema string, shortenedArchitecture, pages bool) string {
	role := "Use only the supplied task and evidence. Do not invoke any tools, including MCP tools."
	if verifierSchemaReadsFiles(schema) || schema == marshalReviewSchema || shortenedArchitecture {
		role = "Use read-only tools to independently inspect the assigned repository and exact commit. Do not invoke MCP mutation tools."
	}
	if pages {
		role = "Use read-only tools to inspect the assigned repository and the attached hand-in pages. Do not invoke MCP mutation tools."
	}
	return marshalRoleTurnAgyPreamble + role + " Do not run project-startup routines or write files. Return exactly one JSON object directly in your final response, matching this schema: " + schema + "\n\n" + prompt
}

// Resolve relative account configuration in the same directory as the turn.
type reviewCatalogRunner struct {
	*worker.Manager
	dir string
}

func (r reviewCatalogRunner) Run(ctx context.Context, cmd adapter.Command) (adapter.ProcessResult, error) {
	cmd.Dir = r.dir
	return r.Manager.Run(ctx, cmd)
}
