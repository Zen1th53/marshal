package standing

import "strings"

// Engine is what is known of an engine.
type Engine struct {
	Found    bool // its program is on this computer
	Usable   bool
	SignedIn bool   // it is known to be signed in
	Account  string // who is signed in, or ""
	Plan     string
	Why      string // what the last look at it said in place of an answer, or ""
	Failed   bool   // it was looked at just now, and that did not work
}

// Say returns one sentence on how the engine stands, and whether signing in is
// what it needs.
func Say(e Engine) (sentence string, signedOut bool) {
	switch {
	case !e.Found:
		return "Not installed on this computer.", false
	case e.Why != "":
		return e.Why, !e.Usable && !e.SignedIn
	case e.Failed && (e.Usable || e.SignedIn):
		return "Marshal could not find out how it stands.", false
	case !e.Usable && e.SignedIn:
		return "Installed and signed in, but it cannot be used now.", false
	case !e.Usable:
		return "Installed, but not signed in.", true
	case !e.SignedIn:
		return "Installed. Whether it is signed in shows when it is used or looked at again.", false
	}
	says := "Ready"
	if who := strings.TrimSpace(e.Account); who != "" {
		says += ", signed in as " + who
	}
	if plan := strings.TrimSpace(e.Plan); plan != "" {
		says += ", plan " + plan
	}
	return says + ".", false
}
