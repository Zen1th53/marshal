package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/Zen1th53/marshal/internal/hostgit"
	"github.com/Zen1th53/marshal/internal/hostlog"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/projectid"
	"github.com/Zen1th53/marshal/internal/sessionmcp"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/store"
)

// AdoptProject confirms a move or copy of an initialized project.
func AdoptProject(ctx context.Context, root string) error {
	r, err := OpenWithOptions(ctx, root, Options{
		adoptProject: true, RequireLifecycleOwner: true,
		DeferKnowledgeIndex: true, DeferMemoryProjections: true,
	})
	if err != nil {
		return err
	}
	defer r.Close()
	_, err = r.OpenLocalControl(ctx)
	return err
}

// StateTrackedInGit reports whether the repository itself carries files under
// the Marshal state folder: such state came with a clone, not from this user's
// own work, and must not be adopted without a clear decision.
func StateTrackedInGit(ctx context.Context, root string) bool {
	cmd, err := hostgit.Command(ctx, root, "ls-files", "-z", "--", statepath.DirName)
	if err != nil {
		return false
	}
	out, err := cmd.Output()
	return err == nil && len(bytes.TrimSpace(out)) > 0
}

// SetStateAside moves the Marshal state folder to a backup name beside it so a
// fresh one can be created, and returns the backup's name.
func SetStateAside(root string) (string, error) {
	for i := 0; i < 100; i++ {
		name := fmt.Sprintf("%s.foreign-backup", statepath.DirName)
		if i > 0 {
			name = fmt.Sprintf("%s-%d", name, i)
		}
		target := filepath.Join(root, name)
		if _, err := os.Lstat(target); err == nil {
			continue
		}
		if err := os.Rename(filepath.Join(root, statepath.DirName), target); err != nil {
			return "", err
		}
		return name, nil
	}
	return "", fmt.Errorf("no free backup name for %s", statepath.DirName)
}

func adoptProjectState(ctx context.Context, layout project.Layout, database *store.Store, identity model.Project, copied bool) error {
	binding, found := projectid.LoadBinding(layout.RuntimeDir)
	if !found {
		return projectid.ErrNotBound
	}
	// Only project-local process state is discarded. The old socket, terminal
	// sessions and provider sessions may still belong to the original checkout.
	// worker-attempts names processes of the old folder, and tmux-panes and
	// tmux-outcomes are what earlier versions kept of them. The project's own
	// conversations stay in its journal.
	reset := []string{
		"pid", "runtime.sock", "auth_tokens.json",
		"runtime/control-centre-instance", "runtime/control-centre-binary",
		"tmux-panes", "tmux-outcomes", "briefing", "proposals", "inject-channel",
		"recovery", "launches", "knowledge/worktrees", workerAttemptsDir,
	}
	if copied {
		reset = append(reset, chatBindingFile)
		// The original still has the output its workers saved. After a move
		// this is the only one, so it stays.
		reset = append(reset, workerOutputDir)
		// The pictures belong to messages that wait in the original.
		reset = append(reset, pictureFolder)
		// The copy keeps the project's id, so it would open the original's
		// conversations as its own and could send their waiting messages again.
		for _, suffix := range []string{"", "-wal", "-shm", "-journal", ".lock"} {
			reset = append(reset, hostlog.FileName+suffix)
		}
	}
	if !copied {
		if err := keepOpenConversation(layout.Root); err != nil {
			return fmt.Errorf("keep the moved project's conversation: %w", err)
		}
	}
	for _, name := range reset {
		if err := os.RemoveAll(statepath.Path(layout.Root, name)); err != nil {
			return fmt.Errorf("reset adopted project's %s: %w", name, err)
		}
	}
	for _, provider := range []string{"claude", "codex", "opencode", "antigravity"} {
		if err := os.RemoveAll(statepath.Path(layout.Root, provider, "live-status.json")); err != nil {
			return fmt.Errorf("reset %s live status: %w", provider, err)
		}
	}
	if err := resetWorkspaceMCP(ctx, layout.Root, binding.RecordedRoot); err != nil {
		return err
	}
	if err := ensureProjectKnowledge(ctx, layout, binding.RecordedRoot); err != nil {
		return err
	}
	if identity.Repository != layout.Root {
		if err := database.RelocateProject(ctx, identity, layout.Root); err != nil {
			return err
		}
	}
	// Publish the new root last, so an interrupted adoption can retry.
	return projectid.Rebind(layout.Root, layout.RuntimeDir, binding, copied)
}

// chatBindingFile names the Marshal's conversation that was open last.
const chatBindingFile = "tmux-chat.json"

// keepOpenConversation leaves a moved project only the name of its open
// conversation. How the provider was started, and its session, belong to the old
// path: the conversation goes on in a new session, which is given the turns of the
// journal. An interrupted move can do this again.
func keepOpenConversation(root string) error {
	path := statepath.Path(root, chatBindingFile)
	if err := statepath.CheckPath(root, path); err != nil {
		return err
	}
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var open struct {
		Conversation string `json:"conversation"`
		Provider     string `json:"provider"`
		Namespace    string `json:"state_namespace"`
	}
	if json.Unmarshal(data, &open) != nil || open.Conversation == "" || open.Namespace != statepath.DirName {
		// Without a conversation in the journal there is nothing to go on with.
		return os.Remove(path)
	}
	if data, err = json.Marshal(open); err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".tmux-chat-")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, err = file.Write(data)
	if err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

func priorLocalDatabase(resource, current string) bool {
	return filepath.IsAbs(resource) && filepath.Clean(resource) == resource &&
		filepath.Base(resource) == "state.db" &&
		filepath.Base(filepath.Dir(resource)) == filepath.Base(filepath.Dir(current))
}

// Reset only Marshal's generated, untracked Antigravity registration. The
// next planner launch writes it with the local binary and project root.
func resetWorkspaceMCP(ctx context.Context, root, previousRoot string) error {
	path := sessionmcp.WorkspaceConfigPath(root)
	dir, err := os.Lstat(filepath.Dir(path))
	if err != nil || !dir.IsDir() {
		return nil
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 64<<10 {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var config struct {
		Servers map[string]struct{ Command string } `json:"mcpServers"`
	}
	if json.Unmarshal(data, &config) != nil {
		return nil
	}
	binary := config.Servers["marshal"].Command
	if binary == "" {
		return nil
	}
	expected, err := sessionmcp.WorkspaceConfig(binary, previousRoot)
	if err != nil || !bytes.Equal(data, expected) {
		return err
	}
	cmd, err := hostgit.Command(ctx, root, "ls-files", "--with-tree=HEAD", "--", ".agents/mcp_config.json")
	if err != nil {
		return err
	}
	tracked, err := cmd.Output()
	if err != nil || len(tracked) != 0 {
		return err
	}
	return os.Remove(path)
}
