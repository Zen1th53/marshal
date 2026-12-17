package app

// maskProviderError keeps typed failures available to retry and cancellation
// checks while exposing only the masked diagnostic to callers.
func maskProviderError(err error) error {
	if err == nil {
		return nil
	}
	raw := err.Error()
	text := redactWorkerDiagnostic(raw)
	if text == raw {
		return err
	}
	return &providerError{text: text, cause: err}
}

type providerError struct {
	text  string
	cause error
}

func (e *providerError) Error() string { return e.text }
func (e *providerError) Unwrap() error { return e.cause }
