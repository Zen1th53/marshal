package acpadapter

import "fmt"

// Reason says why there is no adapter to start.
type Reason string

const (
	NoNode         Reason = "no-node"
	NodeTooOld     Reason = "node-too-old"
	NodeUnreadable Reason = "node-unreadable"
	NoNPM          Reason = "no-npm"
	NoCLI          Reason = "no-cli"
	CLITooOld      Reason = "cli-too-old"
	CLIUnreadable  Reason = "cli-unreadable"
	Offline        Reason = "offline"        // nothing installed and no network
	InstallFailed  Reason = "install-failed" // nothing installed and npm failed
	NoneStarts     Reason = "none-starts"    // no version that answers
	NeedsDownload  Reason = "needs-download" // the caller did not allow the download
	UserSetup      Reason = "user-setup"     // the provider refuses the user's own setup; Detail names what is wrong
)

// Problem is a reason to use Marshal's own connection. Every other error of
// Launch is the end of the caller's context.
type Problem struct {
	Reason  Reason
	Adapter Adapter
	Found   string // the version that is too old
	Detail  string // what went wrong, in words for the user except with NoneStarts
	Version string // the version that would be downloaded
}

// Error is the reason as part of a sentence.
func (p *Problem) Error() string {
	a := p.Adapter
	node := fmt.Sprintf("the ACP adapter needs Node.js %d or newer, and ", a.MinNode)
	switch p.Reason {
	case NoNode:
		return node + "this machine has none"
	case NodeTooOld:
		return node + "this machine has Node.js " + p.Found
	case NodeUnreadable:
		return node + "the one on this machine did not tell its version"
	case NoNPM:
		return "npm is needed to download the ACP adapter, and this machine has none"
	case NoCLI:
		return fmt.Sprintf("the adapter needs %s %s or newer, and this machine has none", a.Name, a.MinCLI)
	case CLITooOld:
		return fmt.Sprintf("the adapter needs %s %s or newer, and this machine has %s", a.Name, a.MinCLI, p.Found)
	case CLIUnreadable:
		return fmt.Sprintf("the adapter needs %s %s or newer, and the one on this machine did not tell its version", a.Name, a.MinCLI)
	case Offline:
		return "the adapter could not be downloaded (no network)"
	case InstallFailed:
		return "the adapter could not be downloaded (" + p.Detail + ")"
	case UserSetup:
		return p.Detail
	case NeedsDownload:
		return "the ACP adapter is not downloaded yet"
	}
	return "the ACP adapter did not start"
}

// Line is the whole sentence for the screen.
func (p *Problem) Line() string {
	line := p.Adapter.Name + " is running on Marshal's own connection: " + p.Error() + "."
	if p.Reason == UserSetup {
		line += " Once that is put right, the next conversation uses the adapter."
	}
	return line
}
