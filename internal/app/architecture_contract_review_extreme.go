//go:build !governed

package app

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/architecturereview"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/projectcontext"
	"github.com/Zen1th53/marshal/internal/store"
)

// StartArchitectureReviewFromContract opens the browser review on the live
// launch's pending project contract, or the accepted project when none waits.
// The latter is read-only inspection and needs no active goal or provider.
// A contract replaces any older model-drafted view of an isolated goal.
func (r *Runtime) StartArchitectureReviewFromContract(ctx context.Context, provider, sessionID, launch string, hooks ArchitectureReviewHooks) (session *ArchitectureReviewSession, used bool, err error) {
	if r == nil || r.store == nil {
		return nil, false, nil
	}
	// A revision of an accepted contract waits for the owner exactly like a
	// first draft: ReadPendingProjectContract only returns a draft against the
	// active version, so the accepted one never shadows it.
	binding := r.ProjectContractBinding()
	accepted, acceptedErr := r.store.ReadAcceptedProjectContract(ctx, binding)
	if acceptedErr != nil && !errors.Is(acceptedErr, projectcontext.ErrReviewPending) {
		return nil, false, acceptedErr
	}
	var pendingContract projectcontext.Contract
	digest := ""
	// A record the owner confirmed while the revision waited is picked up
	// first, so the page shows the revision the Accept will apply.
	pending, found, _, err := r.waitingRevision(ctx, binding, launch)
	if err != nil {
		return nil, false, err
	}
	if found {
		pendingContract, digest = pending.Contract, pending.Digest
		r.guardWaitingRevision(binding, launch, digest, &hooks)
	} else if acceptedErr == nil {
		pendingContract, digest = accepted.Contract, accepted.Digest
		hooks.currentContract = true
	} else {
		return nil, false, nil
	}
	language, err := r.ApprovedMarshalLanguage()
	if err != nil {
		return nil, false, err
	}
	base := accepted.Contract
	if !found {
		base, err = r.previousProjectContract(ctx, pendingContract)
		if err != nil {
			return nil, true, err
		}
	}
	seedFor := r.contractReviewSeed
	if !found {
		seedFor = r.acceptedContractReviewSeed
	}
	seed, err := seedFor(ctx, pendingContract, digest, language, base)
	if err != nil {
		return nil, true, err
	}
	hooks.fromContract = seed
	hooks.pendingContract = func(ctx context.Context) (*contractReviewSeed, error) {
		next, found, err := r.store.ReadPendingProjectContract(ctx, binding, launch)
		if err != nil || !found {
			return nil, err
		}
		current, readErr := r.store.ReadAcceptedProjectContract(ctx, binding)
		if readErr != nil && !errors.Is(readErr, projectcontext.ErrReviewPending) {
			return nil, readErr
		}
		return r.contractReviewSeed(ctx, next.Contract, next.Digest, language, current.Contract)
	}
	session, err = r.StartArchitectureReviewForSession(ctx, provider, "", sessionID, hooks)
	return session, true, err
}

// ArchitectureRuleConfirmedNote is shown on a review page, and refuses its
// Accept, once the revision it shows was refreshed: the owner accepts only
// what a page shows.
const ArchitectureRuleConfirmedNote = "A memory record you confirmed, retired or corrected changed which rules of this revision are confirmed. Open the architecture again to review the updated revision, then press Accept."

// waitingRevision reads the revision that waits for the owner's Accept after
// letting it pick up a memory record the owner confirmed since it was drafted,
// or retired or corrected after that (store.RefreshPendingProjectContract). refreshed is true when that replaced
// the waiting draft just now. A refresh that fails changes nothing: the
// waiting draft is read as it is.
func (r *Runtime) waitingRevision(ctx context.Context, binding projectcontext.ProjectBinding, launch string) (pending store.PendingProjectContract, found, refreshed bool, err error) {
	if next, done, refreshErr := r.store.RefreshPendingProjectContract(ctx, binding, launch, r.projectContractOwnerAudience, time.Now().UTC()); refreshErr == nil && done {
		return next, true, true, nil
	}
	pending, found, err = r.store.ReadPendingProjectContract(ctx, binding, launch)
	return pending, found, false, err
}

// guardWaitingRevision keeps an open review page honest when the owner
// confirms, retires or corrects a memory record while its revision waits: the page's own checks
// (AcceptBlocked on every read, BeforeAccept inside the Accept) refresh the
// waiting revision, and a page that shows the draft from before the refresh
// says so and cannot be accepted. digest is the draft the page was built from.
func (r *Runtime) guardWaitingRevision(binding projectcontext.ProjectBinding, launch, digest string, hooks *ArchitectureReviewHooks) {
	blocked, before, changed := hooks.AcceptBlocked, hooks.BeforeAccept, hooks.Changed
	var mu sync.Mutex
	var at time.Time
	stale := false
	check := func(ctx context.Context, force bool) bool {
		mu.Lock()
		defer mu.Unlock()
		if stale || !force && !at.IsZero() && time.Since(at) < 2*time.Second {
			return stale
		}
		at = time.Now()
		pending, found, refreshed, err := r.waitingRevision(ctx, binding, launch)
		if err == nil && found && pending.MemoryRefreshed && pending.Digest != digest {
			stale = true
		}
		if refreshed && changed != nil {
			// Not under this lock or a caller's: the workspace only repaints.
			go changed()
		}
		return stale
	}
	hooks.AcceptBlocked = func() string {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if check(ctx, false) {
			return ArchitectureRuleConfirmedNote
		}
		if blocked != nil {
			return blocked()
		}
		return ""
	}
	hooks.BeforeAccept = func(ctx context.Context, state json.RawMessage) error {
		if check(ctx, true) {
			return errors.New(ArchitectureRuleConfirmedNote)
		}
		if before != nil {
			return before(ctx, state)
		}
		return nil
	}
}

// AcceptedArchitecture is the accepted project contract's revision and
// digest, "" when none is accepted. It reads only.
func (r *Runtime) AcceptedArchitecture(ctx context.Context) (revision int64, digest string) {
	if r == nil || r.store == nil {
		return 0, ""
	}
	accepted, err := r.store.ReadAcceptedProjectContract(ctx, r.ProjectContractBinding())
	if errors.Is(err, projectcontext.ErrReviewPending) {
		status, digest, _ := r.acceptedSavedArchitecture(ctx)
		return status.Revision, digest
	}
	if err != nil {
		return 0, ""
	}
	return accepted.Contract.Revision, accepted.Digest
}

// StartAcceptedArchitectureReview opens the accepted project contract on its
// own read-only review: it never opens a pending revision, so no Accept can
// be reached from it. want is the digest the caller was shown; a different
// accepted contract now is refused.
func (r *Runtime) StartAcceptedArchitectureReview(ctx context.Context, provider, sessionID, want string, hooks ArchitectureReviewHooks) (*ArchitectureReviewSession, error) {
	if r == nil || r.store == nil {
		return nil, model.ErrUnavailable
	}
	accepted, err := r.store.ReadAcceptedProjectContract(ctx, r.ProjectContractBinding())
	if errors.Is(err, projectcontext.ErrReviewPending) {
		return r.startAcceptedSavedArchitecture(ctx, want, hooks)
	}
	if err != nil {
		return nil, err
	}
	if want != "" && !accepted.Covers(want) {
		return nil, errors.New("The accepted architecture changed; look again.")
	}
	language, err := r.ApprovedMarshalLanguage()
	if err != nil {
		return nil, err
	}
	base, err := r.previousProjectContract(ctx, accepted.Contract)
	if err != nil {
		return nil, err
	}
	seed, err := r.acceptedContractReviewSeed(ctx, accepted.Contract, accepted.Digest, language, base)
	if err != nil {
		return nil, err
	}
	hooks.currentContract, hooks.fromContract = true, seed
	return r.StartArchitectureReviewForSession(ctx, provider, "", sessionID, hooks)
}

// labelSuggestedInvariants marks, for the Accept screen only, each rule that
// restates a memory record the owner has not confirmed: it is shown as
// "Suggested (not confirmed)" and the final check does not enforce it until
// the owner confirms that record. The contract itself is unchanged.
func (r *Runtime) labelSuggestedInvariants(ctx context.Context, c projectcontext.Contract) projectcontext.Contract {
	if r == nil || r.store == nil || len(c.Invariants) == 0 {
		return c
	}
	suggested, err := r.store.SuggestedProjectInvariants(ctx, r.ProjectID(), c.Invariants)
	if err != nil || len(suggested) == 0 {
		return c
	}
	labeled := append([]string(nil), c.Invariants...)
	for i := range labeled {
		if _, ok := suggested[i]; ok {
			labeled[i] = projectcontext.SuggestedPrefix + labeled[i]
		}
	}
	c.Invariants = labeled
	return c
}

// confirmedInvariants are the rules of c, as written, that are confirmed: each
// restates a memory record the owner confirmed that is in force now
// (store.ConfirmedProjectInvariants). A rule shown as suggested is never one.
func (r *Runtime) confirmedInvariants(ctx context.Context, c projectcontext.Contract) []string {
	if r == nil || r.store == nil || len(c.Invariants) == 0 {
		return nil
	}
	confirmed, err := r.store.ConfirmedProjectInvariants(ctx, r.ProjectID(), c.Invariants)
	if err != nil || len(confirmed) == 0 {
		return nil
	}
	rules := []string{}
	for i, rule := range c.Invariants {
		if _, ok := confirmed[i]; ok {
			rules = append(rules, rule)
		}
	}
	return rules
}

// contractReviewSeed draws contract c for the Accept screen with each rule's
// standing: suggested rules are labelled (labelSuggestedInvariants) and
// confirmed ones are listed (confirmedInvariants); every other rule binds as
// the architecture's own.
func (r *Runtime) contractReviewSeed(ctx context.Context, c projectcontext.Contract, digest, language string, base projectcontext.Contract) (*contractReviewSeed, error) {
	return contractReviewSeedWithRules(r.labelSuggestedInvariants(ctx, c), r.confirmedInvariants(ctx, c), digest, language, base)
}

// acceptedContractReviewSeed draws the ACCEPTED contract c with the standing
// the final check enforces (store.AcceptedProjectRuleStanding): rules it does
// not enforce are labelled suggested, rules an owner-confirmed record in force
// restates are listed as confirmed. A store error is returned, never hidden.
func (r *Runtime) acceptedContractReviewSeed(ctx context.Context, c projectcontext.Contract, digest, language string, base projectcontext.Contract) (*contractReviewSeed, error) {
	suggested, confirmed, err := r.store.AcceptedProjectRuleStanding(ctx, r.ProjectContractBinding(), c)
	if err != nil {
		return nil, err
	}
	labeled := append([]string(nil), c.Invariants...)
	rules := []string{}
	for i, rule := range c.Invariants {
		if _, ok := suggested[i]; ok {
			labeled[i] = projectcontext.SuggestedPrefix + rule
		} else if _, ok := confirmed[i]; ok {
			rules = append(rules, rule)
		}
	}
	c.Invariants = labeled
	return contractReviewSeedWithRules(c, rules, digest, language, base)
}

// RecoverInterruptedReview re-submits a draft for a new owner decision.
// Never revive the expired launch, its permissions or any previous answer.
func (r *Runtime) RecoverInterruptedReview(ctx context.Context, session string) error {
	binding := r.ProjectContractBinding()
	sub, ok, err := r.store.InterruptedContract(ctx, binding)
	if err != nil || !ok {
		return err
	}
	// The expired draft itself is the evidence that planning reached the
	// architecture: a run started by an older Marshal may have been quit
	// before its browser review was written, or wrote one this build cannot
	// read. Either way nothing pending is shown and the Board fell through
	// to "the plan is written" with no review to open.
	h, active, err := r.MarshalGoalHandoff(ctx, session)
	if err != nil || !active || h.ArchitectureAccepted || h.ArchitectureApplying {
		return err
	}
	if h.HasActiveRun {
		// Auto may build before the owner's Accept and asks for it at
		// delivery. Without the draft there would be nothing to accept, and
		// the finished work could never be delivered.
		_, latest, err := r.store.LatestMarshalRun(ctx, r.ProjectID())
		if err != nil || !r.Marshal().defersArchitecture(ctx, latest.Value) {
			return err
		}
	}
	return r.offerInterruptedReview(ctx, sub)
}

// recoverDeliveryReview offers the lost first draft again when delivery needs
// it, so that delivery waits for the owner's Accept instead of stopping over
// something that nobody can accept.
func (r *Runtime) recoverDeliveryReview(ctx context.Context) error {
	binding := r.ProjectContractBinding()
	if _, err := r.store.ReadAcceptedProjectContract(ctx, binding); !errors.Is(err, projectcontext.ErrReviewPending) {
		return err
	}
	if _, applying, err := r.store.ReadOwnerAcceptedProjectContract(ctx, binding); err != nil || applying {
		return err
	}
	sub, ok, err := r.store.InterruptedContract(ctx, binding)
	if err != nil || !ok {
		return err
	}
	return r.offerInterruptedReview(ctx, sub)
}

func (r *Runtime) offerInterruptedReview(ctx context.Context, sub store.ProjectContractSubmission) error {
	digest, err := sub.Contract.CanonicalDigest()
	if err != nil || len(digest) < 39 {
		return err
	}
	// A readable browser review that shows another proposal, or one the
	// owner already decided, wins over the recovery.
	if raw, readErr := readArchitecturePrivateFile(r.architectureStatusDirectory(), "state.json", architectureContextLimit); readErr == nil {
		if packet, validErr := architecturereview.ValidateStoredState(raw, r.ProjectIdentity()); validErr == nil {
			var review struct {
				Status       string
				Architecture struct {
					Source *struct {
						ID, Digest string
						Revision   int64
					} `json:"source_contract"`
				}
			}
			if json.Unmarshal(packet, &review) == nil {
				src := review.Architecture.Source
				if review.Status != "draft" || src == nil || (src.ID != sub.Contract.ID || src.Revision != sub.Contract.Revision || src.Digest != digest) {
					return nil
				}
			}
		}
	}
	if err = r.ValidateProjectContractSubmission(ctx, sub.Contract); err != nil {
		return err
	}
	submission := "recover-" + digest[7:39]
	_, _, err = r.store.AdmitMCPProjectContract(ctx, store.MCPProposal{ID: occurrenceMCP(StructureLaunch, submission), Launch: StructureLaunch, Owner: StructureLaunch, Provider: StructureLaunch, Submission: submission}, sub)
	return err
}
