package tui

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/Zen1th53/marshal/internal/statepath"
)

// runtimeEvidenceMeta identifies the runtime context of one retained evidence
// write under state storage.
type runtimeEvidenceMeta struct {
	RunID    string `json:"run_id,omitempty"`
	LaunchID string `json:"launch_id,omitempty"`
	Event    string `json:"event,omitempty"`
	Source   string `json:"source,omitempty"`
	Actor    string `json:"actor,omitempty"`
}

// runtimeEvidenceReceipt is the redacted metadata written beside timestamped
// and latest evidence files under the state/evidence root.
type runtimeEvidenceReceipt struct {
	Identifier  string `json:"identifier"`
	RunID       string `json:"run_id,omitempty"`
	LaunchID    string `json:"launch_id,omitempty"`
	Event       string `json:"event,omitempty"`
	Source      string `json:"source,omitempty"`
	Actor       string `json:"actor,omitempty"`
	Digest      string `json:"digest"`
	Timestamp   string `json:"timestamp"`
	Timestamped string `json:"timestamped_file"`
	Latest      string `json:"latest_file"`
	Bytes       int    `json:"bytes"`
}

func validEvidenceIdentifier(identifier string) bool {
	if identifier == "" || strings.ContainsAny(identifier, "/\\") || strings.Contains(identifier, "..") {
		return false
	}
	return !strings.ContainsFunc(identifier, unicode.IsControl)
}

// writeRuntimeEvidence is the single runtime writer for retained evidence under
// the project's state/evidence root. It redacts evidence content and metadata,
// records run/launch/event and an opaque SHA-256 digest, writes timestamped and
// latest files for reader compatibility, and never creates a Git commit.
func writeRuntimeEvidence(root, identifier, evidence string, meta runtimeEvidenceMeta) (runtimeEvidenceReceipt, error) {
	if strings.TrimSpace(root) == "" {
		return runtimeEvidenceReceipt{}, fmt.Errorf("missing evidence root")
	}
	if !validEvidenceIdentifier(identifier) {
		return runtimeEvidenceReceipt{}, fmt.Errorf("invalid evidence identity")
	}
	dir := filepath.Join(root, statepath.DirName, "evidence")
	if err := statepath.CheckPath(root, dir); err != nil {
		return runtimeEvidenceReceipt{}, fmt.Errorf("evidence directory refused: %w", err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return runtimeEvidenceReceipt{}, fmt.Errorf("create evidence directory: %w", err)
	}
	fs, err := os.OpenRoot(dir)
	if err != nil {
		return runtimeEvidenceReceipt{}, err
	}
	defer fs.Close()
	redacted := redactRetainedEvidence(evidence)
	sum := sha256.Sum256([]byte(redacted))
	digest := "sha256:" + hex.EncodeToString(sum[:])

	now := time.Now().UTC()
	timestamp := now.Format("20060102-150405.000000000")
	timestampedName := fmt.Sprintf("%s-%s.txt", identifier, timestamp)
	latestName := latestEvidenceName(identifier)
	path := filepath.Join(dir, timestampedName)
	latest := filepath.Join(dir, latestName)
	if err := statepath.CheckPath(root, path); err != nil {
		return runtimeEvidenceReceipt{}, fmt.Errorf("evidence file refused: %w", err)
	}
	if err := statepath.CheckPath(root, latest); err != nil {
		return runtimeEvidenceReceipt{}, fmt.Errorf("latest evidence file refused: %w", err)
	}
	if err := fs.WriteFile(timestampedName, []byte(redacted), 0o600); err != nil {
		return runtimeEvidenceReceipt{}, fmt.Errorf("write evidence file: %w", err)
	}
	if err := fs.WriteFile(latestName, []byte(redacted), 0o600); err != nil {
		return runtimeEvidenceReceipt{}, fmt.Errorf("write latest evidence file: %w", err)
	}

	receipt := runtimeEvidenceReceipt{
		Identifier:  identifier,
		RunID:       RedactContent(strings.TrimSpace(meta.RunID), nil),
		LaunchID:    RedactContent(strings.TrimSpace(meta.LaunchID), nil),
		Event:       RedactContent(strings.TrimSpace(meta.Event), nil),
		Source:      RedactContent(strings.TrimSpace(meta.Source), nil),
		Actor:       RedactContent(strings.TrimSpace(meta.Actor), nil),
		Digest:      digest,
		Timestamp:   now.Format(time.RFC3339Nano),
		Timestamped: timestampedName,
		Latest:      latestName,
		Bytes:       len(redacted),
	}
	metaJSON, err := json.MarshalIndent(receipt, "", "  ")
	if err != nil {
		return runtimeEvidenceReceipt{}, fmt.Errorf("encode evidence metadata: %w", err)
	}
	metaPath := filepath.Join(dir, fmt.Sprintf("%s-%s.meta.json", identifier, timestamp))
	latestMetaPath := filepath.Join(dir, fmt.Sprintf("%s-latest.meta.json", identifier))
	if err := statepath.CheckPath(root, metaPath); err != nil {
		return runtimeEvidenceReceipt{}, err
	}
	if err := statepath.CheckPath(root, latestMetaPath); err != nil {
		return runtimeEvidenceReceipt{}, err
	}
	if err := fs.WriteFile(filepath.Base(metaPath), metaJSON, 0o600); err != nil {
		return runtimeEvidenceReceipt{}, fmt.Errorf("write evidence metadata: %w", err)
	}
	if err := fs.WriteFile(filepath.Base(latestMetaPath), metaJSON, 0o600); err != nil {
		return runtimeEvidenceReceipt{}, fmt.Errorf("write latest evidence metadata: %w", err)
	}
	return receipt, nil
}

func saveAgentEvidence(root, identifier, evidence string) error {
	_, err := writeRuntimeEvidence(root, identifier, evidence, runtimeEvidenceMeta{
		Event:  "agent-evidence",
		Source: "runtime",
	})
	return err
}

// recordOutsideRunEvidence persists redacted out-of-run evidence under state
// storage through the single runtime evidence writer, never via a Git commit.
func (w *Workspace) recordOutsideRunEvidence(root, identifier, evidence string, meta runtimeEvidenceMeta) (runtimeEvidenceReceipt, error) {
	if root == "" {
		root = w.providerRoot()
	}
	if meta.RunID == "" {
		meta.RunID = w.activeMarshalRunID()
	}
	if meta.LaunchID == "" {
		meta.LaunchID = w.currentAskLaunchID(marshalProposal{})
	}
	if meta.Event == "" {
		meta.Event = "outside-run-evidence"
	}
	if meta.Source == "" {
		meta.Source = "runtime"
	}
	return writeRuntimeEvidence(root, identifier, evidence, meta)
}

func taskEvidenceIdentifier(runID, taskID string) string {
	if runID != "" {
		return "task-" + runID + "-" + taskID
	}
	return "task-" + taskID
}
