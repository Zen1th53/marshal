package app

import (
	"context"
	"errors"
	"fmt"
	providerspec "github.com/Zen1th53/marshal/internal/adapter/provider"
	"github.com/Zen1th53/marshal/internal/statepath"
	"maps"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/constitution"
	"github.com/Zen1th53/marshal/internal/harness"
	"github.com/Zen1th53/marshal/internal/hostgit"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/marshal/driver/openacp"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/projectcontext"
	"github.com/Zen1th53/marshal/internal/sandbox"
	"github.com/Zen1th53/marshal/internal/sessionmcp"
	"github.com/Zen1th53/marshal/internal/verification"
	"github.com/Zen1th53/marshal/internal/workerlaunch"
)

// MarshalWiring is what a surface supplies to run a real Marshal plan.
type MarshalWiring struct {
	// SessionID selects an existing canonical goal for the first planning turn.
	// It supplies no goal approval or worker execution authority.
	SessionID string
	// Provider is the Marshal model's CLI: "codex", "claude" or "agy".
	Provider string
	// RunManagementOnly permits a missing planner for an existing run.
	// The service retains the constitutional gate but has no model or drivers.
	RunManagementOnly bool
	// TurnModel names the model the Marshal's turns run on provider: the
	// model the surface's Marshal chat runs. nil leaves each CLI's default
	// (OpenCode: the owner's saved model).
	TurnModel func(ctx context.Context, provider string) string
	// Approver returns the person who approved purpose ("plan", "close",
	// "task") for runID. It must answer only from an approval the person
	// actually gave on this surface, and fail otherwise.
	Approver func(ctx context.Context, runID, purpose string) (string, error)
}

// MarshalWired returns the project Marshal service connected to real
// workers, the Marshal model, the constitutional gate and verification.
//
// Every input the gate sees is something the runtime observed. Native CLI
// workers run under the user's own subscription, which MARSHAL does not
// govern step by step, so harness governance is reported as unverified and
// the gate operates in its reduced mode instead of assuming control it does
// not have.
func (r *Runtime) MarshalWired(w MarshalWiring) (*MarshalService, error) {
	s := r.Marshal()
	if s == nil {
		return nil, errors.New("marshal: no project is open")
	}
	if w.RunManagementOnly && w.Provider == "" && w.Approver != nil {
		s.GateState = s.observedGateState
		s.ApprovalActor = w.Approver
		return s, nil
	}
	if spec, ok := providerspec.Lookup(w.Provider); ok {
		if !providerspec.CanBeMarshal(spec.ID) {
			return nil, errors.New(providerspec.OpenCodeWorkerOnly)
		}
		w.Provider = spec.ID
	}
	if !slices.Contains(MarshalProviders(), w.Provider) {
		return nil, fmt.Errorf("marshal: unsupported Marshal model provider %q", w.Provider)
	}
	if w.Approver == nil {
		return nil, errors.New("marshal: an approval source is required")
	}
	s.ModelProvider = w.Provider
	s.TurnModel = w.TurnModel
	s.Reviewer = "marshal:" + w.Provider
	s.Model = &MarshalCLI{Provider: w.Provider, Dir: s.Repository, ProjectID: string(s.CanonicalPlanProjectID()), runtime: r, service: s, requiredGoalSession: w.SessionID, ProjectContext: s.ProjectContext, ConfigureKnowledgeMCP: s.ConfigureKnowledgeMCP, TurnModel: s.TurnModel}
	s.ApprovalActor = w.Approver
	s.ProbeWorker = func(ctx context.Context, worker string) error {
		_, _, err := r.currentHarnessProfile(ctx, worker)
		return err
	}
	s.InstalledVersion = installedCLIVersion
	s.HandInGuard = r.guardHoneypotHandIn
	// Every role runs in a session of its own. The cross-reviewer and
	// the verifier are started fresh, never resumed from the Marshal's or a
	// worker's conversation, so none of them judges work it saw being made.
	// That fresh session is what makes them independent: a provider that did
	// none of the work is preferred, and otherwise the worker's own provider
	// reviews or verifies in a new session, recorded as such.
	s.CrossReview = func(ctx context.Context, task marshal.Task, handin marshal.HandIn, control marshal.Control) (marshal.Review, string, error) {
		primary, _ := ctx.Value(primaryReviewProviderKey{}).(string)
		return s.reviewWithProvider(ctx, primary, "cross-review", task, handin, control)
	}
	// Runtime checks and an independent model must both accept the integrated
	// commit. A new model session is used for each verification decision.
	s.VerifierProvider = func(ctx context.Context, run marshal.Run) (string, error) {
		provider, _, _, err := s.independentVerifierModel(ctx, s.checkerRun(ctx, run), func(p string) (string, bool) { return s.checkUnusable(run, p) })
		return provider, err
	}
	s.IndependentVerify = func(ctx context.Context, run marshal.Run, head string, session verification.Session) (marshal.VerifierEvidence, error) {
		provider, id, _, err := s.independentVerifierModel(ctx, s.checkerRun(ctx, run), func(p string) (string, bool) { return s.checkUnusable(run, p) })
		if err != nil {
			return marshal.VerifierEvidence{}, err
		}
		cli := s.knowledgeRoleCLI(provider, filepath.Join(s.Worktrees, integrationTaskID(marshalRunID(run), run)))
		cli.roleModel = id
		s.warnRoleModel("final checker", provider, cli.ownerTurnModel(ctx))
		s.noteRoleStarted("The final checker", provider, id)
		return cli.VerifyEvidence(ctx, run, head, session)
	}
	binary := func(name string) string {
		path, _ := project.FindBinary(name)
		return path
	}
	s.Drivers = hostWorkerDrivers(hostEditionDefault, binary)
	routeWorkers(s.Drivers, func(line string) {
		if s.RecordActivity != nil {
			s.RecordActivity(line)
		}
	})
	for provider, d := range s.Drivers {
		s.Drivers[provider] = configureWorkerLaunch(d, func(ctx context.Context, req driver.Request, args, env []string) ([]string, []string, func(), error) {
			binding, revoke, err := r.openKnowledgeReadLease(ctx, taskArtifactID(req.RunID, req.Task), req.Worktree)
			if err != nil {
				return nil, nil, nil, err
			}
			leaseCtx := sessionmcp.WithWorker(ctx, r.layout.Root, binding.TaskID, binding.LeaseID)
			args = workerEffortArgs(req.Task, args)
			args, env, closeTransport, err := sessionmcp.Configure(leaseCtx, nativeKnowledgeProvider(req.Task.Worker), args, env)
			if err != nil {
				revoke()
				return nil, nil, nil, err
			}
			if req.Task.Worker == "agy" || req.Task.Worker == "antigravity" {
				for i, arg := range args {
					if arg == req.Brief {
						args[i] += "\nMARSHAL_KNOWLEDGE_MCP contains a JSON argv array for this invocation's bound stdio MCP relay. Use that relay through your shell tool to call project_overview, find_symbol, references, related_files, project_search or project_context. Keep one relay session open while querying. Its project, task and lease are fixed by the runtime.\n"
					}
				}
			}
			return args, env, func() { closeTransport(); revoke() }, nil
		})
	}
	governedRun := r.marshalGovernedRun(s)
	s.GovernedDrivers = hostWorkerDrivers(hostEditionGoverned, func(string) string { return "" })
	for provider, d := range s.GovernedDrivers {
		governed := d.(driver.Governed)
		governed.Run, governed.Check = governedRun, r.governedHandInCheck
		s.GovernedDrivers[provider] = governed
	}
	s.GovernedDrivers["claude-code"] = s.GovernedDrivers["claude"]
	s.GateState = s.observedGateState
	s.Verify = s.verifyByChecks
	r.wirePrivateProcess05Wait(s)
	r.wireCodeEvidence(s)
	return s, nil
}

// configureWorkerLaunch gives a worker driver Marshal's settings for each
// launch. A driver that starts no provider CLI of its own takes none.
func configureWorkerLaunch(d driver.Driver, configure func(context.Context, driver.Request, []string, []string) ([]string, []string, func(), error)) driver.Driver {
	switch d := d.(type) {
	case driver.Native:
		d.ConfigureLaunch = configure
		return d
	case *openacp.Driver:
		d.ConfigureLaunch = configure
	}
	return d
}

// stagedBuilderKey is scoped to the pre-commit gate for a provider switch.
type stagedBuilderKey struct{}

// observedGateState reports what the runtime knows at decision time.
//
// AuthorizedActor derives from the user's plan approval: the runtime acts
// only on a run the person approved. Evidence for a task decision is filled
// in by the acceptance evaluation from the hand-in itself; for a close
// (no task) it is present and fresh because Close verifies the integrated
// head immediately before asking the gate. Sandbox and network enforcement
// are reported false because MARSHAL does not provide them to native
// workers; the Marshal decision domains do not require them.
func (s *MarshalService) observedGateState(ctx context.Context, runID, taskID string) (constitution.RuntimeState, error) {
	run, _, err := s.load(ctx, runID)
	if err != nil {
		return constitution.RuntimeState{}, err
	}
	approved := run.State != marshal.Drafting && run.PlanVersion > 0
	state := constitution.RuntimeState{AuthorizedActor: approved}
	if taskID == "" || taskID == "close" {
		// Closing is the runtime's own git operation; no harness is involved.
		// Close asks the gate with the pseudo task "close".
		state.EvidencePresent = true
		state.EvidenceFresh = true
		return state, nil
	}
	i := taskIndex(run, taskID)
	if i < 0 {
		return state, fmt.Errorf("marshal: task %s is not in run %s", taskID, runID)
	}
	task := run.Tasks[i]
	// Keep the persisted task mode and plan authority, but check the worker
	// about to be committed. The previous worker may no longer be available.
	if worker, ok := ctx.Value(stagedBuilderKey{}).(string); ok && worker != "" {
		task.Worker = worker
	}
	state.HarnessGovernance = s.workerTaskGovernance(ctx, task).State
	return state, nil
}

// workerGovernance assesses how far MARSHAL governs a worker's CLI, from the
// recorded capability probe and the installed version. A worker with no
// probe evidence is unverified: the gate will not accept its work until the
// harness has been probed.
func (s *MarshalService) workerGovernance(ctx context.Context, worker string) harness.GovernanceAssessment {
	installed := ""
	if s.InstalledVersion != nil {
		installed = s.InstalledVersion(ctx, worker)
	}
	profile, err := s.Store.GetHarnessProfile(ctx, marshalHarnessName(worker))
	if err != nil || profile == nil {
		p := model.HarnessProfile{Harness: marshalHarnessName(worker)}
		return harness.AssessGovernance(p, installed, s.clock())
	}
	return harness.AssessGovernance(*profile, installed, s.clock())
}

// A verified native capability contract cannot vouch for a governed task's
// isolation. Native tasks retain the CLI-owned controls they were approved for.
func (s *MarshalService) workerTaskGovernance(ctx context.Context, task marshal.Task) harness.GovernanceAssessment {
	g := s.workerGovernance(ctx, task.Worker)
	if task.Mode != marshal.Governed || !g.Governed() {
		return g
	}
	p, err := s.Store.GetHarnessProfile(ctx, marshalHarnessName(task.Worker))
	if err != nil || p == nil || (p.FeatureSupport["sandbox"] == model.StatusUnsupported || p.FeatureSupport["network"] == model.StatusUnsupported) && !(sandbox.HostExecutionPreferred() && p.FeatureSupport["host-execution"] == model.StatusNative) {
		g.State = constitution.GovernanceUnverified
		g.Reasons = append(g.Reasons, "Native capability evidence does not establish governed sandbox and network enforcement.")
	}
	return g
}

// marshalHarnessName maps a worker to its harness profile name.
func marshalHarnessName(worker string) string {
	return providerspec.HarnessName(worker)
}

// installedCLIVersion asks a worker's CLI for its version. `--version` is
// answered locally by every supported CLI and opens no provider session.
func installedCLIVersion(ctx context.Context, worker string) string {
	provider, ok := providerspec.ByHarness(worker)
	if !ok {
		return ""
	}
	binary, err := project.FindBinary(provider.Binary)
	if err != nil {
		return ""
	}
	versionCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(versionCtx, binary, "--version")
	// A child that outlives the command keeps its output open. Without a limit
	// a Stop would wait for that child for ever.
	cmd.WaitDelay = time.Second
	out, err := workerlaunch.Output(cmd)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(strings.SplitN(string(out), "\n", 2)[0])
}

// freshRoleCLI starts a role in a new model session. It carries no
// conversation to resume, which is what keeps the role from seeing any other
// role's work in progress.
func freshRoleCLI(provider, dir string) *MarshalCLI {
	return &MarshalCLI{Provider: provider, Dir: dir}
}

// installedMarshalProviders lists the model CLIs that can take a Marshal role
// on this machine.
func installedMarshalProviders() []string {
	var out []string
	for _, provider := range MarshalProviders() {
		if _, err := exec.LookPath(provider); err == nil {
			out = append(out, provider)
		}
	}
	return out
}

// pickIndependentProvider chooses the provider for an independent reviewer or
// verifier. A provider that differs from every worker is always preferred,
// and among those one that also differs from the Marshal's own (extra). Only
// when every installed provider is a worker's does the role fall back to a
// worker's provider, and sameProvider reports that so the caller can record
// the fallback in the evidence instead of leaving it silent.
func pickIndependentProvider(installed, workers []string, extra ...string) (provider string, sameProvider bool) {
	isIn := func(list []string, c string) bool {
		for _, a := range list {
			if a != "" && strings.EqualFold(a, c) {
				return true
			}
		}
		return false
	}
	for _, candidate := range installed {
		if !isIn(workers, candidate) && !isIn(extra, candidate) {
			return candidate, false
		}
	}
	for _, candidate := range installed {
		if !isIn(workers, candidate) {
			return candidate, false
		}
	}
	for _, w := range workers {
		if w != "" {
			return w, true
		}
	}
	for _, e := range extra {
		if e != "" {
			return e, false
		}
	}
	return "", false
}

// sameProviderAsWorker reports whether provider is one of the workers'.
func sameProviderAsWorker(provider string, workers ...string) bool {
	for _, w := range workers {
		if w != "" && providerHealthKey(w) == providerHealthKey(provider) {
			return true
		}
	}
	return false
}

// verifyByChecks verifies the integrated head by re-running every task's
// approved checks there. A check that fails or changes the tree fails
// verification; one that cannot run fails it only where NotRunCheckBlocks.
func (s *MarshalService) verifyMarshalIntegration(ctx context.Context, id string, run marshal.Run, head string) (verification.Session, verification.Binding, error) {
	if s.requiredCanonicalVerification != nil && !standaloneManualRun(run) {
		return s.requiredCanonicalVerification(ctx, id, run, head)
	}
	named, _ := goalWorkerChoice(run.GoalBinding)
	efforts, err := s.verifyGoalWorkerEffort(ctx, id, run, named)
	if err != nil {
		return verification.Session{}, verification.Binding{}, err
	}
	session, binding, err := s.Verify(ctx, run, head)
	session.WorkerStartEfforts = efforts
	return session, binding, err
}

func (s *MarshalService) verifyByChecks(ctx context.Context, run marshal.Run, head string) (verification.Session, verification.Binding, error) {
	return s.verifyByChecksWithProof(ctx, run, head, false, nil)
}

const skippedFinalTests = "Some integrated tests were not run."

// finalChecksNotRunText names the integrated checks that could not run and
// why, or says that some tests were skipped.
func finalChecksNotRunText(run marshal.Run) string {
	if text := checksNotRunText(run.FinalChecksNotRun); text != "" {
		return text
	}
	return skippedFinalTests
}

// errCheckDidNotRun marks an integrated check that could not run at all, on an
// unchanged checkout.
var errCheckDidNotRun = errors.New("check could not run")

// setFinalChecks records on the run how its integrated checks ran.
func setFinalChecks(run *marshal.Run, skipped bool, notRun []string) {
	run.FinalCheckSkipped, run.FinalChecksNotRun = skipped, notRun
}

// sessionChecksNotRun lists the session's checks that could not run and why.
func sessionChecksNotRun(session verification.Session) []string {
	var out []string
	for _, id := range slices.Sorted(maps.Keys(session.NotRunReasons)) {
		out = append(out, session.NotRunReasons[id])
	}
	return out
}

// receiptChecksNotRun lists the receipt's checks that could not run and why.
func receiptChecksNotRun(receipt verification.ChecksOnlyReceipt) []string {
	var out []string
	for _, o := range receipt.Observations {
		if o.Status == verification.StatusCouldNotRun {
			out = append(out, o.Reason)
		}
	}
	return out
}

// notRunChecksInstruction tells a final checker how to read a check that could
// not run at all; "" when every check ran.
func notRunChecksInstruction(session verification.Session) string {
	lines := sessionChecksNotRun(session)
	if len(lines) == 0 || marshal.NotRunCheckBlocks {
		return ""
	}
	return "These approved checks could not run at all: " + strings.Join(lines, "; ") + ". That is neither a pass nor a failure and alone is no reason to refuse. Judge the criteria they cover from the current files, and never say that these checks passed. "
}

func integratedCheckStatus(record marshal.CommandRecord) verification.Status {
	if record.CheckSkipped() {
		return verification.StatusSkipped
	}
	return verification.StatusPass
}

func (s *MarshalService) verifyByChecksWithProof(ctx context.Context, run marshal.Run, head string, proofRequired bool, efforts map[string]string) (verification.Session, verification.Binding, error) {
	runID := marshalRunID(run)
	dir := filepath.Join(s.Worktrees, integrationTaskID(runID, run))
	tree, err := gitMarshal(ctx, dir, "rev-parse", head+"^{tree}")
	if err != nil {
		return verification.Session{}, verification.Binding{}, err
	}
	binding := verification.Binding{ProjectID: s.ProjectID, GoalID: run.GoalBinding, PlanID: run.PlanID, RunID: runID, GoalRevision: 1, PlanVersion: run.PlanVersion, RunVersion: 1, TreeDigest: tree, EnvironmentDigest: "marshal-local"}
	governed := false
	for _, task := range run.Tasks {
		if task.Mode == marshal.Governed {
			governed = true
		}
	}
	proof, err := s.beginMarshalRuntimeProof(ctx, dir, run, head, tree, governed || proofRequired)
	if err != nil {
		return verification.Session{}, binding, err
	}
	if proof != nil {
		proof.WorkerStartEfforts = efforts
	}
	checks := map[string]verification.Status{}
	var notRun map[string]string
	for _, t := range run.Tasks {
		if marshal.TaskDropped(run, t) {
			continue
		}
		for i, c := range t.Checks {
			var status verification.Status
			var checkErr error
			var observed *marshal.CommandRecord
			if governed {
				if s.GovernedCheck == nil {
					checkErr = errors.New("governed integration sandbox runner unavailable")
				} else {
					var record marshal.CommandRecord
					record, checkErr = runIntegrationCheckObserved(s.timeChecks(ctx, "integration"), dir, head, c.Command, func(ctx context.Context, dir, command string) marshal.CommandRecord {
						return s.GovernedCheck(ctx, runID, t.PlanTaskID, t.Worker, dir, command)
					})
					observed = &record
				}
			} else {
				var record marshal.CommandRecord
				record, checkErr = runIntegrationCheckObserved(s.timeChecks(ctx, "integration"), dir, head, c.Command, nil)
				observed = &record
			}
			if errors.Is(checkErr, projectcontext.ErrChanged) {
				return verification.Session{}, binding, checkErr
			}
			id := fmt.Sprintf("%s#%d", t.PlanTaskID, i)
			switch {
			case errors.Is(checkErr, errCheckDidNotRun):
				status = verification.StatusCouldNotRun
				if notRun == nil {
					notRun = map[string]string{}
				}
				notRun[id] = checkNotRunLine(*observed)
			case checkErr != nil:
				status = verification.StatusFail
			default:
				status = integratedCheckStatus(*observed)
			}
			if err := s.appendMarshalRuntimeCheck(ctx, proof, id, t, c, observed, checkErr); err != nil {
				return verification.Session{}, binding, fmt.Errorf("check %s: %w", id, err)
			}
			checks[id] = status
		}
	}
	if len(checks) == 0 {
		return verification.Session{}, binding, errors.New("marshal: no approved checks to verify the integrated result")
	}
	if err := finishMarshalRuntimeProof(ctx, dir, proof, checks); err != nil {
		return verification.Session{}, binding, err
	}
	now := s.clock()
	return verification.Session{RuntimeProof: proof, WorkerStartEfforts: efforts, ID: "marshal-" + head, Version: 1, Binding: binding, RequiredChecks: checks, NotRunReasons: notRun, CreatedAt: now, UpdatedAt: now}, binding, nil
}

// marshalRunID recovers the run ID from the task branch naming the service
// uses: marshal/<run>/<task>.
func marshalRunID(run marshal.Run) string {
	for _, t := range run.Tasks {
		if parts := strings.Split(t.Branch, "/"); (len(parts) == 3 || len(parts) == 4) && parts[0] == statepath.RefName {
			return parts[1]
		}
	}
	return ""
}

// runIntegrationCheck runs one approved check in the integration worktree at
// head. A check that leaves the tree changed, or moves HEAD even with a clean
// tree, fails: later checks and the close would otherwise judge a commit
// that is not the one verified.
func runIntegrationCheck(ctx context.Context, dir, head, command string) error {
	return runIntegrationCheckWithRunner(ctx, dir, head, command, nil)
}
func runIntegrationCheckWithRunner(ctx context.Context, dir, head, command string, runner driver.CheckRunner) error {
	_, err := runIntegrationCheckObserved(ctx, dir, head, command, runner)
	return err
}
func runIntegrationCheckObserved(ctx context.Context, dir, head, command string, runner driver.CheckRunner) (marshal.CommandRecord, error) {

	checkCtx := ctx
	if runner != nil {
		checkCtx = driver.WithCheckRunner(ctx, runner)
	}
	result := driver.RunCheck(checkCtx, dir, head, command, driver.DefaultCheckTimeout)
	if err := ctx.Err(); err != nil && result.ExitCode != 0 {
		// Stopped from outside: that says nothing about the check.
		return result, err
	}
	if result.CheckCouldNotRun() && !result.CheckDidNotRun() {
		return result, fmt.Errorf("check could not run: %s", manualBuildText(command, 200))
	}

	status, err := gitMarshalStdout(ctx, dir, "status", "--porcelain", "--untracked-files=all")
	if err != nil {
		return result, err
	}
	if err := integrationFilesChanged(status); err != nil {
		return result, err
	}
	current, err := gitMarshal(ctx, dir, "rev-parse", "HEAD")
	if err != nil {
		return result, err
	}
	if current != head {
		return result, integrationHeadChanged(head, current)
	}
	if result.CheckDidNotRun() {
		return result, fmt.Errorf("%w: %s", errCheckDidNotRun, manualBuildText(command, 200))
	}
	if result.ExitCode != 0 {
		return result, fmt.Errorf("integration check failed: %s", result.Output)
	}
	return result, nil
}

func integrationFilesChanged(status string) error {
	if changes := hostgit.SourceStatusChanges(status); len(changes) > 0 {
		return projectcontext.ChangedBecause("integration status", "files changed in the integration worktree ("+dirtyNames(changes)+")")
	}
	return nil
}

func integrationHeadChanged(before, after string) error {
	return projectcontext.ChangedBecause("integration HEAD", fmt.Sprintf("the integration worktree's Git HEAD moved from %s to %s", before, after))
}

func (s *MarshalService) knowledgeRoleCLI(provider, root string) *MarshalCLI {
	cli := freshRoleCLI(provider, root)
	cli.ProjectContext = s.ProjectContext
	cli.ConfigureKnowledgeMCP = s.ConfigureKnowledgeMCP
	cli.TurnModel = s.TurnModel
	cli.service = s
	cli.runtime = s.runtime
	if s.runtime != nil {
		cli.ProjectID = s.runtime.ProjectIdentity()
	}
	return cli
}

// crossReviewProvider picks the provider for an independent cross-review.
// tried holds the worker's provider and any provider skipped for its limit.
// Another provider is preferred; when none is left the worker's own
// provider reviews in a fresh session of its own, which the review records.
func crossReviewProvider(installed, tried []string, marshalProvider, taskID string) (string, error) {
	if len(installed) == 0 {
		return "", fmt.Errorf("cross-review: no provider is available to review task %s", taskID)
	}
	provider, _ := pickIndependentProvider(installed, tried, marshalProvider)
	if !slices.Contains(installed, provider) {
		for _, eligible := range installed {
			if sameProviderAsWorker(eligible, tried...) {
				return eligible, nil
			}
		}
		provider = installed[0]
	}
	return provider, nil
}

// PlannerProviders filters the edition's role list without changing worker failover or reviews.
func PlannerProviders() []string {
	return slices.DeleteFunc(MarshalProviders(), func(p string) bool { return !providerspec.CanBeMarshal(p) })
}
