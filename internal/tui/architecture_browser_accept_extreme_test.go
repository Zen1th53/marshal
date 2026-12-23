//go:build linux && !governed

package tui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/architecturereview"
	"github.com/Zen1th53/marshal/internal/marshal"

	"github.com/Zen1th53/marshal/internal/projectcontext"
	"github.com/Zen1th53/marshal/internal/store"
)

func TestBrowserAcceptRecordsContractInstruction(t *testing.T) {
	w, _, cfg := liveMCPFixture(t)
	child := memoryChild(t, w.runtime.ProjectRoot(), &cfg)
	if reason := w.browserAcceptBlocked()(); reason != "The Marshal is still preparing the project summary." {
		t.Fatalf("Accept not blocked before a contract draft: %q", reason)
	}
	var inventory store.ProjectContractInventoryPage
	if err := json.Unmarshal([]byte(child.call(t, "marshal_project_contract_inventory", map[string]any{"limit": 1}, true)), &inventory); err != nil {
		t.Fatal(err)
	}
	draft := store.ProjectContractSubmission{Action: "project-contract", Contract: projectcontext.Contract{FormatVersion: projectcontext.FormatVersion, Project: w.runtime.ProjectContractBinding(), ID: "ARCH-browser", Revision: 1, Purpose: "Accepted in the browser", Components: []projectcontext.Component{{ID: "core", Responsibility: "Core", Paths: []string{"src"}}}, Invariants: []string{"Owner accepts in the browser"}, Required: []projectcontext.MemoryRef{}, ReviewedInventoryDigest: inventory.CompletenessDigest}}
	digest := submitContractDraft(t, child, "browser-contract", draft)
	if reason := w.browserAcceptBlocked()(); reason != "" {
		t.Fatalf("Accept blocked with a pending contract: %q", reason)
	}
	state := json.RawMessage(`{"architecture_id":"architecture-browser","revision":1,"digest":"` + strings.Repeat("a", 64) + `","builders":{"core":"codex"}}`)
	if err := w.beforeBrowserAccept()(t.Context(), state); err != nil {
		t.Fatal(err)
	}
	w.browserAccepted(state)
	raw, err := os.ReadFile(inboxPath(w.runtime.ProjectRoot(), "marshal"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"The owner accepted architecture rev 1 in the browser.", "Builders: core=codex.", "instruction_ref=browser:", "contract_id=ARCH-browser; revision=1; digest=" + digest, "Continue work on the confirmed goal. Delivery checks the current accepted architecture."} {
		if !strings.Contains(string(raw), want) {
			t.Fatalf("inbox lacks %q: %s", want, raw)
		}
	}
	if activityCount(w, "Architecture accepted in the browser (rev 1).") != 1 {
		w.mu.RLock()
		defer w.mu.RUnlock()
		t.Fatalf("Activity lacks the acceptance: %q", w.state.LastOutput)
	}
	// The Accept applied the contract itself, and its audit says so.
	current, err := w.store.ReadAcceptedProjectContract(t.Context(), draft.Contract.Project)
	if err != nil || current.Digest != digest {
		t.Fatalf("the owner's Accept did not apply the contract: %+v %v", current, err)
	}
	events, err := w.store.ListEvents(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	audited := false
	for _, e := range events {
		if e.Type == "PROJECT_CONTRACT_OWNER_ACCEPTANCE_APPLIED" && e.Data["reason"] == "owner accepted the architecture; applied at once" {
			audited = true
		}
	}
	if !audited {
		t.Fatal("the Accept-time apply is not audited as the owner's Accept")
	}
}

func TestBrowserAcceptRefusedWithoutContract(t *testing.T) {
	w, _, _ := liveMCPFixture(t)
	err := w.beforeBrowserAccept()(t.Context(), browserAcceptState(1))
	if err == nil || err.Error() != "The Marshal's project summary is not ready yet. Try again in a moment." {
		t.Fatalf("Accept without a contract: %v", err)
	}
	if raw, _ := os.ReadFile(inboxPath(w.runtime.ProjectRoot(), "marshal")); strings.Contains(string(raw), "instruction_ref=") {
		t.Fatalf("refused Accept told the Marshal: %s", raw)
	}
}

// A fresh project whose Marshal submitted a project contract has no browser
// review yet, and no Marshal model turn may run before the contract is
// accepted. Opening the architecture builds the page from the pending
// contract itself; its Accept records the owner's instruction bound to that
// contract and applies it: no Decision is put to the Marshal.
func TestBrowserAcceptOnContractBuiltReviewLetsMarshalAcceptContract(t *testing.T) {
	testBrowserAcceptOnContractBuiltReview(t, false)
}

func TestManualArchitectureGateOpensBoundContract(t *testing.T) {
	testBrowserAcceptOnContractBuiltReview(t, true)
}

func testBrowserAcceptOnContractBuiltReview(t *testing.T, manual bool) {
	t.Helper()
	w, _ := realControlWorkspace(t, "SESSION-live-mcp", false)
	var opened chan string
	if manual {
		// Set the mode before binding the fake Marshal chat. The settings
		// command would schedule a restart of that chat and its MCP launch.
		setWorkModeQuietly(t, w, marshal.WorkModeManual)
		w.manualModeSeen.Store(true)
		// Contract submission can start preparing the review in the
		// background. Install the opener before it can capture one.
		opened = make(chan string, 1)
		m := w.marshalSession()
		m.mu.Lock()
		m.architectureBrowser = func(_ context.Context, target string) error {
			opened <- target
			return nil
		}
		m.mu.Unlock()
		if _, err := w.webBoardServer(); err != nil {
			t.Fatalf("start the test Web Board: %v", err)
		}
	}
	cfg := bindWorkspaceMCP(t, w)
	child := memoryChild(t, w.runtime.ProjectRoot(), &cfg)
	// Any provider turn would run this script and leave a marker.
	bin := t.TempDir()
	marker := filepath.Join(t.TempDir(), "model-turn")
	for _, name := range []string{"codex", "claude"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(roleCLI("1.0.0")+"touch "+marker+"\nexit 3\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	var inventory store.ProjectContractInventoryPage
	if err := json.Unmarshal([]byte(child.call(t, "marshal_project_contract_inventory", map[string]any{"limit": 1}, true)), &inventory); err != nil {
		t.Fatal(err)
	}
	draft := store.ProjectContractSubmission{Action: "project-contract", Contract: projectcontext.Contract{FormatVersion: projectcontext.FormatVersion, Project: w.runtime.ProjectContractBinding(), ID: "hello-uz", Revision: 1, Purpose: "Print Salom, NAME!", Components: []projectcontext.Component{{ID: "cli", Responsibility: "Print the greeting", Paths: []string{"main.go"}, Dependencies: []string{"greet"}}, {ID: "greet", Responsibility: "Format the greeting", Paths: []string{"greet.go"}}}, Connections: []projectcontext.Connection{{From: "cli", To: "greet", Carries: "the NAME to greet and the formatted greeting"}}, Invariants: []string{"standard library only"}, Required: []projectcontext.MemoryRef{}, ReviewedInventoryDigest: inventory.CompletenessDigest}}
	digest := submitContractDraft(t, child, "contract-page", draft)

	var link string
	if manual {
		if _, err := w.manualPlanningCommand(t.Context(), "goal", "Describe the greeting", nil); err != nil {
			t.Fatal(err)
		}
		w.refreshGates(t.Context())
		gates := w.ownerGates(nil)
		if len(gates) != 1 || gates[0].contractDigest != digest || gates[0].autoReview {
			t.Fatalf("pending contract gate = %+v", gates)
		}
		w.clickGate(gates[0].key, 'y')
		target := waitForArchitectureGateBrowser(t, w, opened)
		link = requireArchitectureReviewURL(t, w)
		assertArchitectureBoardTarget(t, target, link)
	} else {
		session := startReviewAfterWorkspacePreparation(t, w)
		t.Cleanup(func() { _ = session.Close() })
		link = session.URL
		m := w.marshalSession()
		m.mu.Lock()
		m.architecture = session
		m.mu.Unlock()
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("opening the contract-built review ran a model turn")
	}
	location, err := url.Parse(link)
	if err != nil {
		t.Fatal(err)
	}
	token := location.Query().Get("token")
	call := func(body map[string]any) (map[string]any, int) {
		t.Helper()
		method, payload := http.MethodGet, ""
		if body != nil {
			method = http.MethodPost
			raw, _ := json.Marshal(body)
			payload = string(raw)
		}
		request, _ := http.NewRequest(method, "http://"+location.Host+"/api/review", strings.NewReader(payload))
		request.Header.Set("Authorization", "Bearer "+token)
		if body != nil {
			request.Header.Set("Origin", "http://"+location.Host)
		}
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		var state map[string]any
		_ = json.NewDecoder(response.Body).Decode(&state)
		return state, response.StatusCode
	}
	state, _ := call(nil)
	graph := state["architecture"].(map[string]any)
	source := graph["source_contract"].(map[string]any)
	if graph["title"] != "hello-uz" || graph["purpose"] != "Print Salom, NAME!" || source["id"] != "hello-uz" || source["digest"] != digest || len(graph["components"].([]any)) != 2 || len(graph["connections"].([]any)) != 1 {
		t.Fatalf("page is not the pending contract: %v", graph)
	}
	if _, blocked := state["accept_blocked"]; blocked || state["approved"] != false {
		t.Fatalf("Accept is not available on the contract-built page: %v %v", state["accept_blocked"], state["approved"])
	}
	submitArchitectureCardRequest(t, state, call)
	if manual {
		gate := ownerGate{key: "architecture:fixture", kind: decisionArchitecture, contractDigest: digest}
		control := w.liveArchitectureReview(gate).RequestControl()
		if control.BlocksAccept || !control.Retry || !control.Withdraw {
			t.Fatalf("Manual request controls: %+v", control)
		}
	} else {
		testArchitectureCardRequestActions(t, w, digest)
	}
	accepted, status := call(map[string]any{"protocol_version": architecturereview.Version, "action": "approve", "revision": state["revision"], "digest": state["digest"], "ui_digest": state["ui_digest"], "language": state["language"], "builders_digest": state["builders_digest"]})
	if status != http.StatusOK || accepted["approved"] != true {
		t.Fatalf("Accept on the contract-built page: %d %v", status, accepted["error"])
	}
	if manual && len(accepted["comments"].([]any)) != 1 {
		t.Fatalf("Manual Accept lost the request: %v", accepted["comments"])
	}
	var inbox string
	waitFor := "Continue work on the confirmed goal. Delivery checks the current accepted architecture."
	if manual {
		waitFor = "No decision is needed from you."
	}
	readInbox := func() bool {
		raw, _ := os.ReadFile(inboxPath(w.runtime.ProjectRoot(), "marshal"))
		inbox = string(raw)
		return strings.Contains(inbox, waitFor)
	}
	if manual {
		waitForArchitectureGateRepaint(t, w, "browser acceptance in the Marshal inbox", readInbox)
	} else {
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline) && !readInbox(); time.Sleep(20 * time.Millisecond) {
		}
	}
	if !strings.Contains(inbox, "instruction_ref=browser:") || !strings.Contains(inbox, "contract_id=hello-uz; revision=1; digest="+digest) {
		t.Fatalf("Accept did not bind the shown contract: %s", inbox)
	}
	if manual && (strings.Contains(inbox, "Continue:") || strings.Contains(inbox, "Builders:") || w.planning.Load()) {
		t.Fatalf("Manual contract acceptance instructed the Marshal to continue: %s", inbox)
	}
	authorizeTestMemory(t, w, cfg, true) // routed: no Decision is put to the Marshal
	var receipt projectContractMCPReceipt
	if err := json.Unmarshal([]byte(child.call(t, "marshal_project_contract_receipt", map[string]string{"submission_id": "contract-page"}, true)), &receipt); err != nil {
		t.Fatal(err)
	}
	current, err := w.store.ReadAcceptedProjectContract(t.Context(), draft.Contract.Project)
	if err != nil || !receipt.Accepted || !receipt.Current || current.Digest != digest {
		t.Fatalf("the owner's browser Accept did not apply the contract: %+v %+v %v", receipt, current, err)
	}
	instruction, _, err := w.store.ProjectContractInstructionReceipt(t.Context(), w.projectID, "hello-uz", 1)
	if err != nil || instruction.Instruction != store.BrowserAcceptanceInstruction || !strings.HasPrefix(instruction.Ref, "browser:") {
		t.Fatalf("acceptance lacks the browser instruction: %+v %v", instruction, err)
	}
	if err := w.runtime.RequireArchitectureAcceptance(t.Context()); err != nil {
		t.Fatalf("accepted contract-built review does not satisfy planning: %v", err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("a model turn ran before the contract was accepted")
	}
}

// A contract-built page accepts exactly its own contract: once the Marshal
// submitted a newer draft, the old page's Accept is refused and records
// nothing.
func TestBrowserAcceptRefusesSupersededContractPage(t *testing.T) {
	w, _, cfg := liveMCPFixture(t)
	child := memoryChild(t, w.runtime.ProjectRoot(), &cfg)
	var inventory store.ProjectContractInventoryPage
	if err := json.Unmarshal([]byte(child.call(t, "marshal_project_contract_inventory", map[string]any{"limit": 1}, true)), &inventory); err != nil {
		t.Fatal(err)
	}
	draft := store.ProjectContractSubmission{Action: "project-contract", Contract: projectcontext.Contract{FormatVersion: projectcontext.FormatVersion, Project: w.runtime.ProjectContractBinding(), ID: "hello-uz", Revision: 1, Purpose: "Newer summary", Components: []projectcontext.Component{{ID: "cli", Responsibility: "Print", Paths: []string{"main.go"}}}, Invariants: []string{"none"}, Required: []projectcontext.MemoryRef{}, ReviewedInventoryDigest: inventory.CompletenessDigest}}
	child.call(t, "marshal_project_contract_submit", map[string]any{"submission_id": "newer", "proposal": draft}, true)
	stale := json.RawMessage(`{"architecture_id":"a","revision":1,"digest":"` + strings.Repeat("a", 64) + `","architecture":{"source_contract":{"id":"hello-uz","revision":1,"digest":"older-digest"}}}`)
	if err := w.beforeBrowserAccept()(t.Context(), stale); err == nil || !(strings.Contains(err.Error(), "newer project summary") || strings.Contains(err.Error(), "was withdrawn before it was accepted")) {
		t.Fatalf("Accept of a superseded contract page: %v", err)
	}
	if c, err := w.readPendingContract(t.Context()); err != nil || c == nil {
		t.Fatalf("the refused Accept recorded an instruction for the newer draft: %v %v", c, err)
	}
}

// submitBrowserContract submits a pending project contract for the fixture's
// live launch, as the Marshal does before the owner accepts.
func submitBrowserContract(t *testing.T, w *Workspace, child *memoryTestChild, id, submission string) store.ProjectContractSubmission {
	t.Helper()
	var inventory store.ProjectContractInventoryPage
	if err := json.Unmarshal([]byte(child.call(t, "marshal_project_contract_inventory", map[string]any{"limit": 1}, true)), &inventory); err != nil {
		t.Fatal(err)
	}
	draft := store.ProjectContractSubmission{Action: "project-contract", Contract: projectcontext.Contract{FormatVersion: projectcontext.FormatVersion, Project: w.runtime.ProjectContractBinding(), ID: id, Revision: 1, Purpose: "Wake test", Components: []projectcontext.Component{{ID: "core", Responsibility: "Core", Paths: []string{"main.go"}}}, Invariants: []string{"none"}, Required: []projectcontext.MemoryRef{}, ReviewedInventoryDigest: inventory.CompletenessDigest}}
	child.call(t, "marshal_project_contract_submit", map[string]any{"submission_id": submission, "proposal": draft}, true)
	return draft
}

// nudgesSent counts the nudges among the chat's messages, once it has want of
// them.
func nudgesSent(t *testing.T, w *Workspace, want int) (n int, other []string) {
	t.Helper()
	for _, text := range sentToChat(t, w, want) {
		if text == browserAcceptNudge {
			n++
		} else {
			other = append(other, text)
		}
	}
	return n, other
}

// A recorded browser Accept wakes an open Marshal chat exactly once, with
// the fixed nudge and nothing that binds or accepts.
func TestBrowserAcceptWakesMarshalChatOnce(t *testing.T) {
	w, _, cfg := liveMCPFixture(t)
	child := memoryChild(t, w.runtime.ProjectRoot(), &cfg)
	submitBrowserContract(t, w, child, "wake", "wake-contract")
	state := browserAcceptState(1)
	if err := w.beforeBrowserAccept()(t.Context(), state); err != nil {
		t.Fatal(err)
	}
	if n, _ := nudgesSent(t, w, 0); n != 0 {
		t.Fatal("the nudge was sent before the Accept was saved")
	}
	w.browserAccepted(state)
	n, other := nudgesSent(t, w, 1)
	if n != 1 || len(other) != 0 {
		t.Fatalf("nudges %d, other messages %q", n, other)
	}
	if strings.Contains(browserAcceptNudge, "instruction_ref") || strings.Contains(browserAcceptNudge, "accept architecture") {
		t.Fatalf("the nudge carries a binding or the instruction text: %q", browserAcceptNudge)
	}
}

// Without an open Marshal chat nothing is sent; the inbox note waits.
func TestBrowserAcceptWithoutChatSendsNoNudge(t *testing.T) {
	w, _, cfg := liveMCPFixture(t)
	child := memoryChild(t, w.runtime.ProjectRoot(), &cfg)
	submitBrowserContract(t, w, child, "quiet", "quiet-contract")
	state := browserAcceptState(1)
	if err := w.beforeBrowserAccept()(t.Context(), state); err != nil {
		t.Fatal(err)
	}
	// The chat is closed by the time the Accept is saved.
	chat := openedChat(t, w)
	w.stopNativeChat()
	if w.nativeChatShown() {
		t.Fatal("a Marshal chat is still open")
	}
	w.browserAccepted(state)
	if len(chat.texts()) != 0 || len(w.sayEchoList()) != 0 {
		t.Fatalf("sent with no chat open: %q %+v", chat.texts(), w.sayEchoList())
	}
	if raw, _ := os.ReadFile(inboxPath(w.runtime.ProjectRoot(), "marshal")); !strings.Contains(string(raw), "instruction_ref=browser:") {
		t.Fatalf("the inbox note is missing: %s", raw)
	}
}

// The nudge sentence is a wake-up, never an acceptance: typing it in the
// chat, sending it through the say path, or offering it as an instruction
// records nothing, and the Marshal's allow is still refused.
func TestBrowserAcceptNudgeAcceptsNothing(t *testing.T) {
	w, _, cfg := liveMCPFixture(t)
	child := memoryChild(t, w.runtime.ProjectRoot(), &cfg)
	submitBrowserContract(t, w, child, "nudge-only", "nudge-contract")
	if store.ArchitectureAcceptanceInstruction(browserAcceptNudge) {
		t.Fatal("the nudge is an acceptance instruction")
	}
	tr := ownerTypes(t, w, browserAcceptNudge, time.Now().UTC().Add(time.Millisecond))
	w.observeAuthenticatedMarshalProposals(tr)
	w.sayToMarshal(t.Context(), browserAcceptNudge)
	session := openedChat(t, w).SessionID()
	if _, _, err := w.runtime.RecordProjectContractOperatorInstruction(t.Context(), session, w.proposalLaunchID(), "browser:nudge", browserAcceptNudge, time.Now().UTC()); err == nil {
		t.Fatal("the nudge was recorded as the owner's instruction")
	}
	if c, err := w.readPendingContract(t.Context()); err != nil || c == nil {
		t.Fatalf("the nudge consumed the pending contract: %v %v", c, err)
	}
	if raw, _ := os.ReadFile(inboxPath(w.runtime.ProjectRoot(), "marshal")); strings.Contains(string(raw), "instruction_ref=") {
		t.Fatalf("the nudge produced an instruction: %s", raw)
	}
	authorizeTestMemory(t, w, cfg, true) // routed: it waits for the owner
	var receipt projectContractMCPReceipt
	if err := json.Unmarshal([]byte(child.call(t, "marshal_project_contract_receipt", map[string]string{"submission_id": "nudge-contract"}, true)), &receipt); err != nil {
		t.Fatal(err)
	}
	if receipt.Accepted || receipt.Current {
		t.Fatalf("the nudge let the Marshal accept the contract: %+v", receipt)
	}
}

// After the browser Accept the footer no longer says the page is opening.
func TestBrowserAcceptClearsTheOpeningAnswer(t *testing.T) {
	w, _, _ := liveMCPFixture(t)
	w.memoryAnswer(architectureOpening, false)
	w.browserAccepted(browserAcceptState(1))
	w.mu.RLock()
	answer := w.answer
	w.mu.RUnlock()
	if answer == architectureOpening {
		t.Fatalf("footer still says %q after Accept", answer)
	}
}

// With a confirmed Goal but no project contract accepted or waiting, opening
// the architecture runs no model turn and does not fail with a raw code: it
// says plainly that the Marshal's summary is missing and asks the open
// Marshal chat to send it.
func TestArchitectureWithoutContractAsksMarshalForSummary(t *testing.T) {
	w, _, _ := liveMCPFixture(t)
	bin := t.TempDir()
	marker := filepath.Join(t.TempDir(), "model-turn")
	for _, name := range []string{"codex", "claude"} {
		// Since v0.9.13 the strong-model gate reads the model catalogue
		// first; those probes are no model turn, so only a real turn
		// touches the marker.
		if err := os.WriteFile(filepath.Join(bin, name), []byte(roleCLI("1.0.0")+"touch "+marker+"\nexit 3\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	InvalidateProbeCache()
	t.Cleanup(InvalidateProbeCache)
	checkRoleFixture(t, w, "codex", "1.0.0")
	checkRoleFixture(t, w, "claude", "1.0.0")
	ownerCtx, err := w.marshalOperationOwnerContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.runtime.CommandCreateGoal(ownerCtx, app.CommandEnvelope{ProjectID: w.runtime.ProjectIdentity(), SessionID: w.sessionID, TargetID: "GOAL-arch", IdempotencyKey: "goal-arch"}, "Build a voice assistant"); err != nil {
		t.Fatal(err)
	}
	session, err := w.startArchitectureReviewSession(ownerCtx, w.runtime, "codex", "")
	if session != nil || !errors.Is(err, errArchitectureAwaitsSummary) {
		t.Fatalf("session %v, err %v", session, err)
	}
	if strings.Contains(err.Error(), "REQUIRED_CONTEXT") || !strings.Contains(err.Error(), "it was asked to send it now") {
		t.Fatalf("not plain: %v", err)
	}
	if plain := plainArchitectureError(err); !strings.HasPrefix(plain, "the Marshal has not sent the project summary yet") {
		t.Fatalf("Board answer: %q", plain)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("a model turn ran without an accepted contract")
	}
	asked := 0
	sent := sentToChat(t, w, 1)
	for _, text := range sent {
		if text == projectSummaryRequest {
			asked++
		}
	}
	if asked != 1 {
		t.Fatalf("Marshal asked %d times: %q", asked, sent)
	}
}

// A refused contract draft tells the Marshal the exact path to fix, through
// the real MCP transport, not the masked general sentence.
func TestContractSubmitRefusalNamesTheBadPath(t *testing.T) {
	w, _, cfg := liveMCPFixture(t)
	child := memoryChild(t, w.runtime.ProjectRoot(), &cfg)
	var inventory store.ProjectContractInventoryPage
	if err := json.Unmarshal([]byte(child.call(t, "marshal_project_contract_inventory", map[string]any{"limit": 1}, true)), &inventory); err != nil {
		t.Fatal(err)
	}
	draft := store.ProjectContractSubmission{Action: "project-contract", Contract: projectcontext.Contract{FormatVersion: projectcontext.FormatVersion, Project: w.runtime.ProjectContractBinding(), ID: "ultron", Revision: 1, Purpose: "Voice assistant", Components: []projectcontext.Component{{ID: "voice", Responsibility: "Listen", Paths: []string{"ultron/"}}}, Invariants: []string{"Ask before destructive commands"}, Required: []projectcontext.MemoryRef{}, ReviewedInventoryDigest: inventory.CompletenessDigest}}
	msg := child.call(t, "marshal_project_contract_submit", map[string]any{"submission_id": "bad-path", "proposal": draft}, false)
	for _, want := range []string{`"voice"`, `path "ultron/"`, "no trailing", "submit again"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("refusal lacks %q: %s", want, msg)
		}
	}
	draft.Contract.Components[0].Paths = []string{"ultron"}
	child.call(t, "marshal_project_contract_submit", map[string]any{"submission_id": "good-path", "proposal": draft}, true)
}

// A draft that leaves contract.project out is bound to this project, and one
// naming another project is refused with that reason. Both used to come back
// as "the project changed", which no re-read could fix (seen live: fifteen
// identical retries before the Marshal gave up).
func TestContractSubmitBindsAnOmittedProject(t *testing.T) {
	w, _, cfg := liveMCPFixture(t)
	child := memoryChild(t, w.runtime.ProjectRoot(), &cfg)
	var inventory store.ProjectContractInventoryPage
	if err := json.Unmarshal([]byte(child.call(t, "marshal_project_contract_inventory", map[string]any{"limit": 1}, true)), &inventory); err != nil {
		t.Fatal(err)
	}
	draft := store.ProjectContractSubmission{Action: "project-contract", Contract: projectcontext.Contract{FormatVersion: projectcontext.FormatVersion, Project: projectcontext.ProjectBinding{CanonicalID: "PROJECT-elsewhere", StorageID: "PROJECT-local"}, ID: "ultron", Revision: 1, Purpose: "Voice assistant", Components: []projectcontext.Component{{ID: "voice", Responsibility: "Listen", Paths: []string{"ultron"}}}, Invariants: []string{"Ask before destructive commands"}, Required: []projectcontext.MemoryRef{}, ReviewedInventoryDigest: inventory.CompletenessDigest}}
	msg := child.call(t, "marshal_project_contract_submit", map[string]any{"submission_id": "other-project", "proposal": draft}, false)
	if strings.Contains(msg, "changed while") || !strings.Contains(msg, "contract.project: must be") || !strings.Contains(msg, w.runtime.ProjectContractBinding().CanonicalID) {
		t.Fatalf("another project's draft was not refused with its reason: %s", msg)
	}
	draft.Contract.Project = projectcontext.ProjectBinding{}
	child.call(t, "marshal_project_contract_submit", map[string]any{"submission_id": "no-project", "proposal": draft}, true)
	if reason := w.browserAcceptBlocked()(); reason != "" {
		t.Fatalf("the draft without contract.project is not pending for Accept: %q", reason)
	}
}

// Once a contract is accepted, a new revision the Marshal submits waits for
// the owner like the first draft did: opening the architecture shows that
// revision, not the accepted page, and its Accept binds that revision so the
// Marshal's allow makes it current. A revision that does not name what it
// supersedes could never be accepted, so its submit is refused and says why.
// startReviewAfterWorkspacePreparation opens the test's own review of the
// pending contract. A submitted contract also makes the workspace prepare that
// same review in the background for its decision card (through the guarded
// marshalArchitectureBound path, which never runs two at once). A direct start
// here can meet that preparation's lease, so the test lets it finish and closes
// the review it left before taking the lease itself.
func startReviewAfterWorkspacePreparation(t *testing.T, w *Workspace) *app.ArchitectureReviewSession {
	t.Helper()
	m := w.marshalSession()
	deadline := time.Now().Add(10 * time.Second)
	for {
		m.mu.Lock()
		starting, prepared := m.architectureStarting, m.architecture
		m.architecture = nil
		m.mu.Unlock()
		if prepared != nil {
			_ = prepared.Close()
			<-prepared.Done
		}
		if !starting {
			session, err := w.startArchitectureReviewSession(t.Context(), w.runtime, "codex", "")
			if err == nil {
				return session
			}
			if !errors.Is(err, app.ErrRuntimeOwned) || time.Now().After(deadline) {
				t.Fatal(err)
			}
		} else if time.Now().After(deadline) {
			t.Fatal("the workspace kept preparing a review")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestBrowserReviewShowsPendingRevisionOfAcceptedContract(t *testing.T) {
	w, _, cfg := liveMCPFixture(t)
	child := memoryChild(t, w.runtime.ProjectRoot(), &cfg)
	submit := func(revision int64, supersedes store.AcceptedProjectContract, purpose, submission string, linked bool) (store.ProjectContractSubmission, string) {
		t.Helper()
		var inventory store.ProjectContractInventoryPage
		if err := json.Unmarshal([]byte(child.call(t, "marshal_project_contract_inventory", map[string]any{"limit": 1}, true)), &inventory); err != nil {
			t.Fatal(err)
		}
		draft := store.ProjectContractSubmission{Action: "project-contract", ExpectedVersion: supersedes.Version, Contract: projectcontext.Contract{FormatVersion: projectcontext.FormatVersion, Project: w.runtime.ProjectContractBinding(), ID: "ultron-architecture", Revision: revision, Purpose: purpose, Components: []projectcontext.Component{{ID: "core", Responsibility: purpose, Paths: []string{"main.go"}}}, Invariants: []string{"none"}, Required: []projectcontext.MemoryRef{}, ReviewedInventoryDigest: inventory.CompletenessDigest}}
		if linked && supersedes.Version > 0 {
			draft.Contract.SupersedesDigest, draft.Contract.RevisionReason = supersedes.Digest, "owner asked for a change"
		}
		return draft, child.call(t, "marshal_project_contract_submit", map[string]any{"submission_id": submission, "proposal": draft}, linked)
	}
	acceptInBrowser := func(draft store.ProjectContractSubmission, submission string) store.AcceptedProjectContract {
		t.Helper()
		// The journaled contract is the draft with the facts Marshal wrote
		// into it; its digest is the one the submit answer named.
		var answer projectContractMCPReceipt
		if err := json.Unmarshal([]byte(child.call(t, "marshal_project_contract_receipt", map[string]string{"submission_id": submission}, true)), &answer); err != nil || answer.Contract.Digest == "" {
			t.Fatalf("no receipt for %s: %v", submission, err)
		}
		digest := answer.Contract.Digest
		session := startReviewAfterWorkspacePreparation(t, w)
		defer func() { _ = session.Close(); <-session.Done }()
		location, err := url.Parse(session.URL)
		if err != nil {
			t.Fatal(err)
		}
		token := location.Query().Get("token")
		call := func(body map[string]any) (map[string]any, int) {
			t.Helper()
			method, payload := http.MethodGet, ""
			if body != nil {
				method = http.MethodPost
				raw, _ := json.Marshal(body)
				payload = string(raw)
			}
			request, _ := http.NewRequest(method, "http://"+location.Host+"/api/review", strings.NewReader(payload))
			request.Header.Set("Authorization", "Bearer "+token)
			if body != nil {
				request.Header.Set("Origin", "http://"+location.Host)
			}
			response, err := http.DefaultClient.Do(request)
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			var state map[string]any
			_ = json.NewDecoder(response.Body).Decode(&state)
			return state, response.StatusCode
		}
		state, _ := call(nil)
		graph := state["architecture"].(map[string]any)
		source := graph["source_contract"].(map[string]any)
		if source["revision"] != float64(draft.Contract.Revision) || source["digest"] != digest || graph["purpose"] != draft.Contract.Purpose || state["approved"] != false {
			t.Fatalf("page does not show pending revision %d: approved=%v %v", draft.Contract.Revision, state["approved"], graph)
		}
		_ = os.Remove(inboxPath(w.runtime.ProjectRoot(), "marshal"))
		accepted, status := call(map[string]any{"protocol_version": architecturereview.Version, "action": "approve", "revision": state["revision"], "digest": state["digest"], "ui_digest": state["ui_digest"], "language": state["language"], "builders_digest": state["builders_digest"]})
		if status != http.StatusOK || accepted["approved"] != true {
			t.Fatalf("Accept of revision %d: %d %v", draft.Contract.Revision, status, accepted["error"])
		}
		want := fmt.Sprintf("contract_id=ultron-architecture; revision=%d; digest=%s", draft.Contract.Revision, digest)
		var inbox string
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline) && !strings.Contains(inbox, "Continue work on the confirmed goal. Delivery checks the current accepted architecture."); time.Sleep(20 * time.Millisecond) {
			raw, _ := os.ReadFile(inboxPath(w.runtime.ProjectRoot(), "marshal"))
			inbox = string(raw)
		}
		if !strings.Contains(inbox, want) {
			t.Fatalf("Accept did not bind revision %d: %s", draft.Contract.Revision, inbox)
		}
		authorizeTestMemory(t, w, cfg, true) // the Marshal's own allow Decision
		var receipt projectContractMCPReceipt
		if err := json.Unmarshal([]byte(child.call(t, "marshal_project_contract_receipt", map[string]string{"submission_id": submission}, true)), &receipt); err != nil {
			t.Fatal(err)
		}
		current, err := w.store.ReadAcceptedProjectContract(t.Context(), draft.Contract.Project)
		if err != nil || !receipt.Accepted || !receipt.Current || current.Digest != digest || current.Contract.Revision != draft.Contract.Revision {
			t.Fatalf("revision %d not current after the browser Accept: %+v %+v %v", draft.Contract.Revision, receipt, current, err)
		}
		return current
	}
	draft, _ := submit(1, store.AcceptedProjectContract{}, "First draft", "rev-1", true)
	first := acceptInBrowser(draft, "rev-1")
	if _, msg := submit(2, first, "Unlinked revision", "rev-2-unlinked", false); !strings.Contains(msg, "contract.supersedes_digest") || !strings.Contains(msg, "contract.revision_reason") {
		t.Fatalf("unlinked revision refusal does not say what to fix: %s", msg)
	}
	if c, err := w.readPendingContract(t.Context()); err != nil || c != nil {
		t.Fatalf("refused revision waits for the owner: %+v %v", c, err)
	}
	draft, _ = submit(2, first, "Second revision", "rev-2", true)
	acceptInBrowser(draft, "rev-2")
}

// A live Marshal chat whose provider wrote no history MARSHAL reads (Claude
// Code started with an inherited CLAUDE_CODE_CHILD_SESSION saves no
// transcript) never has its conversation ID captured. It still holds the live
// MCP launch its contract was submitted under, and the owner's Accept binds to
// that launch instead of being refused with "Open the Marshal chat".
func TestBrowserAcceptBindsLiveChatWithoutCapturedSession(t *testing.T) {
	w, l, cfg := liveMCPFixture(t)
	openedChat(t, w).setSession("")
	w.proposalMCP.mu.Lock()
	l.session = ""
	w.proposalMCP.mu.Unlock()
	if got := w.boundMarshalArchitectureSource(); got != "launch:"+l.id {
		t.Fatalf("live chat without a captured session is unbound: %q", got)
	}
	child := memoryChild(t, w.runtime.ProjectRoot(), &cfg)
	var inventory store.ProjectContractInventoryPage
	if err := json.Unmarshal([]byte(child.call(t, "marshal_project_contract_inventory", map[string]any{"limit": 1}, true)), &inventory); err != nil {
		t.Fatal(err)
	}
	draft := store.ProjectContractSubmission{Action: "project-contract", Contract: projectcontext.Contract{FormatVersion: projectcontext.FormatVersion, Project: w.runtime.ProjectContractBinding(), ID: "ARCH-unsessioned", Revision: 1, Purpose: "Accepted from a chat with no captured session", Components: []projectcontext.Component{{ID: "core", Responsibility: "Core", Paths: []string{"src"}}}, Invariants: []string{"Owner accepts in the browser"}, Required: []projectcontext.MemoryRef{}, ReviewedInventoryDigest: inventory.CompletenessDigest}}
	child.call(t, "marshal_project_contract_submit", map[string]any{"submission_id": "unsessioned-contract", "proposal": draft}, true)
	if err := ownerPressesAccept(t, w); err != nil {
		t.Fatalf("Accept refused for the live bound chat: %v", err)
	}
	raw, err := os.ReadFile(inboxPath(w.runtime.ProjectRoot(), "marshal"))
	if err != nil || !strings.Contains(string(raw), "contract_id=ARCH-unsessioned; revision=1") {
		t.Fatalf("instruction not recorded: %s %v", raw, err)
	}
	// Without that launch the chat binds nothing, and the refusal says why.
	w.revokeProposalLease(l)
	err = ownerPressesAccept(t, w)
	if err == nil || !strings.Contains(err.Error(), "neither a conversation ID nor a live proposal connection") {
		t.Fatalf("unbound chat Accept: %v", err)
	}
}

func submitArchitectureCardRequest(t *testing.T, state map[string]any, call func(map[string]any) (map[string]any, int)) {
	t.Helper()
	var diagram string
	var version any
	for id, value := range state["layouts"].(map[string]any) {
		layout := value.(map[string]any)
		for _, node := range layout["nodes"].([]any) {
			if node.(map[string]any)["id"] == "cli" {
				diagram, version = id, layout["version"]
			}
		}
	}
	if diagram == "" {
		t.Fatal("review has no drawing of the CLI")
	}
	submitted, status := call(map[string]any{
		"protocol_version": architecturereview.Version, "action": "submit",
		"revision": state["revision"], "digest": state["digest"], "ui_digest": state["ui_digest"], "language": state["language"],
		"target":       map[string]any{"kind": "component", "id": "cli", "diagram_id": diagram, "layout_version": version},
		"request_type": "comment", "comment": "How does the CLI use greet?",
	})
	if status != http.StatusOK {
		t.Fatalf("submit architecture request: %d %v", status, submitted)
	}
}

func testArchitectureCardRequestActions(t *testing.T, w *Workspace, digest string) {
	t.Helper()
	gate := ownerGate{key: "architecture:fixture", kind: decisionArchitecture, contractDigest: digest}
	// Retry and withdraw belong to the review page. The terminal only opens it.
	card := w.architectureDecision(gate, time.Now()).card
	if len(card.Actions) != 1 || card.Actions[0].Key != "o" {
		t.Fatalf("architecture actions %+v", card.Actions)
	}
	session := w.liveArchitectureReview(gate)
	initial := session.RequestControl()
	if !initial.Withdraw || !initial.Retry || !initial.BlocksAccept {
		t.Fatalf("running request's card controls: %+v", initial)
	}
	if err := session.ActOnRequest(t.Context(), "retry", initial.ID); err != nil {
		t.Fatal(err)
	}
	chatWaitFor(t, "retried architecture request", func() bool { return session.RequestControl().ID != initial.ID })
	if err := session.ActOnRequest(t.Context(), "withdraw", session.RequestControl().ID); err != nil {
		t.Fatal(err)
	}
	chatWaitFor(t, "withdrawn architecture request", func() bool { return !session.RequestControl().BlocksAccept })
	if req := session.RequestControl(); req.Withdraw || req.Status != "withdrawn" {
		t.Fatalf("withdrawn request's card controls: %+v", req)
	}
}

// The Accept wakes the Marshal only when something is left for it: not in a run
// that goes on, but in the same run when the architecture could not be applied,
// and while planning waits for it.
func TestAcceptWakesTheMarshalOnlyWhenItIsNeeded(t *testing.T) {
	for name, tc := range map[string]struct {
		state   marshal.RunState
		applied bool
		want    int
	}{
		"the run goes on":                  {marshal.Dispatching, true, 0},
		"the run goes on, but not applied": {marshal.Dispatching, false, 1},
		"planning waits":                   {marshal.Drafting, true, 1},
	} {
		t.Run(name, func(t *testing.T) {
			w, _, cfg := liveMCPFixture(t)
			child := memoryChild(t, w.runtime.ProjectRoot(), &cfg)
			if tc.applied {
				submitBrowserContract(t, w, child, "needed", "needed-contract")
			}
			run := marshal.Run{PlanID: "plan", PlanVersion: 1, Settings: marshal.DefaultSettings(), State: tc.state, Tasks: []marshal.Task{{PlanTaskID: "one", Worker: "codex", State: marshal.Queued}}}
			run.Settings.WorkMode = marshal.WorkModeAuto
			w.setMarshalPanel(newMarshalPanel("RUN-accept", "codex", run, "running"))
			if goesOn := tc.state == marshal.Dispatching; w.runGoesOn() != goesOn {
				t.Fatalf("the run goes on by itself: %v", !goesOn)
			}
			if tc.applied {
				if err := ownerPressesAccept(t, w); err != nil {
					t.Fatal(err)
				}
			} else {
				w.finishArchitectureAcceptance(false, 1, nil, &app.OperatorInstructionBinding{Ref: "browser:test", ID: "needed", Revision: 1, Digest: "sha256:other"}, "in the browser")
			}
			n, _ := nudgesSent(t, w, tc.want)
			if tc.want == 0 {
				time.Sleep(3 * sayPoll) // nothing may come, so there is no state to wait for
				n, _ = nudgesSent(t, w, 0)
			}
			if n != tc.want {
				t.Fatalf("the Marshal was woken %d times, want %d", n, tc.want)
			}
		})
	}
}
