package webboard

// FirstUseRecheck names the read-only Board action and its token.
const FirstUseRecheck = "first-use/recheck"

// FirstUseBinding follows the Console's empty-screen condition. Bind just
// this action to the project and readiness evidence, leaving legacy card
// identities (including Say) unchanged. The notice that a program is missing
// says what the card says, so on its own it does not hide the card.
func FirstUseBinding(f Frame) string {
	if f.Screen != "ready" || f.Top.Run != "" || (f.Top.Inbox != 0 && !(f.Inbox.Setup && f.Top.Inbox == 1)) || f.Decision != nil || f.Paused != nil ||
		f.LastRun || f.NowLine.ChatPrompt != "" || f.NowLine.ChatStartup != "" || f.NowLine.ChatQueued ||
		f.MarshalSays.Text != "" || f.FirstUse == nil {
		return ""
	}
	if !f.FirstUse.asks() {
		return ""
	}
	return cardDigest(struct {
		Project string
		Card    *FirstUse
	}{f.Top.Project, f.FirstUse})
}

// asks reports whether the card has something for the owner to do: a program
// is missing, or no engine can work because each one is signed out. An engine
// in an unknown state may still work.
func (u *FirstUse) asks() bool {
	signedOut, usable := false, false
	for _, row := range u.Engines {
		switch {
		case row.State == "missing":
			return true
		case row.Required:
		case row.State == "not signed in":
			signedOut = true
		default:
			usable = true
		}
	}
	return signedOut && !usable
}
