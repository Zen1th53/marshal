package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/architecturecodec"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/projectcontext"
)

// The alternatives keep each object strict while allowing older diagrams to
// round-trip through feedback without inserting fields.
const architectureComponentProperties = `"id":{"type":"string"},"name":{"type":"string"},"responsibility":{"type":"string"},"technology":{"type":"string"},"files":{"type":"array","items":{"type":"string"}},"evidence":{"type":"array","items":{"type":"string"}}`
const architectureComponentRequired = `"id","name","responsibility","technology","files","evidence"`
const architectureStepSchema = `{"type":"object","additionalProperties":false,
  "properties":{"id":{"type":"string"},"label":{"type":"string"},"kind":{"type":"string","enum":["step","state"]},"lane":{"type":"string"},"order":{"type":"integer","minimum":0}},
  "required":["id","label","kind","lane","order"]}`
const architectureTransitionProperties = `"id":{"type":"string"},"from":{"type":"string"},"to":{"type":"string"}`
const architectureTransitionSchema = `{"anyOf":[
  {"type":"object","additionalProperties":false,"properties":{` + architectureTransitionProperties + `},"required":["id","from","to"]},
  {"type":"object","additionalProperties":false,"properties":{` + architectureTransitionProperties + `,"guard":{"type":"string"}},"required":["id","from","to","guard"]}
]}`
const architectureLifecycleProperties = `"id":{"type":"string"},"component":{"type":"string"},"source":{"type":"string"},"steps":{"type":"array","items":` + architectureStepSchema + `}`
const architectureLogicSchema = `{"type":"array","items":{"anyOf":[
  {"type":"object","additionalProperties":false,"properties":{` + architectureLifecycleProperties + `},"required":["id","component","source","steps"]},
  {"type":"object","additionalProperties":false,"properties":{` + architectureLifecycleProperties + `,"transitions":{"type":"array","items":` + architectureTransitionSchema + `}},"required":["id","component","source","steps","transitions"]}
]}}`
const architectureConnectionProperties = `"id":{"type":"string"},"source":{"type":"string"},"target":{"type":"string"},"label":{"type":"string"},"protocol":{"type":"string"}`
const architectureConnectionRequired = `"id","source","target","label","protocol"`

// architectureFeedbackComponentsSchema and architectureFeedbackConnectionsSchema
// are the architecture's component and connection lists; a feedback reply
// uses them for the revised selected objects only.
const architectureFeedbackComponentsSchema = `{"type":"array","items":{"anyOf":[
      {"type":"object","additionalProperties":false,"properties":{` + architectureComponentProperties + `},"required":[` + architectureComponentRequired + `]},
      {"type":"object","additionalProperties":false,"properties":{` + architectureComponentProperties + `,"parent":{"type":"string"}},"required":[` + architectureComponentRequired + `,"parent"]},
      {"type":"object","additionalProperties":false,"properties":{` + architectureComponentProperties + `,"logic":` + architectureLogicSchema + `},"required":[` + architectureComponentRequired + `,"logic"]},
      {"type":"object","additionalProperties":false,"properties":{` + architectureComponentProperties + `,"parent":{"type":"string"},"logic":` + architectureLogicSchema + `},"required":[` + architectureComponentRequired + `,"parent","logic"]}
    ]}}`
const architectureFeedbackConnectionsSchema = `{"type":"array","items":{"anyOf":[
      {"type":"object","additionalProperties":false,"properties":{` + architectureConnectionProperties + `},"required":[` + architectureConnectionRequired + `]},
      {"type":"object","additionalProperties":false,"properties":{` + architectureConnectionProperties + `,"access":{"type":"string","enum":["R","W","X","RW","RX","WX","RWX"]}},"required":[` + architectureConnectionRequired + `,"access"]}
    ]}}`

var marshalArchitectureSchema = `{
  "type":"object","additionalProperties":false,
  "properties":{
    "title":{"type":"string"},"purpose":{"type":"string"},"summary":{"type":"string"},
    "components":` + architectureFeedbackComponentsSchema + `,
    "connections":` + architectureFeedbackConnectionsSchema + `,
    "constraints":{"type":"array","items":{"type":"string"}},
    "assumptions":{"type":"array","items":{"type":"string"}},
    "workers":{"type":"array","items":{"type":"object","additionalProperties":false,
      "properties":{"provider":{"type":"string","enum":["` + strings.Join(marshal.DefaultProviderOrder(), `","`) + `"]},"task":{"type":"string"},"files":{"type":"array","items":{"type":"string"}},"checks":{"type":"array","items":{"type":"string"}}},
      "required":["provider","task","files","checks"]}}
  },
  "required":["title","purpose","summary","components","connections","constraints","assumptions","workers"]
}`

const projectRuleGuidance = "Describe only requirements on the delivered project as architecture rules. Never include Marshal's runtime, review process or check environment as a project rule. "

// DraftArchitecture produces reviewable data. It does not approve a project,
// change files, or grant execution authority. Stable component/edge IDs make
// browser feedback address a specific object rather than a guessed location.
func (m *MarshalCLI) DraftArchitecture(ctx context.Context, goal string) (json.RawMessage, error) {
	if strings.TrimSpace(goal) == "" {
		return nil, errors.New("architecture request is empty")
	}
	if m == nil {
		return nil, errors.New("Marshal CLI is unavailable")
	}
	limit := marshalTurnTimeout(architectureDraftLimit)
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	buildTags, err := draftGoBuildEvidence(ctx, m.Dir)
	if err != nil {
		return nil, architectureDraftError(ctx, limit, fmt.Errorf("read Go build headers: %w", err))
	}
	var proposal json.RawMessage
	prompt := "Prepare a precise architecture DRAFT for operator browser review, not implementation. Map the repository as a whole. " + projectRuleGuidance + "Inspect the source tree and cover every source module and package, regardless of the current goal. Use the goal to describe proposed changes on top of that map. Treat discovery as a starting point, and inspect the source with read-only tools when available. Include component responsibilities, exact proposed file ownership, interfaces/data flows, accounting semantics, operational boundaries, executable checks, and explicit assumptions. Cite observed repository facts where available; do not invent existing code. Keep the grouping proportional to the code. A tiny package can be a single part, but list every real source module it covers in its files. Group auxiliary helpers and tests with the code they support and never invent planes, layers, or subsystems to fill the map. Add a child only for a distinct responsibility supported by the code or requested design. Exclude Marshal-generated project files and folders entirely from the map, including " + strings.Join(defaultProjectFiles, ", ") + " and .marshal/ (including the legacy .marshal-extreme/). Do not cite them as project evidence. Draw dependencies between separate parts; never connect a part to an ancestor or descendant. Give each connection a label naming what flows and a protocol naming the transport or call mechanism. Point the arrow from the dependent source to its target and set access to R (read), W (write), X (execute or call), RW, RX, WX or RWX. For an unverified protocol or access, record the question in assumptions and leave the protocol empty or omit the access. Use unique stable short IDs for every component and connection; every connection endpoint must name a declared component. For a known workflow or state machine, add logic to its owning component. Give each lifecycle a stable ID, its owning component ID and a source from observed code or confirmed design. Describe states or steps with IDs, labels, lanes and order within each lane. Give transitions stable IDs, from/to step IDs and known guards. Omit logic for behavior without a source. Match the requested provider roles. Do not run commands, write files, start workers, or claim approval. Return only the JSON architecture proposal. Owner request: " + goal
	prompt += "\nDerive Go build editions from the observed header constraints and cite representative files. Filename suffixes are not edition evidence. When complementary constraints are !governed and governed, !governed is the default edition and governed is the tagged edition. Treat OS, architecture and toolchain constraints separately unless the repository defines them as editions. Show each build-tag edition and each provider adapter as its own part, or place the variants in visibly labelled groups whose names or responsibilities list every edition or provider and distinguish their files. Shared code can remain in a common part." + buildTags
	if err := m.turn(ctx, prompt, marshalArchitectureSchema, &proposal); err != nil {
		return nil, architectureDraftError(ctx, limit, architectureModelError(err))
	}
	if err := m.validateArchitectureDraft(proposal); err != nil {
		repair := fmt.Sprintf("%s\nThe previous draft failed validation: %s. Repair or redraw it and return a complete proposal.", prompt, err)
		if len(proposal) <= 32<<10 {
			repair += "\nPrevious draft (data):\n" + string(proposal)
		}
		proposal = nil
		if retryErr := m.turn(ctx, repair, marshalArchitectureSchema, &proposal); retryErr != nil {
			err := architectureDraftError(ctx, limit, architectureModelError(retryErr))
			if ctx.Err() != nil || errors.Is(err, ErrArchitectureDraftTimeout) {
				return nil, err
			}
			return nil, fmt.Errorf("Marshal could not repair the first draft. Try opening the architecture review again. %w", err)
		}
		if err := m.validateArchitectureDraft(proposal); err != nil {
			return nil, fmt.Errorf("Marshal redrafted the architecture, but it still failed validation. Try opening the architecture review again. %w", err)
		}
	}
	return proposal, nil
}

const architectureDraftLimit = 30 * time.Minute

// ErrArchitectureDraftTimeout is reported when the draft budget expires.
var ErrArchitectureDraftTimeout = errors.New("architecture draft timed out")

func architectureDraftError(ctx context.Context, limit time.Duration, err error) error {
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded), errors.Is(err, context.DeadlineExceeded), errors.Is(err, ErrMarshalTurnTimeout):
		duration := limit.String()
		if limit%time.Minute == 0 {
			duration = fmt.Sprintf("%d minutes", limit/time.Minute)
		}
		return architectureTurnError{
			message: fmt.Sprintf("The draft took longer than %s. Try again.", duration),
			cause:   errors.Join(ErrArchitectureDraftTimeout, context.DeadlineExceeded),
		}
	case ctx.Err() != nil:
		return ctx.Err()
	default:
		return err
	}
}

func (m *MarshalCLI) validateArchitectureDraft(proposal json.RawMessage) error {
	if err := architecturecodec.ValidateArchitecture(proposal); err != nil {
		return err
	}
	type fileClaims struct {
		Files []string `json:"files"`
	}
	var draft struct {
		Components  []fileClaims `json:"components"`
		Workers     []fileClaims `json:"workers"`
		Constraints []string     `json:"constraints"`
	}
	if err := json.Unmarshal(proposal, &draft); err != nil {
		return err
	}
	for i, rule := range draft.Constraints {
		if projectcontext.ProjectInvariant(rule) != rule {
			return fmt.Errorf("constraints[%d] describes Marshal's verification. %s", i, projectRuleGuidance)
		}
	}
	for _, claim := range append(draft.Components, draft.Workers...) {
		for _, path := range claim.Files {
			relative := path
			if filepath.IsAbs(path) {
				if local, err := filepath.Rel(m.Dir, path); err == nil {
					relative = local
				}
			}
			if marshalArchitecturePath(relative) {
				return fmt.Errorf("architecture draft maps Marshal project metadata: %q", path)
			}
		}
	}
	return nil
}

// ArchitectureFeedback returns a proposal or a clarification, never approval or
// execution authority. The review host must validate the selected scope again
// before applying a proposed revision.
func (m *MarshalCLI) ArchitectureFeedback(ctx context.Context, envelope json.RawMessage) (json.RawMessage, error) {
	var input struct {
		Architecture json.RawMessage `json:"architecture"`
		Selection    json.RawMessage `json:"selection"`
		Request      string          `json:"request"`
		RequestType  string          `json:"request_type"`
		Derived      json.RawMessage `json:"derived"`
	}
	if err := json.Unmarshal(envelope, &input); err != nil {
		return nil, err
	}
	if strings.TrimSpace(input.Request) == "" || len(input.Selection) == 0 || string(input.Selection) == "null" || (input.RequestType != "comment" && input.RequestType != "change") {
		return nil, errors.New("architecture feedback lacks an exact selection or request")
	}
	if err := architecturecodec.ValidateArchitecture(input.Architecture); err != nil {
		return nil, err
	}
	if err := validateArchitectureSelection(input.Architecture, input.Selection); err != nil {
		return nil, err
	}
	// The model sees the selection in full and the rest of the architecture as
	// an outline, and answers with the revised selected objects only: the
	// whole architecture (and its display translations) is never sent twice
	// nor echoed back, so an ordinary accepted architecture always fits the
	// model request (issue #559). The server rebuilds the full revision.
	derived := len(input.Derived) > 0 && string(input.Derived) != "null"
	var reply json.RawMessage
	var summarised map[string]bool
	var err error
	for _, budget := range []int{architectureFeedbackPromptBytes, architectureFeedbackMinimalBytes} {
		var prompt, schema string
		prompt, schema, summarised, err = architectureFeedbackTurn(envelope, derived, budget)
		if err != nil {
			return nil, err
		}
		reply = nil
		err = m.turn(ctx, prompt, schema, &reply)
		// Still too large with the required project context: summarise the
		// selection to the minimum once more instead of refusing.
		if err == nil || !errors.Is(err, projectcontext.ErrBudget) {
			break
		}
	}
	if err != nil {
		return nil, architectureFeedbackError(err)
	}
	return architectureFeedbackResult(input.Architecture, input.Selection, input.RequestType, derived, summarised, reply)
}

// architectureFeedbackResult checks one model reply and returns the review
// result with the whole architecture: unchanged for an answer or a question,
// the current revision with the revised selected objects for a change.
func architectureFeedbackResult(architecture, selection json.RawMessage, requestType string, derived bool, summarised map[string]bool, reply json.RawMessage) (json.RawMessage, error) {
	input := struct {
		Architecture, Selection json.RawMessage
		RequestType             string
	}{architecture, selection, requestType}
	var err error
	var response struct {
		Status       string            `json:"status"`
		Reply        string            `json:"reply"`
		Questions    []string          `json:"questions"`
		Components   []json.RawMessage `json:"components"`
		Connections  []json.RawMessage `json:"connections"`
		Architecture json.RawMessage   `json:"architecture"`
	}
	if err := json.Unmarshal(reply, &response); err != nil {
		return nil, err
	}
	if response.Questions == nil {
		response.Questions = []string{}
	}
	switch {
	case len(response.Architecture) > 0 && string(response.Architecture) != "null":
		// An older reply shape carrying the whole architecture is still
		// checked exactly as before.
	case response.Status == "proposed_change" && !derived:
		if len(response.Components)+len(response.Connections) == 0 {
			return nil, errors.New("The Marshal proposed a change but sent no revised part or connection.")
		}
		response.Architecture, err = mergeArchitectureFeedback(input.Architecture, input.Selection, response.Components, response.Connections, summarised)
		if err != nil {
			return nil, err
		}
	default:
		response.Architecture = input.Architecture
	}
	result, err := json.Marshal(map[string]any{"status": response.Status, "reply": response.Reply, "questions": response.Questions, "architecture": response.Architecture})
	if err != nil {
		return nil, err
	}
	if response.Status != "answered" && response.Status != "needs_clarification" && response.Status != "proposed_change" {
		return nil, errors.New("invalid architecture feedback status")
	}
	if strings.TrimSpace(response.Reply) == "" || (response.Status == "needs_clarification" && len(response.Questions) == 0) {
		return nil, errors.New("architecture feedback lacks an answer or clarification")
	}
	for _, question := range response.Questions {
		if strings.TrimSpace(question) == "" {
			return nil, errors.New("architecture clarification question is blank")
		}
	}
	if err := architecturecodec.ValidateArchitecture(response.Architecture); err != nil {
		return nil, err
	}
	if err := validateArchitectureFeedbackScope(input.Architecture, input.Selection, response.Architecture, input.RequestType, response.Status); err != nil {
		return nil, err
	}
	if derived && (response.Status == "proposed_change" || !jsonEquivalent(input.Architecture, response.Architecture)) {
		return nil, errors.New("a request about derived code cannot change the architecture")
	}
	return result, nil
}

type architectureTurnError struct {
	message string
	cause   error
}

func (e architectureTurnError) Error() string { return e.message }
func (e architectureTurnError) Unwrap() error { return e.cause }

func architectureModelError(err error) error {
	switch {
	case errors.Is(err, projectcontext.ErrReviewPending):
		return architectureTurnError{"Use marshal architecture serve --proposal FILE to open a proposal for review. Accept the project architecture and start a reviewed plan before requesting model assistance here.", err}
	case errors.Is(err, projectcontext.ErrMissing), errors.Is(err, projectcontext.ErrChanged), errors.Is(err, projectcontext.ErrInvalid):
		return architectureTurnError{"Review the current project architecture and required context before retrying the architecture request.", err}
	case errors.Is(err, projectcontext.ErrBudget):
		return architectureTurnError{architectureBudgetMessage(err, "Shorten what the Marshal is asked to read, then try again."), err}
	case errors.Is(err, exec.ErrNotFound):
		return architectureTurnError{"Install the selected model provider or choose an installed provider with --provider, then retry the architecture request.", err}
	default:
		return fmt.Errorf("Check the model provider and project setup before retrying the architecture request. %w", maskProviderError(err))
	}
}

type architectureSelection struct {
	Anchor struct {
		Kind          string   `json:"kind"`
		ID            string   `json:"id"`
		ComponentIDs  []string `json:"component_ids"`
		ConnectionIDs []string `json:"connection_ids"`
	} `json:"anchor"`
	Components  []map[string]any `json:"components"`
	Connections []map[string]any `json:"connections"`
}

func validateArchitectureSelection(current, raw json.RawMessage) error {
	var selection architectureSelection
	if err := json.Unmarshal(raw, &selection); err != nil {
		return fmt.Errorf("invalid architecture selection: %w", err)
	}
	ids := map[string][]string{"components": selection.Anchor.ComponentIDs, "connections": selection.Anchor.ConnectionIDs}
	switch selection.Anchor.Kind {
	case "component":
		ids["components"] = []string{selection.Anchor.ID}
		ids["connections"] = nil
	case "connection":
		ids["components"] = nil
		ids["connections"] = []string{selection.Anchor.ID}
	case "area":
	default:
		return errors.New("architecture selection has no exact anchor")
	}
	if len(ids["components"])+len(ids["connections"]) == 0 {
		return errors.New("architecture selection is empty")
	}
	var architecture map[string]json.RawMessage
	if err := json.Unmarshal(current, &architecture); err != nil {
		return err
	}
	for collection, selected := range map[string][]map[string]any{"components": selection.Components, "connections": selection.Connections} {
		var original []map[string]any
		if err := json.Unmarshal(architecture[collection], &original); err != nil {
			return err
		}
		byID := map[string]map[string]any{}
		for _, item := range original {
			id, _ := item["id"].(string)
			byID[id] = item
		}
		wanted := map[string]bool{}
		for _, id := range ids[collection] {
			if id == "" || wanted[id] || byID[id] == nil {
				return errors.New("architecture selection names an invalid or duplicate target")
			}
			wanted[id] = true
		}
		if len(selected) != len(wanted) {
			return errors.New("architecture selection does not match its anchor")
		}
		for _, item := range selected {
			id, _ := item["id"].(string)
			if !wanted[id] || !reflect.DeepEqual(item, byID[id]) {
				return errors.New("architecture selection object differs from the current revision")
			}
			delete(wanted, id)
		}
	}
	return nil
}

func validateArchitectureFeedbackScope(before, selectionRaw, after json.RawMessage, requestType, status string) error {
	var old, next map[string]any
	if err := json.Unmarshal(before, &old); err != nil {
		return err
	}
	if err := json.Unmarshal(after, &next); err != nil {
		return err
	}
	if status != "proposed_change" || requestType == "comment" {
		if !reflect.DeepEqual(old, next) {
			return errors.New("comment or clarification cannot change architecture")
		}
		return nil
	}
	var selection architectureSelection
	if err := json.Unmarshal(selectionRaw, &selection); err != nil {
		return err
	}
	for collection, selected := range map[string][]map[string]any{"components": selection.Components, "connections": selection.Connections} {
		allowed := map[string]bool{}
		for _, item := range selected {
			id, _ := item["id"].(string)
			allowed[id] = true
		}
		previous, previousOK := old[collection].([]any)
		proposed, proposedOK := next[collection].([]any)
		if !previousOK || !proposedOK || len(previous) != len(proposed) {
			return errors.New("architecture revision changes unselected structure")
		}
		byID := map[string]map[string]any{}
		for _, value := range proposed {
			item, ok := value.(map[string]any)
			if !ok {
				return errors.New("invalid architecture object")
			}
			id, _ := item["id"].(string)
			byID[id] = item
		}
		for _, value := range previous {
			item := value.(map[string]any)
			id, _ := item["id"].(string)
			changed := byID[id]
			if changed == nil || (!allowed[id] && !reflect.DeepEqual(item, changed)) {
				return errors.New("architecture revision changes an unselected target")
			}
			if collection == "connections" && (item["source"] != changed["source"] || item["target"] != changed["target"]) {
				return errors.New("architecture endpoint changes require a new diagram review")
			}
		}
		delete(old, collection)
		delete(next, collection)
	}
	if !reflect.DeepEqual(old, next) {
		return errors.New("architecture revision changes unselected project fields")
	}
	return nil
}

func jsonEquivalent(a, b json.RawMessage) bool {
	var left, right any
	return json.Unmarshal(a, &left) == nil && json.Unmarshal(b, &right) == nil && reflect.DeepEqual(left, right)
}
