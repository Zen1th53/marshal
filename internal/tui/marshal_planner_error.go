package tui

import (
	"slices"
	"strings"
)

func (w *Workspace) observePlannerPaneError(pane, provider, frame string) {
	message := plannerPaneFailure(provider, frame)
	if message != "" {
		message = hideMarshalProtocol(w.redactedLabel(cleanBoard(message)))
	}
	c := &w.chatBinding
	c.mu.Lock()
	changed := c.errorPane != pane || c.paneError != message
	c.errorPane, c.paneError = pane, message
	c.mu.Unlock()
	if changed {
		if message != "" {
			if line, _ := planningContextLine(message); line != "" {
				w.RecordActivity(line)
			} else {
				w.RecordActivity("The planner reported an error: " + message + " Fix the provider or switch planners (m).")
			}
		}
		w.requestRepaint()
	}
}

func (w *Workspace) plannerPaneError() string {
	pane := w.sayPane()
	c := &w.chatBinding
	c.mu.Lock()
	defer c.mu.Unlock()
	if pane != "" && pane == c.errorPane && c.paneError != "" {
		return c.paneError
	}
	if w.followsHost() {
		return firstNonEmpty(w.attached.now().Faults.Chat, c.failure)
	}
	return c.failure
}

// plannerPaneFailure reads the latest terminal turn, including wrapped
// diagnostics. The pane can stay open and idle after a provider refuses.
func plannerPaneFailure(provider, frame string) string {
	lines := plainPaneLines(frame)
	if chatActiveWork(lines) {
		return ""
	}
	var diagnostic []string
	wrapped := false
	for _, raw := range strings.Split(StripANSI(frame), "\n") {
		line := strings.TrimSpace(strings.Trim(strings.TrimSpace(raw), "│┃║|"))
		switch {
		case isPromptLine(line):
			if !slices.Contains(promptMarkers, line) {
				diagnostic = nil
			}
			wrapped = false
		case line == "" || isBoxRule(line):
			wrapped = false
		case isPlannerProviderError(provider, line):
			diagnostic = []string{line}
			wrapped = true
		case strings.Contains(line, " · "):
			wrapped = false
		case wrapped && len(diagnostic) < 5:
			diagnostic = append(diagnostic, line)
		}
	}
	if len(diagnostic) == 0 {
		return chatNetworkError(frame, "", "")
	}
	return strings.Join(diagnostic, " ")
}

func isPlannerProviderError(provider, line string) bool {
	low := strings.ToLower(line)
	if detectProviderAuthFailure(provider, line) {
		return true
	}
	for _, prefix := range []string{
		"api error:", "error:", "providererror", "provider error", "model not found",
		"rate limit", "usage limit", "you've hit your usage limit", "you have reached your usage limit",
		"quota exceeded", "insufficient_quota", "too many requests", "authenticationerror",
		"invalid api key", "unauthorized", "region is not enabled",
	} {
		if strings.HasPrefix(strings.TrimLeft(low, "⚠!• "), prefix) {
			return true
		}
	}
	return false
}
