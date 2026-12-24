package tui

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/webboard"
)

// The browser's message composer. Every message the owner types in the page
// goes through one writer (webOwnerMessage) under a typed op that binds the
// context the words were written against:
//
//	run/chat.send              the Marshal chat's current launch
//	run/plan.comment           the plan ID and digest the owner read
//	run/architecture.comment   the architecture card's current revision
//	run/goal.intake            the run's current revision and plan
//	run/goal.amend.propose     the same, and then the terminal's amendment
//
// A comment is the owner's words with its scope named; it cannot approve
// anything. The request is committed to the journal (its receipt) before
// the words leave, the receipt records that the message was admitted, never
// what the model replies, and a delivery that was started but never
// acknowledged is held for inspection after a restart: it is never sent
// again.
var webComposerOps = []string{"run/chat.send", "run/plan.comment", "run/architecture.comment", "run/goal.intake", "run/goal.amend.propose"}

// webMessagesInFlight are the requests this process started and has not
// finished; only a request found started without being in it was cut off.
var webMessagesInFlight sync.Map

func webComposerOp(op string) bool { return slices.Contains(webComposerOps, op) }

func webBindingHash(parts ...string) string {
	raw, _ := json.Marshal(parts)
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}

// webChatReachable is whether a Marshal chat can take a message now.
func (w *Workspace) webChatReachable() bool {
	_, native := w.nativeChatDecisionTarget()
	return native || w.sayPane() != ""
}

// webComposerBinding is the revision and binding an op takes against run
// now, false when the op is not offered.
func (w *Workspace) webComposerBinding(op string, run marshal.Run, revision int64) (int64, string, bool) {
	if run.State == marshal.Closed {
		return 0, "", false
	}
	if run.Settings.EffectiveWorkMode() == marshal.WorkModeManual && (op == "run/goal.intake" || op == "run/goal.amend.propose") {
		return 0, "", false
	}
	switch op {
	case "run/chat.send":
		if !w.webChatReachable() {
			return 0, "", false
		}
		return 0, webBindingHash("chat", w.currentAskLaunchID(marshalProposal{})), true
	case "run/plan.comment":
		if run.PlanID == "" || len(run.Tasks) == 0 || !w.webChatReachable() {
			return 0, "", false
		}
		return 0, webBindingHash("plan", run.PlanID, planPreviewOf(run).Digest, w.currentAskLaunchID(marshalProposal{})), true
	case "run/architecture.comment":
		d, ok := w.v2DecisionNow(time.Now())
		if !ok || d.kind != decisionArchitecture || !w.webChatReachable() {
			return 0, "", false
		}
		return 0, webBindingHash("architecture", d.key, w.decisionRevision(d), w.currentAskLaunchID(marshalProposal{})), true
	case "run/goal.intake":
		if !w.webChatReachable() {
			return 0, "", false
		}
		return revision, webBindingHash("goal", run.GoalBinding, run.PlanID, w.currentAskLaunchID(marshalProposal{})), true
	case "run/goal.amend.propose":
		if run.PlanID == "" || run.State == marshal.Drafting {
			return 0, "", false
		}
		return revision, webBindingHash("amend", run.GoalBinding, run.PlanID), true
	}
	return 0, "", false
}

func (w *Workspace) webComposerCapabilities(run marshal.Run, runID string, revision int64) []webboard.SettingCapability {
	var caps []webboard.SettingCapability
	for _, op := range webComposerOps {
		if rev, binding, ok := w.webComposerBinding(op, run, revision); ok {
			caps = append(caps, webboard.SettingCapability{Op: op, Target: webboard.Target{Kind: "run", ID: runID}, RunID: runID, Revision: rev, AttemptID: binding})
		}
	}
	return caps
}

// webComposerText is the owner's message with its scope named, so the
// Marshal reads a comment as a comment and not as an answer or approval.
func webComposerText(op string, run marshal.Run, text string) string {
	switch op {
	case "run/plan.comment":
		return fmt.Sprintf("Owner comment on plan %s (digest %s). This is a comment, not an approval: %s", run.PlanID, planPreviewOf(run).Digest, text)
	case "run/architecture.comment":
		return "Owner comment on the architecture under review. This is a comment, not an approval: " + text
	case "run/goal.intake":
		return "Owner goal details (plan " + run.PlanID + "). Propose any Goal change through the proposal tool; nothing is approved by this message: " + text
	}
	return text
}

// webComposerCommand rechecks the admitted binding against the run now,
// records the start in the journal and returns the delivery to run after
// the commit.
func (w *Workspace) webComposerCommand(i store.WebIntent, p webboard.SettingPayload, service *app.MarshalService) (func() webboard.Result, webboard.Result) {
	record, err := service.Store.GetMarshalRun(context.Background(), service.ProjectID, i.RunID)
	if err != nil {
		return nil, refusedErr(err)
	}
	rev, binding, ok := w.webComposerBinding(i.Op, record.Value, record.Revision)
	if !ok || binding != i.AttemptID || rev != i.Revision {
		return nil, refused("The chat, plan, review or goal changed since the page showed it; refresh and write again.")
	}
	webMessagesInFlight.Store(i.RequestID, true)
	if err = w.store.StartWebRequest(context.Background(), i, i.AttemptID); err != nil {
		webMessagesInFlight.Delete(i.RequestID)
		return nil, refused("The message journal could not be recorded.")
	}
	return func() webboard.Result {
		var inner string
		res := w.webOwnerMessageFollowing(i, record.Value, p.Text, &inner, func(text string) webboard.Result {
			if i.Op == "run/chat.send" {
				if revoke := credentialRevokeCommand(text); revoke != "" {
					return w.webCredentialRevoke(revoke)
				}
				if webSlashChat(text) {
					return w.webChatCommand(text)
				}
			}
			if i.Op == "run/chat.send" {
				// A Manual step said in words runs as its button would.
				if sentence, request, handled := w.webSentence(text); handled {
					inner = request
					return sentence
				}
			}
			if i.Op == "run/goal.amend.propose" {
				// The existing amendment writer: a major change waits for the
				// owner's approval and the run is left as it is meanwhile.
				out, err := w.marshalAmend(w.workers.context(), text)
				if err != nil {
					return refusedErr(err)
				}
				return webboard.Result{Status: "done", Text: out}
			}
			return w.webDeliverChat(webComposerText(i.Op, record.Value, text))
		})
		if res.Status == "sent" || res.Status == "queued" {
			res.Status = "done"
		}
		return res
	}, webboard.Result{Status: "started"}
}

// webDeliverChat hands text to the Marshal chat as the owner's words.
func (w *Workspace) webDeliverChat(text string) webboard.Result {
	_, native := w.nativeChatDecisionTarget()
	if !native && w.sayPane() == "" {
		return refused("No Marshal chat is open, so nothing was sent. /marshal chat in the terminal starts one.")
	}
	id := w.sayToMarshal(w.workers.context(), text)
	if id == 0 {
		return refused("Nothing was sent: the message has no text the chat can take.")
	}
	for _, e := range w.sayEchoList() {
		if e.id != id {
			continue
		}
		switch e.State {
		case sayQueued:
			return webboard.Result{Status: "queued", Text: "Queued: the Marshal gets it when the current answer ends; Activity shows when it is in."}
		case saySending: // sent below
		case sayFailed:
			return refused("Not sent: " + webChatRefusal(w.webSecret(e.Why)))
		}
		break
	}
	return webboard.Result{Status: "sent", Text: "Sent to the Marshal."}
}

// webChatRefusal says why the chat did not take a message, in the owner's
// words. The chat's own reasons name message ids and terminal commands.
func webChatRefusal(why string) string {
	switch {
	case strings.Contains(why, chattransport.ErrTurnBusy.Error()):
		return "the Marshal is still replying; send it again when the reply is done."
	case strings.Contains(why, "has uncertain or pending delivery"):
		return "it is not known whether your last message reached the Marshal. /view chat pending in the terminal shows it."
	}
	return why + "."
}

// webOwnerMessage is the one writer for owner messages: the journal entry
// is already started; deliver runs once, and the receipt records the
// admission of the message, not any reply. A message that was a Manual
// sentence leaves the journal id of its step in followed; the receipt names
// it, so the page can follow that step to its own receipt.
func (w *Workspace) webOwnerMessage(i store.WebIntent, run marshal.Run, text string, deliver func(string) webboard.Result) webboard.Result {
	return w.webOwnerMessageFollowing(i, run, text, nil, deliver)
}

func (w *Workspace) webOwnerMessageFollowing(i store.WebIntent, run marshal.Run, text string, followed *string, deliver func(string) webboard.Result) webboard.Result {
	webMessagesInFlight.Store(i.RequestID, true)
	defer webMessagesInFlight.Delete(i.RequestID)
	res := deliver(strings.TrimSpace(text))
	status, code := "applied", "admitted"
	switch res.Status {
	case "sent", "done":
	case "queued":
		code = "queued_for_chat"
	default:
		status, code = "refused", "refused"
	}
	credentialRevoke := i.Op == "run/chat.send" && credentialRevokeCommand(text) != ""
	step := ""
	if followed != nil {
		step = *followed
	}
	if res.Status != "refused" && res.Code != ownerDecisionGuidanceCode && !credentialRevoke && step == "" {
		w.RecordActivity("From the web: a message to the Marshal (" + res.Status + ").")
	}
	effects := []string{"owner-message"}
	if step != "" {
		effects = []string{"owner-message", "manual-request:" + step}
	}
	if i.Op == "run/goal.amend.propose" {
		effects = []string{"amendment-proposed"}
	}
	if credentialRevoke {
		effects = []string{"credential-revoked"}
	}
	if res.Code == ownerDecisionGuidanceCode {
		code, effects = res.Code, []string{}
	}
	if status == "refused" {
		effects = []string{}
	}
	if st := w.store; st != nil {
		_ = st.FinishWebRequest(context.Background(), i, store.WebReceipt{RequestID: i.RequestID, Status: status, Code: code, Revision: i.Revision, Effects: effects, Result: res.Text})
	}
	w.requestRepaint()
	return res
}

// webSay is "Tell the Marshal…" from an older page: it enters the same
// writer as the typed chat op, under a request of its own.
func (w *Workspace) webSay(text string) webboard.Result {
	text = strings.TrimSpace(text)
	if text == "" {
		return refused("Write something to send.")
	}
	if utf8.RuneCountInString(text) > webboard.SayMax {
		return refused("The message is too long: at most " + fmt.Sprint(webboard.SayMax) + " characters.")
	}
	if webSlashChat(text) {
		// Typed retry and chat commands run locally and return their own reply.
		return w.webChatCommand(text)
	}
	if revoke := credentialRevokeCommand(text); revoke != "" {
		return w.webCredentialRevoke(revoke)
	}
	// Only the immediately following owner submission can confirm a cancellation.
	w.takeGoalCancel()
	// A Manual step said in words runs as its button would; it needs no open chat.
	if res, request, handled := w.webSentence(text); handled {
		res.Request = request
		if request != "" {
			w.RecordActivity("From the web: a Manual step said in the chat (" + res.Status + ").")
		}
		return res
	}

	if !w.webChatReachable() {
		if w.runtime == nil {
			return refused("No Marshal chat is open. Start Marshal in an initialized project to send this message.")
		}
		if err := w.ensureMarshalChat(byOwner(w.workers.context())); err != nil {
			if strings.Contains(err.Error(), app.NoStrongModel+"planner") {
				why := w.webSecret(err.Error())
				w.marshalStartWhy.Store(&why)
				return refused("Not sent. Check your engine to find a working model, then press Enter. Your message is still here.")
			}
			return refused("Marshal chat could not open: " + w.webSecret(err.Error()))
		}
	}
	i, ok, refusal := w.webLegacyIntent(text)
	if refusal != nil {
		return *refusal
	}
	if !ok {
		res := w.webDeliverChat(text)
		w.RecordActivity("From the web: a message to the Marshal (" + res.Status + ").")
		return res
	}
	return w.webOwnerMessage(i, marshal.Run{}, text, w.webDeliverChat)
}

func (w *Workspace) webCredentialRevoke(command string) webboard.Result {
	out, err := w.handleCommand(w.workers.context(), command)
	if err != nil {
		return refusedErr(err)
	}
	w.requestRepaint()
	return webboard.Result{Status: "done", Text: out}
}

// webLegacyIntent journals a legacy message under the chat's current launch.
// With a journal it never delivers unjournaled: a failure is a refusal.
func (w *Workspace) webLegacyIntent(text string) (store.WebIntent, bool, *webboard.Result) {
	if w.store == nil || w.runtime == nil {
		return store.WebIntent{}, false, nil
	}
	unjournaled := func() (store.WebIntent, bool, *webboard.Result) {
		r := refused("The message journal could not be recorded, so nothing was sent.")
		return store.WebIntent{}, false, &r
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return unjournaled()
	}
	m := w.marshalSession()
	m.mu.Lock()
	runID := m.runID
	m.mu.Unlock()
	payload, _ := json.Marshal(webboard.SettingPayload{Text: text})
	w.mu.RLock()
	project, epoch := w.settingsProjectLocked(), webboard.SettingsEpoch(w.webSettingsFenceLocked())
	w.mu.RUnlock()
	binding := webBindingHash("chat", w.currentAskLaunchID(marshalProposal{}))
	i := store.WebIntent{ProjectID: project, ProjectEpoch: epoch, Owner: "owner", Session: "browser", RequestID: hex.EncodeToString(id[:]), Digest: webBindingHash(binding, string(payload)), Op: "run/chat.send", Key: runID, TargetKind: "run", Value: string(payload), RunID: runID, AttemptID: binding}
	if _, err := w.store.AdmitWebSetting(context.Background(), i); err != nil {
		return unjournaled()
	}
	// Live before it starts, so a reconcile never takes it for cut off.
	webMessagesInFlight.Store(i.RequestID, true)
	if err := w.store.StartWebRequest(context.Background(), i, binding); err != nil {
		webMessagesInFlight.Delete(i.RequestID)
		_, _ = w.store.RefuseWebSetting(context.Background(), i, "writer_refused")
		return unjournaled()
	}
	return i, true, nil
}

// reconcileWebMessage holds a message whose delivery was started but never
// acknowledged: the words may or may not have reached the chat, so they are
// never sent again; the receipt says so for the owner to inspect.
func (w *Workspace) reconcileWebMessage(ctx context.Context, i store.WebIntent) {
	if _, live := webMessagesInFlight.Load(i.RequestID); live {
		return
	}
	code, text := "delivery_unknown", "The Board restarted while this message was being sent. Check the Marshal chat before writing it again; it was not sent a second time."
	if webboard.IsManualOp(i.Op) {
		code, text = "manual_outcome_unknown", "The Board could not record the Manual action’s outcome. Check the Activity and Work sections before trying again."
	}
	_ = w.store.FinishWebRequest(ctx, i, store.WebReceipt{RequestID: i.RequestID, Status: "interrupted", Code: code, Revision: i.Revision, Effects: []string{}, Result: text})
}
