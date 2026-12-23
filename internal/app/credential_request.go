package app

import (
	"errors"
	"fmt"
	"time"

	"github.com/Zen1th53/marshal/internal/netpolicy"
	"github.com/Zen1th53/marshal/internal/permission"
)

// credentialAnswerWindow is how long a request to use a provider's sign-in
// waits for the owner. The request's text, the wait behind it and its place in
// the inbox all end with it. Nothing is granted when it passes.
const credentialAnswerWindow = 90 * time.Second

// useEnd is when a use of the sign-in allowed now ends. The use window starts
// with the owner's answer, so a late answer grants no less and no more time
// than an early one, and never outlives the invocation that asked.
func (l *boundCredentialLease) useEnd(now time.Time) time.Time {
	window := boundTaskCredentialWindow
	if l.scope.Purpose == "probe" {
		window = 90 * time.Second
	}
	end := now.Add(window)
	if !l.until.IsZero() && l.until.Before(end) {
		end = l.until
	}
	return end
}

// credentialUseError is a provider launch that did not start because the owner
// did not answer, or refused, the request to use its sign-in. It says nothing
// about whether the provider is signed in.
type credentialUseError struct {
	provider string
	denied   bool
	cause    error
}

func (e *credentialUseError) Error() string {
	if e.denied {
		return fmt.Sprintf("you did not allow the use of your %s sign-in for this step, so it did not start", e.provider)
	}
	return fmt.Sprintf("the request to use your %s sign-in was not answered in time and expired, so this step did not start; run it again and answer the new request before the time it names", e.provider)
}

// CredentialUseSentence says for people that a step did not start because the
// owner did not allow the use of a sign-in, or did not answer; "" for any other
// error.
func CredentialUseSentence(err error) string {
	var use *credentialUseError
	if !errors.As(err, &use) {
		return ""
	}
	if use.denied {
		return fmt.Sprintf("You did not allow the use of your %s sign-in, so this step did not start.", use.provider)
	}
	return fmt.Sprintf("The question about using your %s sign-in was not answered in time, so this step did not start. Run it again and answer before the time the question names.", use.provider)
}

// checkReason completes "<provider> …" where a check could not run for it.
func (e *credentialUseError) checkReason() string {
	if e.denied {
		return "could not be checked: you did not allow the use of its sign-in"
	}
	return "could not be checked: nobody answered the request to use its sign-in in time"
}

// Unwrap keeps the refusal a refusal of the credential broker for callers.
func (e *credentialUseError) Unwrap() []error {
	if e.cause != nil {
		return []error{netpolicy.ErrCredentialBroker, e.cause}
	}
	return []error{netpolicy.ErrCredentialBroker}
}

// trackCredentialWait counts the launches waiting for one standing request.
func (r *Runtime) trackCredentialWait(provider string) func() {
	r.boundCredentials.mu.Lock()
	defer r.boundCredentials.mu.Unlock()
	if r.boundCredentials.standing == nil {
		r.boundCredentials.standing = map[string]int{}
	}
	r.boundCredentials.standing[provider]++
	return func() {
		r.boundCredentials.mu.Lock()
		defer r.boundCredentials.mu.Unlock()
		r.boundCredentials.standing[provider]--
	}
}

// PermissionRequestEnded reports whether what asked for this permission is
// known to be over, so an answer can no longer have an effect. A request this
// Runtime knows nothing about is never reported as ended.
func (r *Runtime) PermissionRequestEnded(req permission.Request) bool {
	if r == nil {
		return false
	}
	switch req.Kind {
	case "credential-bound":
		r.boundCredentials.mu.Lock()
		defer r.boundCredentials.mu.Unlock()
		lease := r.boundCredentials.byID[req.ApprovalBinding]
		return lease != nil && !lease.deciding && !lease.decided && (lease.closed || !time.Now().Before(lease.expires))
	case "credential":
		r.boundCredentials.mu.Lock()
		defer r.boundCredentials.mu.Unlock()
		waiting, known := r.boundCredentials.standing[req.Object]
		return known && waiting == 0
	case "network":
		if req.RunID == "" {
			return false
		}
		pending, err := r.egressRequestPending(req.RunID, req.Object)
		return err == nil && !pending
	}
	return false
}
