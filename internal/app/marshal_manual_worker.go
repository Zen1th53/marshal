package app

import (
	"errors"
	"regexp"
	"strings"

	"github.com/Zen1th53/marshal/internal/marshal"
)

const agySubagentsPending = "the agy worker ended its turn while waiting for subagents"

var (
	agySentenceEnd = regexp.MustCompile(`[.!?]+["”’')\]]*(?:\s+|$)`)
	agySubagent    = regexp.MustCompile(`(?i)\bsubagents?\b`)
	agyWaiting     = regexp.MustCompile(`(?i)\b(?:wait|waiting)\b`)
	agyWaited      = regexp.MustCompile(`(?i)\bwaited\b`)
)

func manualAgyWaitingForSubagents(h marshal.HandIn) bool {
	if !marshal.ManualSafeguardsOptional || h.Provider != "agy" || h.Mode != marshal.Native || len(h.Claims) == 0 {
		return false
	}
	for _, sentence := range agySentenceEnd.Split(h.Claims[len(h.Claims)-1], -1) {
		if agyWaiting.MatchString(sentence) && agySubagent.MatchString(sentence) && !agyWaited.MatchString(sentence) {
			return true
		}
	}
	return false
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
		details = ". The headless runner denied permission for " + manualBuildText(denials, 4000)
	}
	if manualAgyWaitingForSubagents(h) {
		details += ". " + agySubagentsPending
	}
	return details + reason + observedCheckExits(h)
}
