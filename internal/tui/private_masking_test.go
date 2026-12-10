package tui

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/statepath"
)

func TestTaskExitAnnouncementMasksErrorText(t *testing.T) {
	_, message := taskExitAnnouncement("T-1", 1, "", false, errors.New("exit: --token s3cr3t bob@x.org"), false, "", nil)
	if !strings.Contains(message, "--token [redacted] <email>") || strings.Contains(message, "s3cr3t") {
		t.Fatalf("message = %q", message)
	}
}

func TestWriteRuntimeEvidenceMasksPrivateValues(t *testing.T) {
	root := t.TempDir()
	receipt, err := writeRuntimeEvidence(root, "task-masked", "reply bob@example.com --token=abc /home/carol/x\n", runtimeEvidenceMeta{Event: "masked"})
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, statepath.DirName, "evidence")
	for _, name := range []string{receipt.Timestamped, receipt.Latest} {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"<email>", "--token=[redacted]", "~/x"} {
			if !strings.Contains(string(b), want) {
				t.Fatalf("%s lacks %q: %q", name, want, b)
			}
		}
		sum := sha256.Sum256(b)
		if receipt.Digest != "sha256:"+hex.EncodeToString(sum[:]) {
			t.Fatalf("%s: digest is not over the masked bytes", name)
		}
	}
}
