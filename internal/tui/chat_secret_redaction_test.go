package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/memory/importer"
	"github.com/Zen1th53/marshal/internal/statepath"
)

// chatSecrets are keys in the formats an owner pastes into the chat.
var chatSecrets = []string{
	"sk-ant-api03-" + strings.Repeat("Ab3dE", 16),
	"sk-proj-" + strings.Repeat("Zq9Lm", 10),
	"ghp_" + strings.Repeat("aB1cD2eF3g", 4)[:36],
	"AKIA" + "IOSFODNN7EXAMPLE",
	"xoxb-123456789012-1234567890123-" + strings.Repeat("aBcD", 6),
	"AIza" + strings.Repeat("SyD3x", 7),
	"postgres://admin:" + "S3cretPassw0rd" + "@db.internal:5432/shop",
}

// A secret typed in the chat is kept neither in the channel
// (.marshal/stream/events.jsonl) nor in the chat tail kept for a provider
// switch; the rest of the message, and chat resume, stay intact.
func TestChatSecretsAreNotPersistedVerbatim(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, statepath.DirName), 0o700); err != nil {
		t.Fatal(err)
	}
	s, err := openStream(root)
	if err != nil {
		t.Fatal(err)
	}
	var tr importer.SessionTranscript
	tr.SessionID = "chat-1"
	for i, secret := range chatSecrets {
		tr.Messages = append(tr.Messages, importer.Message{Role: "user", Kind: importer.MessageKindText, Timestamp: time.Unix(int64(1000+i), 0).UTC(), Content: "use this key for the deploy: " + secret + " thanks"})
	}
	if err := publishNativeTranscript(s, "claude", tr); err != nil {
		t.Fatal(err)
	}
	tail := chatTail{}
	if !appendChatTail(&tail, "claude", tr, func(v string) string { return redactChatText(v, nil) }) {
		t.Fatal("chat tail kept nothing")
	}
	saveChatTail(root, tail)
	if len(tail.Messages) != len(chatSecrets) || !strings.Contains(tail.Messages[0].Text, "use this key for the deploy:") {
		t.Fatalf("the rest of the chat was lost from the tail: %+v", tail.Messages)
	}
	// Nothing under .marshal keeps a raw secret.
	err = filepath.Walk(filepath.Join(root, statepath.DirName), func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, secret := range chatSecrets {
			if strings.Contains(string(data), secret) {
				t.Errorf("%s keeps the secret %.8s… verbatim", filepath.Base(path), secret)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(chatTailPath(root)); err != nil {
		t.Fatalf("chat tail not saved: %v", err)
	}
	// Chat resume reads the channel back: what was kept has its text.
	entries, err := s.readAll()
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if !strings.Contains(e.Text, "use this key for the deploy:") {
			t.Fatalf("channel entry lost its text: %q", e.Text)
		}
	}
}
