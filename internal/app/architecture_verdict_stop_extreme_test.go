//go:build !governed

package app

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/projectcontext"
)

// The v0.7.6 memory trial: the final check's architecture review found the
// rule "every public function has a docstring" not met (Cart.add_item had
// none) and recorded INCOMPATIBLE. Marshal paused with "the final check could
// not be tied to the project's accepted design" and "press Enter to retry";
// four retries checked the same code and failed the same way. The verdict
// must read as a verdict, naming the rule and the checker's reason.
func TestFinalArchitectureVerdictNotAcceptedNamesTheRule(t *testing.T) {
	r, ctx, cli, envelope, id, _ := completionRuntimeFixture(t, "complete")
	binary, err := os.ReadFile(cli.Binary)
	if err != nil {
		t.Fatal(err)
	}
	const recorded = "Names are snake_case, but the public method Cart.add_item has no docstring."
	failing := "[{'obligation_id':x,'status':('FAIL' if x.startswith('invariant:') else 'PASS'),'reason':('" + recorded + "' if x.startswith('invariant:') else 'Explicit isolated host architecture fixture'),'evidence_refs':['obligation:'+x,'workspace:'+data['Tree']]} for x in data['Obligations']]"
	text := strings.Replace(string(binary), "[{'obligation_id':x,'status':'PASS','reason':'Explicit isolated host architecture fixture','evidence_refs':['obligation:'+x,'workspace:'+data['Tree']]} for x in data['Obligations']]", failing, 1)
	if text == string(binary) {
		t.Fatal("fixture reviewer script changed shape")
	}
	if err = os.WriteFile(cli.Binary, []byte(text), 0o700); err != nil {
		t.Fatal(err)
	}
	accepted, err := r.store.ReadAcceptedProjectContract(ctx, r.ProjectContractBinding())
	if err != nil || len(accepted.Contract.Invariants) == 0 {
		t.Fatal("fixture has no accepted invariant", err)
	}
	session, err := r.store.GetVerificationSession(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	_, err = r.Verification().completeRequiredContextAttestationWithCLI(ctx, session, envelope, "memory-trial-regression", cli)
	if err == nil {
		t.Fatal("an INCOMPATIBLE architecture review completed the check")
	}
	var notAccepted *architectureNotAcceptedError
	if !errors.As(err, &notAccepted) {
		t.Fatalf("not-accepted verdict reported as a binding problem: %v", err)
	}
	reason, next, code, ok := r.Marshal().verificationVerdictStop(ctx, err)
	if !ok || code != marshal.CodeVerificationFailed {
		t.Fatalf("verdict stop = %q %q %q %v", reason, next, code, ok)
	}
	if strings.Contains(reason, "could not be tied") || !strings.HasPrefix(reason, marshal.VerificationNotAccepted) ||
		!strings.Contains(reason, accepted.Contract.Invariants[0]) || !strings.Contains(reason, "Cart.add_item has no docstring") {
		t.Fatalf("pause does not name the rule and the reason: %q", reason)
	}
	// v0.9.2: the architecture is changed and accepted on the Web Board.
	if !strings.Contains(next, "on the Web Board") || !strings.Contains(next, "Fix the code") {
		t.Fatalf("next step: %q", next)
	}
	// Gates that refused on the old error keep refusing.
	if !errors.Is(err, projectcontext.ErrReviewPending) {
		t.Fatal("verdict no longer refuses as review-pending")
	}
}

func TestArchitectureObligationText(t *testing.T) {
	c := projectcontext.Contract{Invariants: []string{"All money is integer cents", "every public function has a docstring"}}
	for id, want := range map[string]string{
		"invariant:1":    `the architecture rule "every public function has a docstring"`,
		"invariant:9":    "invariant:9",
		"component:cart": "the component cart",
		"memory:MEM-1":   "the confirmed memory record MEM-1",
	} {
		if got := architectureObligationText(c, id); got != want {
			t.Errorf("%s: %q, want %q", id, got, want)
		}
	}
}
