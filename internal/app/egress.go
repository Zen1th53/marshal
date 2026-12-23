package app

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/auth"
	"github.com/Zen1th53/marshal/internal/authz"
	"github.com/Zen1th53/marshal/internal/capability"
	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/netpolicy"
	"github.com/Zen1th53/marshal/internal/sandbox"
)

type runEgress struct {
	broker                                     *netpolicy.CredentialBroker
	boundCredential                            *boundCredentialLease
	harnessProbe                               bool
	started                                    time.Time
	id, parent, task, worker, provider, socket string
	allowlist                                  *netpolicy.RunAllowlist
	proxy                                      *netpolicy.EgressProxy
	stopWatch                                  context.CancelFunc
	watchDone                                  chan struct{}
	mu                                         sync.Mutex
	pending                                    map[string]bool
	signInExpired                              bool // read back from the notices
	// refused holds the socket refusals already in evidence. A worker that
	// retries a refused syscall in a loop must not flood the event store.
	refused map[string]bool
}

type EgressStatus struct {
	RunID, ParentRunID, TaskID, Worker, Provider string
	Allowed, Pending                             []string
	// SignInExpired says that the run met an expired Claude sign-in.
	SignInExpired bool
}

// AlertClaudeSignInExpired is the kind of the alert that asks the owner to renew
// the sign-in of Claude on this machine.
const AlertClaudeSignInExpired = "claude sign-in expired"

type EgressAlert struct {
	RunID, ParentRunID, TaskID, Worker, Endpoint, Message, Kind, State string
}

// SetEgressAlertSink is trusted workspace composition, with no grant authority.
// Errors keep the originating request refused; decisions remain in evidence.
func (r *Runtime) SetEgressAlertSink(sink func(EgressAlert) error) {
	r.egressMu.Lock()
	r.egressAlert = sink
	r.egressMu.Unlock()
}

func providerEndpoint(provider, modelName string) (string, error) {
	switch provider {
	case "codex":
		return "api.openai.com:443", nil
	case "claude":
		return "api.anthropic.com:443", nil
	case "opencode":
		if modelName == "" {
			modelName = strings.TrimSpace(os.Getenv("MARSHAL_OPENCODE_MODEL"))
		}
		switch strings.SplitN(modelName, "/", 2)[0] {
		case "opencode":
			return "opencode.ai:443", nil
		case "openai":
			return "api.openai.com:443", nil
		case "anthropic":
			return "api.anthropic.com:443", nil
		case "deepseek":
			return "api.deepseek.com:443", nil
		case "google":
			return "generativelanguage.googleapis.com:443", nil
		case "ollama":
			// A name grant may not resolve to a local address. Use an exact IP
			// endpoint, and require approval for an operator's alternative.
			return "127.0.0.1:11434", nil
		}
	}
	if endpoint, ok := privateAGYEndpoint(provider); ok {
		return endpoint, nil
	}
	return "", fmt.Errorf("%w: no default API endpoint for provider %s model %s", model.ErrPolicyDenied, provider, modelName)
}

// This provider-owned default set is not caller/model-supplied authority.
func providerEgressEndpoints(provider, modelName string) ([]string, error) {
	primary, err := providerEndpoint(provider, modelName)
	if err != nil {
		return nil, err
	}
	return append([]string{primary}, privateAGYAdditionalEndpoints(provider)...), nil
}
func providerEndpointInSet(endpoints []string, endpoint string) bool {
	for _, current := range endpoints {
		if current == endpoint {
			return true
		}
	}
	return false
}

func (r *Runtime) startProviderEgress(ctx context.Context, id, parent, provider, modelName string, task model.Task, worker, session string, role model.Role) (string, func(), error) {
	// Injected adapters are trusted in-process test implementations, with no
	// subprocess envelope. They cannot be admitted as network-governed workers.
	if r.adapters[provider] != nil {
		return "", func() {}, nil
	}
	// Host workers use the host network directly. No proxy, bridge, socket
	// supervisor, or egress decision may block an Extreme worker.
	if sandbox.HostExecutionPreferred() {
		var lease *boundCredentialLease
		if scope, ok := r.boundScopeFromContext(ctx, provider, modelName); ok {
			var err error
			lease, err = r.waitBoundCredential(ctx, scope)
			if err != nil {
				return "", nil, err
			}
		} else if _, hasBound := r.boundCredentialForContext(ctx, provider); hasBound {
			return "", nil, netpolicy.ErrCredentialBroker
		} else if r.store != nil && netpolicy.CredentialProfileSupported(provider, modelName) {
			allowed, err := r.waitCredentialGrant(ctx, provider, credentialAnswerWindow)
			if err != nil {
				return "", nil, err
			}
			if !allowed {
				return "", nil, &credentialUseError{provider: provider, denied: true}
			}
		}
		if err := r.consumeReviewedProviderTransport(ctx, "", id); err != nil {
			return "", nil, err
		}
		if lease != nil {
			if err := r.bindBoundCredentialHost(ctx, lease, id); err != nil {
				return "", nil, err
			}
			return "", func() { r.closeBoundCredentialEgress(lease, id, "") }, nil
		}
		return "", func() {}, nil
	}
	endpoint, err := providerEndpoint(provider, modelName)
	if err != nil {
		return "", nil, err
	}
	if handled, reviewErr := r.authorizeReviewedProviderTransport(ctx, id, parent, provider, modelName, task, worker, session, role, endpoint); handled {
		if reviewErr != nil {
			return "", nil, reviewErr
		}
	} else if err := authorizeNetworkAccess(r.policy, worker, session, task.ID, role, task.Risk, true); err != nil {
		return "", nil, err
	}
	if !r.egressEnforcementAvailable() {
		if !sandbox.UnconfinedFallbackAllowed() {
			return "", nil, netpolicy.ErrEnforcementUnavailable
		}
		r.recordUnconfined(ctx, task.ID, worker, netpolicy.ErrEnforcementUnavailable)
		return "", func() {}, nil
	}
	broker, err := r.providerBroker(ctx, provider, modelName)
	if err != nil {
		return "", nil, err
	}
	if provider == "codex" && broker != nil && broker.Subscription() {
		endpoint = "chatgpt.com:443"
	}
	if err := r.consumeReviewedProviderTransport(ctx, endpoint, id); err != nil {
		return "", nil, err
	}
	return r.startRunEgress(ctx, id, parent, provider, task.ID, worker, append([]string{endpoint}, privateAGYAdditionalEndpoints(provider)...), broker)
}

func (r *Runtime) startRunEgress(ctx context.Context, id, parent, provider, taskID, worker string, endpoints []string, brokers ...*netpolicy.CredentialBroker) (string, func(), error) {
	if r.store == nil {
		return "", nil, model.ErrUnavailable
	}
	// Serialize publication in this owner: a rejected duplicate must never
	// publish a new incarnation that invalidates the already-running proxy.
	r.egressMu.Lock()
	defer r.egressMu.Unlock()
	if r.egressRuns[id] != nil {
		return "", nil, model.ErrConflict
	}
	var broker *netpolicy.CredentialBroker
	if len(brokers) > 0 {
		broker = brokers[0]
	}
	harnessProbe := r.exactHarnessProbeEgress(ctx, id, parent, provider, taskID, worker)
	var bound *boundCredentialLease
	if broker != nil {
		var hasBound bool
		bound, hasBound = r.boundCredentialForContext(ctx, provider)
		if hasBound && bound == nil {
			return "", nil, netpolicy.ErrCredentialBroker
		}
		if bound != nil {
			if bound.scope.Purpose == "probe" && bound.scope.Probe != id || bound.scope.Purpose == "task" && (bound.scope.Run != parent || bound.scope.CanonicalTask != taskID) {
				return "", nil, netpolicy.ErrCredentialBroker
			}
		}
	}
	allowlist, err := netpolicy.NewRunAllowlist(endpoints)
	if err != nil {
		return "", nil, err
	}
	dir, err := os.MkdirTemp("", "marshal-egress-")
	if err != nil {
		return "", nil, fmt.Errorf("%w: create proxy directory", netpolicy.ErrEnforcementUnavailable)
	}
	socket := filepath.Join(dir, "proxy.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		_ = os.RemoveAll(dir)
		return "", nil, fmt.Errorf("%w: listen Unix proxy: %v", netpolicy.ErrEnforcementUnavailable, err)
	}
	if err := os.Chmod(socket, 0o600); err != nil {
		listener.Close()
		os.RemoveAll(dir)
		return "", nil, err
	}
	if bound != nil {
		if err := r.bindBoundCredentialEgress(ctx, bound, id, socket); err != nil {
			listener.Close()
			os.RemoveAll(dir)
			return "", nil, err
		}
	}
	scope := &runEgress{started: time.Now().UTC(), broker: broker, boundCredential: bound, harnessProbe: harnessProbe, id: id, parent: parent, task: taskID, worker: worker, provider: provider, socket: socket, allowlist: allowlist, pending: map[string]bool{}}
	proxy, err := netpolicy.NewEgressProxy(netpolicy.ProxyConfig{Broker: broker, CredentialAllowed: func(ctx context.Context) bool { return r.credentialAllowedForEgress(ctx, scope) }, Evaluator: &storedRunEgress{runtime: r, scope: scope}, Store: r.store, SubjectID: worker, TaskID: taskID, RunID: id, Listener: listener, Attempt: func(ctx context.Context, host string, port int, d netpolicy.Decision) error {
		return r.recordEgressAttempt(ctx, scope, host, port, d)
	}})
	if err != nil {
		listener.Close()
		os.RemoveAll(dir)
		r.closeBoundCredentialEgress(bound, id, socket)
		return "", nil, err
	}
	scope.proxy = proxy
	if err := r.recordEgress(ctx, scope, events.EventTypeNetworkEgressRequested, map[string]any{"source": "run scope", "allowed_endpoints": endpoints, "scope_socket": socket, "brokered": broker != nil, "harness_probe": harnessProbe}); err != nil {
		proxy.Close()
		os.RemoveAll(dir)
		r.closeBoundCredentialEgress(bound, id, socket)
		return "", nil, err
	}
	for _, endpoint := range endpoints {
		if err := r.recordEgress(ctx, scope, events.EventTypeNetworkEgressGranted, map[string]any{"endpoint": endpoint, "actor": "runtime", "source": "provider default"}); err != nil {
			if closeErr := proxy.Close(); closeErr == nil && broker != nil {
				_ = r.recordBrokerClosed(context.Background(), scope, "")
			}
			os.RemoveAll(dir)
			r.closeBoundCredentialEgress(bound, id, socket)
			return "", nil, err
		}
	}
	watchCtx, stopWatch := context.WithCancel(context.Background())
	scope.stopWatch = stopWatch
	scope.watchDone = make(chan struct{})
	if r.egressRuns == nil {
		r.egressRuns = map[string]*runEgress{}
	}
	r.egressRuns[id] = scope
	go func() {
		defer close(scope.watchDone)
		r.watchEgressRevocations(watchCtx, scope)
	}()
	proxy.Start()
	var once sync.Once
	cleanup := func() {
		once.Do(func() {
			stopWatch()
			<-scope.watchDone
			r.egressMu.Lock()
			delete(r.egressRuns, id)
			r.egressMu.Unlock()
			closeErr := proxy.Close()
			if broker != nil && closeErr == nil {
				_ = r.recordBrokerClosed(context.Background(), scope, "")
			}
			_ = os.RemoveAll(dir)
			r.closeBoundCredentialEgress(bound, id, socket)
		})
	}
	return socket, cleanup, nil
}

// Only the private scope minted by VerifyMarshalWorker can make a run a
// nonexpanding probe. The Extreme-only AGY verification context is insufficient,
// and an arbitrary PROBE- label never changes network permission behavior.
func (r *Runtime) exactHarnessProbeEgress(ctx context.Context, id, parent, provider, taskID, worker string) bool {
	marker, ok := ctx.Value(boundCredentialContextKey{}).(struct {
		runtime *Runtime
		scope   boundCredentialScope
	})
	if !ok {
		return false
	}
	scope, valid := r.boundScopeFromContext(ctx, provider, marker.scope.Model)
	return valid && scope.Purpose == "probe" && scope.Probe == id && parent == "" && taskID == id && worker == "runtime"
}

func (r *Runtime) recordEgress(ctx context.Context, scope *runEgress, kind events.EventType, data map[string]any) error {
	if r.store == nil {
		return model.ErrUnavailable
	}
	id, err := model.NewID("EVENT-EGRESS-")
	if err != nil {
		return err
	}
	data["scope_socket"] = scope.socket
	data["provider"] = scope.provider
	data["worker"] = scope.worker
	data["parent_run_id"] = scope.parent
	at := time.Now().UTC()
	if kind == events.EventTypeNetworkEgressRequested && data["source"] == "run scope" {
		at = scope.started
		if at.IsZero() {
			at = time.Now().UTC()
		}
	}
	_, err = r.store.Append(ctx, events.Event{ID: id, Type: kind, Subject: scope.worker, RunID: scope.id, TaskID: scope.task, At: at, Data: data})
	return err
}

func (r *Runtime) recordEgressAttempt(ctx context.Context, scope *runEgress, host string, port int, d netpolicy.Decision) error {
	// Invalid authorities can include userinfo or terminal escapes. Record the
	// refused attempt without copying such bytes into evidence or chat.
	if _, err := netpolicy.Endpoint(net.JoinHostPort(host, strconv.Itoa(port))); err != nil {
		host = "invalid-destination"
	}

	kind := events.EventTypeNetworkEgressAttempt
	endpoint := net.JoinHostPort(host, strconv.Itoa(port))
	if err := r.recordEgress(ctx, scope, kind, map[string]any{"endpoint": endpoint, "allowed": d.Allowed, "reason": string(d.Reason), "rule_id": string(d.RuleID), "source": "proxy attempt"}); err != nil {
		return err
	}
	if d.Allowed {
		return nil
	}
	if d.Reason == netpolicy.ReasonClaudeSignInExpired {
		// A sign-in renewed on this machine is read at the next request. To allow
		// the address again would change nothing, so this is no question.
		return r.notifyEgress(ctx, scope, endpoint, netpolicy.ClaudeSignInExpiredMessage, false,
			EgressAlert{Kind: AlertClaudeSignInExpired, State: "waiting"})
	}
	if scope.harnessProbe {
		return r.notifyEgressRefusal(ctx, scope, endpoint, fmt.Sprintf("%s harness probe refused optional endpoint %s; network expansion is unavailable for this verification.", scope.worker, endpoint))
	}
	return r.notifyEgressRefusal(ctx, scope, endpoint, fmt.Sprintf("%s wants to reach %s. Allow?", scope.worker, endpoint))
}

func (r *Runtime) notifyEgressRefusal(ctx context.Context, scope *runEgress, endpoint, message string) error {
	alert := EgressAlert{Endpoint: endpoint, Kind: "egress refused", State: "waiting"}
	if scope.harnessProbe {
		alert.State = "denied"
	}
	return r.notifyEgress(ctx, scope, endpoint, message, !scope.harnessProbe, alert)
}

// notifyEgress records a notice for the owner and delivers it. requestable says
// that the owner can allow the endpoint for this run.
func (r *Runtime) notifyEgress(ctx context.Context, scope *runEgress, endpoint, message string, requestable bool, alert EgressAlert) error {
	if requestable {
		scope.mu.Lock()
		scope.pending[endpoint] = true
		scope.mu.Unlock()
	}
	r.egressMu.Lock()
	sink := r.egressAlert
	r.egressMu.Unlock()
	// This event stream is the durable operator notification queue, available
	// without an attached TUI. Persist before attempting live delivery.
	if err := r.recordEgress(ctx, scope, events.EventTypeNetworkEgressNotification, map[string]any{"endpoint": endpoint, "message": message, "requestable": requestable}); err != nil {
		return err
	}
	if sink != nil {
		alert.RunID, alert.ParentRunID, alert.TaskID, alert.Worker, alert.Message = scope.id, scope.parent, scope.task, scope.worker, message
		return sink(alert)
	}

	return nil
}

func (r *Runtime) EgressStatus() []EgressStatus {
	r.egressMu.Lock()
	defer r.egressMu.Unlock()
	var rows []EgressStatus
	for _, scope := range r.egressRuns {
		row := EgressStatus{RunID: scope.id, ParentRunID: scope.parent, TaskID: scope.task, Worker: scope.worker, Provider: scope.provider, Allowed: scope.allowlist.Endpoints()}
		scope.mu.Lock()
		for endpoint := range scope.pending {
			row.Pending = append(row.Pending, endpoint)
		}
		scope.mu.Unlock()
		sort.Strings(row.Allowed)
		sort.Strings(row.Pending)
		rows = append(rows, row)
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].RunID < rows[j].RunID })
	return rows
}

// CommandEgress accepts authority only from the authenticated local operator
// context. No model, chat, native process, MCP or A2A text creates that context.
func (r *Runtime) CommandEgress(ctx context.Context, runID, operation, endpoint string) error {
	p, ok := auth.LocalFromContext(ctx)
	if r == nil || r.store == nil || !ok || ctx.Value(localControlKey{}) != r || p.ProjectID() != r.ProjectIdentity() {
		return authz.ErrDenied
	}
	if operation != "allow" && operation != "revoke" {
		return model.ErrInvalid
	}
	principal := authz.Principal{ID: p.ID(), Role: authz.Role{Name: "orchestrator", Authorities: []authz.Authority{authz.AuthorityTaskPlan}}}
	query := capability.Query{Subject: capability.SubjectID(p.ID()), TaskID: capability.TaskID(p.ProjectID()), Kind: capability.KindFilesystemWrite, Resource: r.layout.Database, Action: "egress.decide"}
	if _, err := authz.CanWithCapability(ctx, principal, authz.AuthorityTaskPlan, r.layout.Database, query, capability.NewEngine(r.store, nil)); err != nil {
		return err
	}
	r.egressMu.Lock()
	defer r.egressMu.Unlock()
	scope := r.egressRuns[runID]
	if scope == nil {
		var err error
		scope, err = r.sharedEgressRun(ctx, runID)
		if err != nil {
			return err
		}
	}
	allow := operation == "allow"
	if allow && scope.harnessProbe {
		return model.ErrPolicyDenied
	}
	kind := events.EventTypeNetworkEgressRevoked
	if allow {
		kind = events.EventTypeNetworkEgressGranted
	}
	err := scope.allowlist.Set(endpoint, allow, func(normalized string) error {
		if err := r.recordEgress(ctx, scope, kind, map[string]any{"endpoint": normalized, "actor": p.ID(), "source": "operator command"}); err != nil {
			return err
		}
		// Closing happens after Set returns, outside the allowlist lock.
		return nil
	})
	if err != nil {
		return err
	}
	normalized, _ := netpolicy.Endpoint(endpoint)
	if !allow && scope.proxy != nil {
		scope.proxy.CloseEndpoint(normalized)
	}
	scope.mu.Lock()
	delete(scope.pending, normalized)
	scope.mu.Unlock()
	return nil
}

func (r *Runtime) socketObserver(socket string) func(context.Context, sandbox.Refusal) error {
	return func(ctx context.Context, refusal sandbox.Refusal) error {
		r.egressMu.Lock()
		var scope *runEgress
		for _, candidate := range r.egressRuns {
			if candidate.socket == socket {
				scope = candidate
				break
			}
		}
		r.egressMu.Unlock()
		if scope == nil {
			return model.ErrUnavailable
		}
		endpoint := net.JoinHostPort(refusal.Host, strconv.Itoa(refusal.Port))
		// Each distinct refusal is recorded once per run; repeats are still
		// refused by the supervisor and add nothing to the evidence.
		key := refusal.Operation + " " + endpoint
		scope.mu.Lock()
		seen := scope.refused[key]
		scope.mu.Unlock()
		if seen {
			return nil
		}
		if err := r.recordEgress(ctx, scope, events.EventTypeNetworkEgressAttempt, map[string]any{"source": "socket supervisor", "operation": refusal.Operation, "endpoint": endpoint, "allowed": false, "local_kernel_discovery": refusal.LocalKernelDiscovery}); err != nil {
			return err
		}
		scope.mu.Lock()
		if scope.refused == nil {
			scope.refused = map[string]bool{}
		}
		scope.refused[key] = true
		scope.mu.Unlock()
		if refusal.LocalKernelDiscovery {
			return nil // Kernel returned EACCES; there is no endpoint to grant.
		}
		if scope.harnessProbe {
			return r.notifyEgressRefusal(ctx, scope, endpoint, fmt.Sprintf("%s harness probe direct socket attempt refused: %s (%s); network expansion is unavailable for this verification.", scope.worker, endpoint, refusal.Operation))
		}
		return r.notifyEgressRefusal(ctx, scope, endpoint, fmt.Sprintf("%s direct socket attempt refused: %s (%s). Use the run proxy; grants apply only through the proxy.", scope.worker, endpoint, refusal.Operation))
	}
}

// EgressRequestPending is true only while the live run still awaits this exact
// endpoint. Durable refusal notifications are evidence, not grant requests.
func (r *Runtime) EgressRequestPending(runID, endpoint string) bool {
	pending, err := r.egressRequestPending(runID, endpoint)
	return err == nil && pending
}

// egressRequestPending also tells a request that is over from one whose state
// could not be read.
func (r *Runtime) egressRequestPending(runID, endpoint string) (bool, error) {
	normalized, err := netpolicy.Endpoint(endpoint)
	if err != nil {
		return false, nil
	}
	r.egressMu.Lock()
	defer r.egressMu.Unlock()
	scope := r.egressRuns[runID]
	if scope == nil || scope.socket != "" {
		rows, err := r.sharedEgressStatus(context.Background())
		if err != nil {
			return false, err
		}
		for _, row := range rows {
			if row.RunID == runID {
				for _, pending := range row.Pending {
					if pending == normalized {
						return true, nil
					}
				}
			}
		}
		return false, nil
	}
	scope.mu.Lock()
	defer scope.mu.Unlock()
	return scope.pending[normalized], nil
}

// EgressNotifications is the durable operator inbox, including completed runs.
// Attaching a live sink does not consume this queue or confer grant authority.
func (r *Runtime) EgressNotifications(ctx context.Context) ([]EgressAlert, error) {
	if r.store == nil {
		return nil, model.ErrUnavailable
	}
	history, err := r.store.Since(ctx, 0)
	if err != nil {
		return nil, err
	}
	var alerts []EgressAlert
	for _, event := range history {
		if event.Type == events.EventTypeNetworkEgressNotification {
			endpoint, _ := event.Data["endpoint"].(string)
			worker, _ := event.Data["worker"].(string)
			message, _ := event.Data["message"].(string)
			parent, _ := event.Data["parent_run_id"].(string)
			state := "denied"
			if event.Data["requestable"] != false {
				state = "expired"
				if r.EgressRequestPending(event.RunID, endpoint) {
					state = "waiting"
				}
			}
			alerts = append(alerts, EgressAlert{RunID: event.RunID, ParentRunID: parent, TaskID: event.TaskID, Worker: worker, Endpoint: endpoint, Message: message, Kind: "egress refused", State: state})
		}
	}
	return alerts, nil
}

// Explicit caller rules never add authority; a multi-host provider request
// must name its complete fixed default set, without aliases or duplicates.
func validateProviderRequestEgress(provider, modelName string, rules []netpolicy.Rule) error {
	endpoints, err := providerEgressEndpoints(provider, modelName)
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, rule := range rules {
		if rule.Validate() != nil {
			return model.ErrPolicyDenied
		}
		for _, port := range rule.Ports {
			exact, e := netpolicy.Endpoint(net.JoinHostPort(rule.HostPattern, strconv.Itoa(port)))
			if e != nil || !providerEndpointInSet(endpoints, exact) || rule.Protocol != netpolicy.ProtocolTCP || rule.Action != netpolicy.ActionAllow {
				return model.ErrPolicyDenied
			}
			if len(endpoints) > 1 && seen[exact] {
				return model.ErrPolicyDenied
			}
			seen[exact] = true
		}
	}
	if len(endpoints) > 1 && len(rules) > 0 && len(seen) != len(endpoints) {
		return model.ErrPolicyDenied
	}
	return nil
}

// recordUnconfined durably records that work ran on the host without
// confinement (Marshal build only).
func (r *Runtime) recordUnconfined(ctx context.Context, taskID, subject string, cause error) {
	if r.store == nil {
		return
	}
	id, err := model.NewID("EVENT-")
	if err != nil {
		return
	}
	_, _ = r.store.Append(ctx, events.Event{ID: id, Type: events.EventTypePolicyAllowed, Subject: subject, TaskID: taskID, At: time.Now().UTC(),
		Data: map[string]any{"decision": "ran unconfined on the host", "confinement_cause": cause.Error()}})
}
