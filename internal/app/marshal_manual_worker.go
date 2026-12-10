package app

import (
	"errors"
	"regexp"
	"strings"

	"github.com/Zen1th53/marshal/internal/marshal"
)

const agySubagentsPending = "the agy worker ended its turn while waiting for subagents"

// Match a pending wait in the final reply. A mention of subagents alone can
// be part of a completed task, for example when documenting worker behavior.
var agySubagentWait = regexp.MustCompile(`(?i)(?:^|[.!?]\s+|\b(?:i am|i['’]m|i will|i['’]ll|i need to|i have to|and am)\s+)(?:(?:still|now|currently)\s+)?(?:blocked\s+)?(?:wait(?:ing)? (?:for|on|until)|await(?:ing)?)\b[^.!?]{0,200}\b(?:sub[- ]?agents?|background agents?)\b`)

func manualAgyWaitingForSubagents(h marshal.HandIn) bool {
	return marshal.ManualSafeguardsOptional && h.Provider == "agy" && h.Mode == marshal.Native &&
		len(h.Claims) > 0 && agySubagentWait.MatchString(strings.Join(strings.Fields(h.Claims[len(h.Claims)-1]), " "))
}

func validateManualWorkerCompletion(manual bool, h marshal.HandIn) error {
	if manual && manualAgyWaitingForSubagents(h) {
		return errors.New(agySubagentsPending)
	}
	return nil
}

func manualWorkerBuildDetails(h marshal.HandIn) string {
	return manualWorkerBuildDetailsWithReason(h, workerReason(h))
}

func manualWorkerBuildDetailsWithReason(h marshal.HandIn, reason string) string {
	details := ""
	if marshal.ManualSafeguardsOptional && len(h.PermissionDenials) > 0 {
		denials := strings.Join(h.PermissionDenials, ", ")
		details = ". The headless runner denied permission for " + manualBuildText(denials, 600)
	}
	if manualAgyWaitingForSubagents(h) {
		details += ". " + agySubagentsPending
	}
	return details + reason + observedCheckExits(h)
}
