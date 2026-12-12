//go:build !governed

package marshal

// Fresh private projects delegate acceptance to the authenticated Marshal role.
// Saved settings and approved task scopes remain
// authoritative; selecting this default never grants a worker extra authority.
func buildDefaultSettings() Settings {
	return Settings{AcceptanceMode: AcceptMarshal, ReworkLimit: 2, Control: ControlFree, WorkerStallMinutes: 15, ReviewPolicy: DefaultReviewPolicy()}
}
