package app

import (
	"fmt"
	"github.com/Zen1th53/marshal/internal/store"
)

func runNoticeText(entry store.NoticeOutboxEntry, rendered string) string {
	text := fmt.Sprintf("## MARSHAL run %s · %s\n\n%s\n", RedactApprovalText(entry.Transition), RedactApprovalText(entry.RunID), rendered)
	if entry.TaskID != "" {
		text += "Task: " + RedactApprovalText(entry.TaskID) + "\n"
	}
	if entry.Status != "" {
		text += "Code: " + RedactApprovalText(entry.Status) + "\n"
	}
	if next := RedactApprovalText(entry.Command); next != "" {
		text += "Next: " + next + "\n"
	}
	return text + "\n"
}

// limitNoticeText is an adapter limit notice as the Marshal's inbox shows it.
func limitNoticeText(entry store.NoticeOutboxEntry, rendered string) string {
	text := fmt.Sprintf("## MARSHAL limit reached · %s\n\n%s\n", RedactApprovalText(entry.Status), rendered)
	if next := RedactApprovalText(entry.Command); next != "" {
		text += "Next: " + next + "\n"
	}
	return text + "\n"
}

func MarshalNoticeText(entry store.NoticeOutboxEntry, rendered string) string {
	if entry.Category == RunNoticeCategory || entry.Category == TaskNoticeCategory {
		return runNoticeText(entry, rendered)
	}
	if entry.Category == LimitNoticeCategory {
		return limitNoticeText(entry, rendered)
	}
	header := fmt.Sprintf("## MARSHAL approval %s · %s\n\n%s\n", entry.Transition, entry.ApprovalID, rendered)
	if entry.Command != "" {
		header += fmt.Sprintf("Command: `%s` (authority: %s, destination: %s)\n", entry.Command, entry.Authority, entry.Destination)
	}
	return header + "\n"
}
