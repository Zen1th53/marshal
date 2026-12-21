package webboard

// FirstUseRecheck names the read-only Board action and its token.
const FirstUseRecheck = "first-use/recheck"

// FirstUseBinding follows the Console's empty-screen condition. Bind just
// this action to the project and readiness evidence, leaving legacy card
// identities (including Say) unchanged.
func FirstUseBinding(f Frame) string {
	if f.Screen != "ready" || f.Top.Run != "" || f.Top.Inbox != 0 || f.Decision != nil || f.Paused != nil ||
		f.LastRun || f.NowLine.ChatPrompt != "" || f.NowLine.ChatStartup != "" || f.NowLine.ChatQueued ||
		f.MarshalSays.Text != "" || f.FirstUse == nil {
		return ""
	}
	for _, row := range f.FirstUse.Engines {
		if row.State == "missing" {
			return cardDigest(struct {
				Project string
				Card    *FirstUse
			}{f.Top.Project, f.FirstUse})
		}
	}
	return ""
}
