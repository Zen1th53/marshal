package tui

import "testing"

func TestViewChatSettingPersists(t *testing.T) {
	root := t.TempDir()
	if loadChatView(root) != "tmux" {
		t.Fatal("default chat view is not the provider terminal")
	}
	if err := saveChatView(root, "native"); err != nil {
		t.Fatal(err)
	}
	if loadChatView(root) != "native" {
		t.Fatal("explicit native choice not persisted")
	}
	if err := saveChatView(root, "tmux"); err != nil {
		t.Fatal(err)
	}
	if loadChatView(root) != "tmux" {
		t.Fatal("tmux not persisted")
	}
}

func TestMarshalChatDefaultsToProviderTerminalForClaudeAndCodex(t *testing.T) {
	for _, provider := range []string{"claude", "codex"} {
		t.Run(provider, func(t *testing.T) {
			root := t.TempDir()
			w := &Workspace{workDir: root}
			if w.nativeChatWanted() {
				t.Fatal("default selected structured chat")
			}
			if err := saveChatView(root, "native"); err != nil {
				t.Fatal(err)
			}
			w = &Workspace{workDir: root}
			if !w.nativeChatWanted() {
				t.Fatal("explicit native choice was ignored")
			}
		})
	}
}
