//go:build !governed

package app

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/Zen1th53/marshal/internal/archconform"
	"github.com/Zen1th53/marshal/internal/architectureworkspace"
	"github.com/Zen1th53/marshal/internal/projectcontext"
)

// ArchitectureWorkspace reads the accepted contract and the existing HEAD check.
func (r *Runtime) ArchitectureWorkspace(ctx context.Context, reviewer ...architectureworkspace.Finding) (architectureworkspace.Snapshot, error) {
	if r == nil || r.store == nil {
		return architectureworkspace.Snapshot{}, errors.New("no runtime")
	}
	accepted, err := r.store.ReadAcceptedProjectContract(ctx, r.ProjectContractBinding())
	if err != nil {
		return architectureworkspace.Snapshot{}, err
	}
	baseline := architectureBaseline(r.ProjectRoot())
	report, checkErr := r.ArchitectureConformance(ctx, "HEAD")
	observations := architectureObservations(report)
	observations = architectureworkspace.WithProvenance(observations, architectureworkspace.Provenance{Delivery: architectureworkspace.StableID("head", baseline.Commit+"\x00"+baseline.DirtyDigest), Commit: baseline.Commit})
	snapshot, err := architectureworkspace.Project(accepted.Contract, nil)
	if err != nil {
		return snapshot, err
	}
	records, err := r.store.ObserveArchitectureWorkspace(ctx, r.ProjectContractBinding().StorageID, accepted.Contract, append(observations, reviewer...))
	if err != nil {
		return snapshot, err
	}
	snapshot = records.Overlay(snapshot)
	if loadErr := architectureworkspace.LoadFunctions(r.ProjectRoot(), &snapshot); loadErr != nil {
		snapshot.Notice = "The functions of the code could not be read. "
	}
	snapshot.Notice += "This is the architecture you accepted, compared with the last commit. A finding without a line number is about the whole file. Your notes and the findings of reviewers stay after a restart."
	if checkErr != nil {
		snapshot.Notice += " The code could not be compared with it."
	} else if report.Truncated || report.MoreFindings > 0 || report.UnownedFiles > len(report.UnownedSample) {
		snapshot.Notice += " Only a part of the findings is listed."
	}

	project := r.ProjectContractBinding().StorageID
	history, historyErr := r.store.ArchitectureSetHistory(ctx, project)
	if historyErr != nil {
		return snapshot, historyErr
	}
	if len(history) == 0 {
		after := architectureBaseline(r.ProjectRoot())
		if baseline.Commit != after.Commit || baseline.DirtyDigest != after.DirtyDigest {
			return snapshot, errors.New("source baseline changed; refresh architecture")
		}
		set, setErr := architectureworkspace.NewLegacySet(accepted.Contract, records, snapshot, baseline)
		if setErr != nil {
			return snapshot, setErr
		}
		if setErr = r.store.AppendArchitectureSet(ctx, project, set); setErr != nil {
			// Another reader may have imported the same legacy contract first.
			if _, readErr := r.store.ReadArchitectureSet(ctx, project, "NOW", 1); readErr != nil {
				return snapshot, setErr
			}
		}
		history, err = r.store.ArchitectureSetHistory(ctx, project)
	}
	snapshot.History = history
	// Like the live badge below, this stays out of a saved revision.
	r.namePartChanges(ctx, &snapshot)
	// The live badge is set after any saved revision was made from this
	// view, so a saved revision never carries one.
	if head := r.ArchitectureRevisionCommit(ctx); head != "" {
		report, checkErr = r.checkArchitectureConformance(ctx, accepted.Contract, head)
	}
	snapshot.Drift = architectureDrift(report, checkErr, records)
	return snapshot, err
}

// architectureDrift is the Board's badge: DRIFTED when the whole-tree check
// of the checked commit failed a rule (the same status `marshal architecture
// check` reports) or a Manual run recorded drift the owner has not closed,
// PENDING when the check could not run, otherwise PARTIAL (no failure found,
// but not a full verification). A legacy contract's undeclared uses are
// undecided there, so they keep the badge PARTIAL, not DRIFTED.
func architectureDrift(report ArchitectureConformance, checkErr error, records architectureworkspace.Records) *architectureworkspace.Drift {
	d := &architectureworkspace.Drift{Commit: report.Commit}
	if checkErr == nil && report.Status == archconform.Drifted {
		d.HeadFindings = report.Failures
	}
	for _, f := range records.Findings {
		if f.Status != "open" && f.Status != "planned" && f.Status != "fixing" {
			continue
		}
		for _, p := range f.Provenance {
			if strings.HasPrefix(p.Delivery, architectureManualDrift+"-") {
				d.ManualFindings++
				break
			}
		}
	}
	switch {
	case d.HeadFindings > 0 || d.ManualFindings > 0:
		d.State = architectureworkspace.DriftDrifted
		var parts []string
		if d.HeadFindings > 0 {
			parts = append(parts, fmt.Sprintf("%d rule failure(s) in the checked commit, such as a use of another part without a declared dependency or source that belongs to no part", d.HeadFindings))
		}
		if d.ManualFindings > 0 {
			parts = append(parts, fmt.Sprintf("%d drift finding(s) recorded by Manual runs and not closed", d.ManualFindings))
		}
		d.Reason = strings.Join(parts, "; ") + "."
	case checkErr != nil:
		d.State = architectureworkspace.DriftPending
		d.Reason = "The code could not be checked against the accepted architecture."
	default:
		d.State = architectureworkspace.DriftPartial
		d.Reason = "No drift found. Imports are read from source text and not every rule is checked yet, so this is not a full verification."
		if report.UnownedFiles > 0 {
			d.Reason += fmt.Sprintf(" %d file(s) belong to no part.", report.UnownedFiles)
		}
		if n := len(report.Unknown) + report.MoreUnknown; n > 0 {
			d.Reason += fmt.Sprintf(" %d rule(s) could not be decided.", n)
		}
	}
	if checkErr == nil && report.Legacy {
		d.Reason += " " + architectureLegacyRules
	}
	if checkErr == nil {
		d.Sync = report.SyncCount
		// What a revision written from the code would settle. A legacy
		// architecture's failures are judged by the earlier rules, so
		// only the adoption is offered for it.
		offer := architectureworkspace.RevisionOffer{Unused: report.SyncCount, Adoption: report.Legacy}
		if !report.Legacy {
			offer.Unowned, offer.Emptied = report.FailureCounts[archconform.KindUnowned], report.FailureCounts[archconform.KindEmptiedPart]
			offer.Anchors, offer.NewUses = report.FailureCounts[archconform.KindMissingAnchor], report.NewUses
		}
		if offer != (architectureworkspace.RevisionOffer{}) {
			d.Revision = &offer
		}
	}
	if g := report.Grouping; checkErr == nil && g != nil && g.Parts > 0 {
		d.Grouping = &architectureworkspace.Grouping{Parts: g.Parts, LargestPart: g.LargestPart, LargestShare: archconform.Share(g.LargestFiles, g.Files),
			CrossingShare: archconform.Share(g.CrossingUses, g.DirectoryUses), DirectoryUses: g.DirectoryUses, StructureOnly: report.StructureOnly}
	}
	return d
}

// architectureLegacyRules tells the owner that the accepted architecture is
// checked under the rules it was accepted with.
const architectureLegacyRules = "Legacy architecture: it was accepted before Marshal held architectures to exact ownership, so it is checked under the earlier rules. The next revision the Marshal submits is held to the exact ones."

func architectureObservations(report ArchitectureConformance) []architectureworkspace.Finding {
	observations := architectureworkspace.Conformance(report.Findings)
	for _, file := range report.UnownedSample {
		observations = append(observations, architectureworkspace.Finding{Title: "File has no contract owner", Evidence: file, Source: "conformance", Severity: "warning", Status: "open"})
	}
	for _, part := range report.UnimplementedParts {
		observations = append(observations, architectureworkspace.Finding{Title: "No tracked implementation files for this component", Part: part, Source: "conformance", Severity: "warning", Status: "open"})
	}
	return observations
}

func (r *Runtime) architectureReviewConformance(ctx context.Context, contract projectcontext.Contract) ([]architectureworkspace.Finding, string) {
	for _, part := range contract.Components {
		if part.Removed || len(part.Paths) == 0 {
			continue
		}
		report, err := r.checkArchitectureConformance(ctx, contract, "HEAD")
		if err != nil {
			return nil, "The code could not be compared with the last commit."
		}
		notice := ""
		if report.Truncated || report.MoreFindings > 0 || report.UnownedFiles > len(report.UnownedSample) {
			notice = "Only a part of the findings is listed."
		}
		return architectureObservations(report), notice
	}
	return nil, ""
}
