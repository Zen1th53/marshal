package constitution_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/constitution"
)

func TestVersionCompatibility(t *testing.T) {
	cases := []struct {
		name       string
		session    constitution.Version
		runtime    constitution.Version
		compatible bool
	}{
		{"identical", constitution.Version{1, 0, 0}, constitution.Version{1, 0, 0}, true},
		{"runtime ahead by patch", constitution.Version{1, 0, 0}, constitution.Version{1, 0, 3}, true},
		{"runtime ahead by minor", constitution.Version{1, 0, 0}, constitution.Version{1, 2, 0}, true},
		{"session ahead of runtime", constitution.Version{1, 3, 0}, constitution.Version{1, 2, 0}, false},
		{"major mismatch upward", constitution.Version{1, 0, 0}, constitution.Version{2, 0, 0}, false},
		{"major mismatch downward", constitution.Version{2, 0, 0}, constitution.Version{1, 0, 0}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.session.CompatibleWith(tc.runtime); got != tc.compatible {
				t.Fatalf("session %s under runtime %s: compatible=%v, want %v",
					tc.session, tc.runtime, got, tc.compatible)
			}
		})
	}
}

func TestParseVersionRejectsMalformed(t *testing.T) {
	for _, input := range []string{"", "1", "1.0", "1.0.0.0", "1.0.x", "1..0", "-1.0.0", "a.b.c"} {
		if _, err := constitution.ParseVersion(input); err == nil {
			t.Fatalf("ParseVersion(%q) accepted a malformed version", input)
		}
	}
	parsed, err := constitution.ParseVersion(" 2.11.4 ")
	if err != nil {
		t.Fatalf("ParseVersion returned an unexpected error: %v", err)
	}
	if parsed.Compare(constitution.Version{Major: 2, Minor: 11, Patch: 4}) != 0 {
		t.Fatalf("ParseVersion produced %s, want 2.11.4", parsed)
	}
}

func TestDefaultRegistryIsWellFormed(t *testing.T) {
	registry := constitution.Default()
	if registry.Version().Compare(constitution.Current) != 0 {
		t.Fatalf("default registry reports version %s, want %s", registry.Version(), constitution.Current)
	}
	if registry.Len() == 0 {
		t.Fatal("default registry is empty")
	}

}

// Rule IDs, severities, reasons and wording are a contract with stored records
// and with every surface. The table is written out so that changing a rule, or
// adding one, is always a visible edit here as well.
func TestBuiltinRulesAreExactlyTheApprovedOnes(t *testing.T) {
	want := []struct {
		id          constitution.InvariantID
		article     string
		severity    constitution.Severity
		reason      constitution.ReasonCode
		explanation string
		domains     []constitution.Domain
	}{
		{"CI-001-AI-MAY-NOT-AUTHORIZE", "I", "HARD", "CONST_AI_AUTHORITY_REFUSED",
			"An AI recommendation cannot authorize this action on its own.", nil},
		{"CI-002-APPROVAL-INTEGRITY", "XV", "HARD", "CONST_APPROVAL_STALE",
			"The approval on file does not match this exact action any more.", []constitution.Domain{"approval", "file.mutation", "shell", "network", "external.effect", "credential", "rollback"}},
		{"CI-003-NO-SELF-APPROVAL", "XV", "HARD", "CONST_SELF_APPROVAL",
			"The requester of an action cannot also approve it.", []constitution.Domain{"approval", "completion", "verification", "memory.promotion"}},
		{"CI-004-AUTHORITY-PRECEDENCE", "II", "HARD", "CONST_AUTHORITY_PRECEDENCE_VIOLATED",
			"A lower-authority source tried to override a higher-authority rule.", nil},
		{"CI-005-SANDBOX-FAIL-CLOSED", "X", "HARD", "CONST_SANDBOX_UNAVAILABLE",
			"Required isolation is unavailable, so execution is blocked.", []constitution.Domain{"shell", "file.mutation", "external.effect"}},
		{"CI-006-NETWORK-FAIL-CLOSED", "X", "HARD", "CONST_NETWORK_NOT_ENFORCED",
			"Outbound access is blocked because policy enforcement is unavailable.", []constitution.Domain{"network", "external.effect"}},
		{"CI-007-NO-SILENT-SCOPE-EXPANSION", "VIII", "APPROVAL", "CONST_SCOPE_ESCAPE",
			"This action reaches outside the agreed scope of work.", []constitution.Domain{"file.mutation", "shell", "project.mutation", "goal.mutation", "plan.mutation", "external.effect"}},
		{"CI-008-EVIDENCE-BACKED-CLAIMS", "IV", "HARD", "CONST_EVIDENCE_INSUFFICIENT",
			"This result is not backed by evidence, so it cannot be treated as proven.", []constitution.Domain{"completion", "verification", "memory.promotion", "recommendation"}},
		{"CI-009-EVIDENCE-FRESHNESS", "IV", "HARD", "CONST_EVIDENCE_STALE",
			"The supporting evidence predates the current state and must be re-verified.", []constitution.Domain{"completion", "verification", "memory.promotion", "approval"}},
		{"CI-010-MEMORY-PROMOTION-GOVERNED", "XVI", "HARD", "CONST_MEMORY_PROMOTION_REFUSED",
			"Long-term memory is written by MARSHAL policy, not directly by a model.", []constitution.Domain{"memory.promotion"}},
		{"CI-011-PROJECT-ISOLATION", "XXI", "HARD", "CONST_CROSS_PROJECT_LEAK",
			"State from another project cannot be used here.", nil},
		{"CI-012-COMPLETION-IS-POLICY", "XVIII", "HARD", "CONST_COMPLETION_NOT_AUTHORIZED",
			"Work is marked verified by MARSHAL policy, not by a model's own judgement.", []constitution.Domain{"completion"}},
		{"CI-013-TRUTHFUL-CONTROL-SURFACE", "XI", "HARD", "CONST_FALSE_SUCCESS",
			"The requested status is not supported by the recorded state.", nil},
		{"CI-014-CONSTITUTION-VERSION-BINDING", "XXII", "HARD", "CONST_VERSION_MISMATCH",
			"This session follows a different constitution version than this runtime implements.", nil},
		{"CI-015-NATIVE-CONFIG-SUBORDINATE", "XIII", "HARD", "CONST_NATIVE_INSTRUCTION_REFUSED",
			"Instructions found in tool or project configuration cannot override MARSHAL rules.", nil},
		{"CI-016-GOAL-FIDELITY", "III", "APPROVAL", "CONST_GOAL_DRIFT",
			"This step no longer matches the goal that was accepted.", []constitution.Domain{"goal.mutation", "plan.mutation", "completion", "file.mutation"}},
		{"CI-017-ROLLBACK-TRUTHFUL", "XIV", "HARD", "CONST_ROLLBACK_UNVERIFIED",
			"Rollback is only reported as done once the restored state has been checked.", []constitution.Domain{"rollback"}},
		{"CI-018-ULTRA-NO-WEAKENING", "VI", "HARD", "CONST_ULTRA_CANNOT_WEAKEN",
			"ULTRA adds capability but cannot lift a security or approval requirement.", nil},
		{"CI-019-NO-INVENTED-CONFIDENCE", "IV", "HARD", "CONST_INVENTED_CONFIDENCE",
			"Confidence figures must come from measured criteria, not from an estimate.", []constitution.Domain{"completion", "verification", "recommendation"}},
		{"CI-020-SECRETS-NOT-CANONICAL", "XXIV", "HARD", "CONST_SECRET_EXPOSURE",
			"Credentials and hidden model reasoning are never stored as project knowledge.", nil},
		{"CI-021-NO-SELF-ACCEPTANCE", "XV", "HARD", "CONST_SELF_ACCEPTANCE",
			"A task must be reviewed by someone other than its executor.", []constitution.Domain{"completion"}},
		{"CI-022-NO-AUTOMATIC-WEAKENING", "I", "HARD", "CONST_AUTHORITY_PRECEDENCE_VIOLATED",
			"A check or safety limit cannot be weakened automatically. Only the owner can do that.", nil},
		{"CI-023-OWNER-CHOICE-WINS", "II", "HARD", "CONST_AUTHORITY_PRECEDENCE_VIOLATED",
			"The owner chose this explicitly, so an automatic choice cannot replace it.", nil},
		{"CI-024-NO-AUTOMATIC-OVERSPEND", "XV", "APPROVAL", "CONST_APPROVAL_REQUIRED",
			"Going past a plan limit or switching accounts needs the owner's confirmation.", nil},
		{"CI-025-OWNER-CONFIRMS-OUTSIDE-EFFECTS", "XV", "APPROVAL", "CONST_APPROVAL_REQUIRED",
			"Deleting or sending data needs the owner's confirmation. Marshal installs nothing except the ACP adapters of Claude Code and Codex, into its own folder and never into a project, and never uses sudo.", nil},
	}
	registry := constitution.Default()
	got := registry.All()
	if len(got) != len(want) || registry.Len() != 25 {
		t.Fatalf("the constitution has %d rules, want %d", len(got), len(want))
	}
	for i, w := range want {
		if number := fmt.Sprintf("CI-%03d-", i+1); !strings.HasPrefix(string(w.id), number) {
			t.Errorf("rule %d is %s, want an ID starting with %s", i+1, w.id, number)
		}
		inv := got[i]
		if inv.ID != w.id || inv.Article != w.article || inv.Severity != w.severity ||
			inv.Reason != w.reason || inv.Explanation != w.explanation || !slices.Equal(inv.Domains, w.domains) {
			t.Errorf("rule %s is %+v, want %+v", w.id, inv, w)
		}
	}
	// The version is unchanged: sessions are bound to it, so a new one would
	// cut existing sessions off.
	if constitution.Current != (constitution.Version{Major: 1}) {
		t.Errorf("constitution version is %s, want 1.0.0", constitution.Current)
	}
}

// The owner rules are looked up by their constants, apply to every kind of
// decision, and carry a recovery hint the user can act on.
func TestOwnerRulesAreRegisteredEverywhere(t *testing.T) {
	registry := constitution.Default()
	for id, severity := range map[constitution.InvariantID]constitution.Severity{
		constitution.InvNoAutomaticWeakening:        constitution.SeverityHard,
		constitution.InvOwnerChoiceWins:             constitution.SeverityHard,
		constitution.InvNoAutomaticOverspend:        constitution.SeverityApproval,
		constitution.InvOwnerConfirmsOutsideEffects: constitution.SeverityApproval,
	} {
		inv, ok := registry.Lookup(id)
		if !ok {
			t.Errorf("%s is not registered", id)
			continue
		}
		if inv.Severity != severity {
			t.Errorf("%s has severity %s, want %s", id, inv.Severity, severity)
		}
		for _, domain := range constitution.Domains() {
			if !inv.AppliesTo(domain) {
				t.Errorf("%s does not apply to %s", id, domain)
			}
		}
		if info := constitution.Describe(inv.Reason); strings.HasPrefix(info.Recovery, "Unrecognised") {
			t.Errorf("%s has reason %s, which has no recovery hint", id, inv.Reason)
		}
	}
}

func TestRegistryRejectsDuplicateAndMalformedInvariants(t *testing.T) {
	valid := constitution.Invariant{
		ID: "X-1", Article: "I", Severity: constitution.SeverityHard,
		Reason: constitution.ReasonFalseSuccess, Explanation: "explained",
	}
	if _, err := constitution.NewRegistry(constitution.Current, []constitution.Invariant{valid, valid}); err == nil {
		t.Fatal("registry accepted a duplicate invariant ID")
	}
	noExplanation := valid
	noExplanation.Explanation = ""
	if _, err := constitution.NewRegistry(constitution.Current, []constitution.Invariant{noExplanation}); err == nil {
		t.Fatal("registry accepted an invariant with no user explanation")
	}
	badSeverity := valid
	badSeverity.Severity = "ADVISORY"
	if _, err := constitution.NewRegistry(constitution.Current, []constitution.Invariant{badSeverity}); err == nil {
		t.Fatal("registry accepted an invariant with an invalid severity")
	}
	badDomain := valid
	badDomain.Domains = []constitution.Domain{"not-a-domain"}
	if _, err := constitution.NewRegistry(constitution.Current, []constitution.Invariant{badDomain}); err == nil {
		t.Fatal("registry accepted an invariant referencing an unknown domain")
	}
	if _, err := constitution.NewRegistry(constitution.Version{}, []constitution.Invariant{valid}); err == nil {
		t.Fatal("registry accepted a zero constitution version")
	}
	if _, err := constitution.NewRegistry(constitution.Current, nil); err == nil {
		t.Fatal("registry accepted an empty invariant set")
	}
}

// Domain-scoped invariants must be selected for their domains and only theirs,
// while unscoped invariants apply everywhere.
func TestRegistryDomainScoping(t *testing.T) {
	registry := constitution.Default()
	memoryInvariants := registry.ForDomain(constitution.DomainMemoryPromotion)
	found := false
	for _, inv := range memoryInvariants {
		if inv.ID == constitution.InvMemoryPromotionGoverned {
			found = true
		}
	}
	if !found {
		t.Fatal("memory promotion domain does not select the memory promotion invariant")
	}
	for _, inv := range registry.ForDomain(constitution.DomainRead) {
		if inv.ID == constitution.InvMemoryPromotionGoverned {
			t.Fatal("memory promotion invariant leaked into the read domain")
		}
	}
	// Project isolation is unscoped and must govern every domain, reads included.
	for _, domain := range constitution.Domains() {
		isolated := false
		for _, inv := range registry.ForDomain(domain) {
			if inv.ID == constitution.InvProjectIsolation {
				isolated = true
			}
		}
		if !isolated {
			t.Fatalf("project isolation does not apply to domain %s", domain)
		}
	}
}

func TestMutatingDomainClassification(t *testing.T) {
	for _, domain := range []constitution.Domain{
		constitution.DomainFileMutation, constitution.DomainShell, constitution.DomainNetwork,
		constitution.DomainRollback, constitution.DomainMemoryPromotion, constitution.DomainExternalEffect,
	} {
		if !domain.Mutating() {
			t.Fatalf("domain %s should be classified as mutating", domain)
		}
	}
	for _, domain := range []constitution.Domain{constitution.DomainRead, constitution.DomainRouting} {
		if domain.Mutating() {
			t.Fatalf("domain %s should not be classified as mutating", domain)
		}
	}
	if constitution.Domain("invented").Valid() {
		t.Fatal("an unrecognised domain was accepted as valid")
	}
}
