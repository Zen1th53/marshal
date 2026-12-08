package verification

import (
	"time"
)

func AttestationCurrent(a CompletionAttestation, session Session) error {
	if a.VerificationID != session.ID || a.VerificationVersion != session.Version || a.Decision != Evaluate(session, session.Binding, time.Now().UTC()) {
		return ErrBindingMismatch
	}
	return a.Verify(session.Binding)
}
