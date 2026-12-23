package app

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	providerspec "github.com/Zen1th53/marshal/internal/adapter/provider"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/evidence"
	"github.com/Zen1th53/marshal/internal/memory/importer"
	"github.com/Zen1th53/marshal/internal/memory/security"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/workerlaunch"
)

type NativeConversation struct {
	ID, SourceID, Provider, Project, Source string
	UpdatedAt                               time.Time
	ProviderListed                          bool
	// Title is the provider's title, or the start of the first message, or empty.
	Title string
}

// UnreadHistory is a provider that has a history here which was not read.
type UnreadHistory struct {
	Provider string
	NoGrant  bool // the owner has not allowed it; otherwise it could not be read
	Folder   string
}

type SessionInventory struct {
	Native         []NativeConversation
	Governed       []model.WorkerRun
	Warnings       []string
	Unread         []UnreadHistory
	GovernedModels map[string]string
}

func sessionProject(root string) string {
	root = canonicalSessionRoot(root)
	sum := sha256.Sum256([]byte(root))
	return hex.EncodeToString(sum[:])
}
func canonicalSessionRoot(root string) string {
	if p, err := filepath.Abs(root); err == nil {
		root = p
	}
	if p, err := filepath.EvalSymlinks(root); err == nil {
		root = p
	}
	return filepath.Clean(root)
}
func NativeConversationID(provider, root, sourceID string) string {
	return "native:" + provider + ":" + sessionProject(root) + ":" + url.PathEscape(sourceID)
}
func sessionProvider(provider string) string {
	provider = strings.ToLower(provider)
	switch {
	case provider == "agy":
		return "antigravity"
	case strings.HasPrefix(provider, "claude"):
		return "claude"
	case strings.HasPrefix(provider, "codex"):
		return "codex"
	}
	return provider
}

// Sessions derives the two inventories from canonical imports and provider
// history. Capture cursor indexes are deliberately not ownership evidence.
func (r *Runtime) Sessions(ctx context.Context, provider string) (SessionInventory, error) {
	inv, err := r.nativeSessions(ctx, provider)
	if err != nil {
		return inv, err
	}
	firewall := security.NewFirewall(security.FirewallConfig{})
	inv.Governed, err = r.store.SessionInventoryRuns(ctx, r.ProjectID(), sessionProvider(provider))
	if err != nil {
		return inv, err
	}
	inv.GovernedModels = make(map[string]string, len(inv.Governed))
	for _, run := range inv.Governed {
		name := "UNKNOWN"
		if node, evidenceErr := r.Evidence(ctx, evidence.NodeID("EVIDENCE-RUN-"+run.ID+"-COMMAND")); evidenceErr == nil {
			if effective := strings.TrimSpace(node.Metadata["effective_model"]); effective != "" {
				name = effective
			} else if requested := strings.TrimSpace(node.Metadata["requested_model"]); requested != "" {
				name = requested
			}
		}
		if firewall.ScanText(name) != nil || strings.ContainsFunc(name, unicode.IsControl) {
			name = "UNKNOWN"
		}
		inv.GovernedModels[run.ID] = name
	}
	sort.Slice(inv.Governed, func(i, j int) bool { return inv.Governed[i].StartedAt.After(inv.Governed[j].StartedAt) })
	return inv, nil
}

// nativeSessions is the part of the inventory that the providers keep.
func (r *Runtime) nativeSessions(ctx context.Context, provider string) (SessionInventory, error) {
	var inv SessionInventory
	if r == nil || r.store == nil {
		return inv, errors.New("session inventory runtime unavailable")
	}
	provider = sessionProvider(provider)
	imported, err := r.store.ImportedConversations(ctx, r.ProjectID())
	if err != nil {
		return inv, err
	}
	entries := map[string]NativeConversation{}
	firewall := security.NewFirewall(security.FirewallConfig{})
	add := func(p, id, source string, stamp time.Time, listed bool) {
		if len(id) > 4096 || strings.HasPrefix(id, "-") || len(p) > 256 || strings.ContainsFunc(id, unicode.IsControl) || strings.ContainsFunc(p, unicode.IsControl) || firewall.ScanText(id) != nil || firewall.ScanText(p) != nil {
			inv.Warnings = append(inv.Warnings, "native identity omitted: unsafe metadata")
			return
		}
		p = sessionProvider(p)
		if id == "" || (provider != "" && provider != p) {
			return
		}
		key := NativeConversationID(p, r.ProjectRoot(), id)
		old, ok := entries[key]
		if ok {
			if stamp.After(old.UpdatedAt) {
				old.UpdatedAt = stamp
			}
			old.ProviderListed = old.ProviderListed || listed
			if !strings.Contains(old.Source, source) {
				old.Source += ", " + source
			}
			entries[key] = old
			return
		}
		entries[key] = NativeConversation{ID: key, SourceID: id, Provider: p, Project: sessionProject(r.ProjectRoot()), Source: source, UpdatedAt: stamp, ProviderListed: listed}
	}
	titled := func(p, id, title string) {
		key := NativeConversationID(sessionProvider(p), r.ProjectRoot(), id)
		if entry, ok := entries[key]; ok && title != "" {
			entry.Title = title
			entries[key] = entry
		}
	}
	for _, tr := range imported {
		add(tr.Provider, tr.SourceID, "transcript imported", tr.UpdatedAt, false)
	}
	for _, p := range []string{"codex", "claude", "opencode", "antigravity"} {
		if provider != "" && p != provider {
			continue
		}
		folder := nativeInventoryFolder(p, r.ProjectRoot())
		if folder == "" || !r.HasReadGrant(folder) {
			inv.Warnings = append(inv.Warnings, p+" native history needs an operator read grant")
			if _, err := os.Stat(folder); folder != "" && err == nil {
				inv.Unread = append(inv.Unread, UnreadHistory{Provider: p, NoGrant: true, Folder: folder})
			}
			continue
		}
		if err := readNativeHistory(ctx, p, r.ProjectRoot(), add, titled, r.HasReadGrant); err != nil {
			inv.Warnings = append(inv.Warnings, p+" native history unavailable")
			inv.Unread = append(inv.Unread, UnreadHistory{Provider: p})
		}
	}
	for _, entry := range entries {
		inv.Native = append(inv.Native, entry)
	}
	sort.Slice(inv.Native, func(i, j int) bool {
		if inv.Native[i].UpdatedAt.Equal(inv.Native[j].UpdatedAt) {
			return inv.Native[i].ID < inv.Native[j].ID
		}
		return inv.Native[i].UpdatedAt.After(inv.Native[j].UpdatedAt)
	})
	return inv, nil
}

func (r *Runtime) ResolveNativeConversation(ctx context.Context, provider, target string) (NativeConversation, error) {
	if r == nil || r.store == nil {
		return NativeConversation{}, errors.New("session inventory runtime unavailable")
	}
	provider = sessionProvider(provider)
	if strings.HasPrefix(target, "native:") {
		parts := strings.SplitN(target, ":", 4)
		if len(parts) != 4 {
			return NativeConversation{}, errors.New("malformed native conversation ID")
		}
		if parts[1] != provider {
			return NativeConversation{}, errors.New("native conversation belongs to another provider")
		}
		if parts[2] != sessionProject(r.ProjectRoot()) {
			return NativeConversation{}, errors.New("native conversation belongs to another project")
		}
	} else if target != "" && target != "--last" {
		governed, err := r.store.IsGovernedSessionID(ctx, target)
		if err != nil {
			return NativeConversation{}, err
		}
		if governed {
			return NativeConversation{}, errors.New("governed run/task/session ID cannot resume or fork a native conversation")
		}
	}
	inv, err := r.Sessions(ctx, provider)
	if err != nil {
		return NativeConversation{}, err
	}
	latest := target == "" || target == "--last"
	for _, c := range inv.Native {
		if latest {
			if c.Provider == provider {
				return c, nil
			}
			continue
		}
		if target == c.ID || target == c.SourceID {
			if c.Provider != provider {
				return NativeConversation{}, errors.New("native conversation belongs to another provider")
			}
			return c, nil
		}
	}
	if !latest {
		imported, err := r.store.ImportedConversations(ctx, r.ProjectID())
		if err != nil {
			return NativeConversation{}, err
		}
		for _, c := range imported {
			if c.SourceID == target && sessionProvider(c.Provider) != provider {
				return NativeConversation{}, errors.New("native conversation belongs to another provider")
			}
		}
	}
	if latest {
		return NativeConversation{}, fmt.Errorf("no native %s conversation recorded for this project", provider)
	}
	return NativeConversation{}, errors.New("unknown native conversation ID for this provider and project; use /sessions")
}

type nativeHistoryEntry struct {
	Type      string `json:"type"`
	ID        string `json:"id"`
	SessionID string `json:"sessionId"`
	CWD       string `json:"cwd"`
	Payload   struct {
		ID  string `json:"id"`
		CWD string `json:"cwd"`
	} `json:"payload"`
}

func readNativeHistory(ctx context.Context, provider, root string, add func(string, string, string, time.Time, bool), titled func(provider, id, title string), authorized func(string) bool) error {
	if provider == "opencode" {
		dbPath := os.Getenv("MARSHAL_OPENCODE_DB")
		if dbPath == "" {
			dbPath = filepath.Join(nativeInventoryFolder(provider, root), "opencode.db")
		}
		if _, err := os.Lstat(dbPath); !errors.Is(err, os.ErrNotExist) && !authorized(dbPath) {
			return fmt.Errorf("native database needs an operator read grant")
		}
		indexErr := readOpenCodeInventory(ctx, root, add)
		// Only this provider has a qualified public JSON listing here. Do not
		// infer resumability from imported transcripts or private database rows.
		binary, err := project.FindBinary("opencode")
		if err != nil {
			return indexErr
		}
		childCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		cmd := exec.CommandContext(childCtx, binary, "session", "list", "--format", "json", "--max-count", "100")
		cmd.Dir = root
		data, err := workerlaunch.ProbeOutput(cmd)
		if err != nil {
			return errors.Join(indexErr, err)
		}
		var sessions []struct {
			ID, Directory, Title string
			Updated              int64
		}
		if err := json.Unmarshal(data, &sessions); err != nil {
			return err
		}
		for _, s := range sessions {
			if canonicalSessionRoot(s.Directory) == canonicalSessionRoot(root) {
				add(provider, s.ID, "provider listing", time.UnixMilli(s.Updated), true)
				titled(provider, s.ID, chattransport.OneLine(s.Title, sessionTitleRunes))
			}
		}
		return indexErr
	}
	if provider == "antigravity" {
		summaries := filepath.Join(nativeInventoryFolder(provider, root), "conversation_summaries.db")
		if _, err := os.Lstat(summaries); !errors.Is(err, os.ErrNotExist) && !authorized(summaries) {
			return fmt.Errorf("native summaries need an operator read grant")
		}
		return readAntigravityInventory(ctx, root, add)
	}
	spec, ok := providerspec.Lookup(provider)
	if !ok {
		return fmt.Errorf("provider %q is not registered", provider)
	}
	historyRoot, err := spec.HistoryDir(nil, root)
	if err != nil {
		return err
	}
	if provider == "claude" {
		historyRoot = nativeInventoryFolder(provider, root)
	}
	return filepath.WalkDir(historyRoot, func(path string, entry fs.DirEntry, err error) error {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if !authorized(path) {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if entry.IsDir() || !strings.HasSuffix(path, ".jsonl") {
			return nil
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		scan := bufio.NewScanner(f)
		scan.Buffer(make([]byte, 4096), 1<<20)
		found := ""
		for n := 0; n < 128 && scan.Scan(); n++ {
			if found != "" {
				if title := firstNativeMessage(provider, scan.Bytes()); title != "" {
					titled(provider, found, title)
					return nil
				}
				continue
			}
			var meta nativeHistoryEntry
			if json.Unmarshal(scan.Bytes(), &meta) != nil {
				continue
			}
			id, cwd := meta.Payload.ID, meta.Payload.CWD
			if provider == "codex" && meta.Type != "session_meta" {
				continue
			}
			if provider == "claude" {
				id, cwd = meta.SessionID, meta.CWD
			}
			if id == "" || cwd == "" {
				continue
			}
			if canonicalSessionRoot(cwd) != canonicalSessionRoot(root) {
				return nil
			}
			info, err := entry.Info()
			if err != nil {
				return err
			}
			add(provider, id, "provider history index", info.ModTime(), false)
			title := firstNativeMessage(provider, scan.Bytes())
			if provider == "claude" {
				if own := claudeOwnTitle(f, info.Size()); own != "" {
					title = own
				}
			}
			if title != "" {
				titled(provider, id, title)
				return nil
			}
			found = id
		}
		if found != "" {
			return nil // it has no title, which is no error
		}
		return scan.Err()
	})
}

// sessionTitleRunes is the longest title of a conversation in a list.
const sessionTitleRunes = 120

// firstNativeMessage returns the start of what the owner wrote in a line of a
// provider's history, or nothing when the line is something else.
func firstNativeMessage(provider string, line []byte) string {
	var entry struct {
		Type        string `json:"type"`
		IsSidechain bool   `json:"isSidechain"`
		IsMeta      bool   `json:"isMeta"`
		Message     struct {
			Content json.RawMessage `json:"content"`
		} `json:"message"`
		Payload struct {
			Type    string          `json:"type"`
			Message json.RawMessage `json:"message"`
		} `json:"payload"`
	}
	if json.Unmarshal(line, &entry) != nil {
		return ""
	}
	var text string
	switch {
	case provider == "codex" && entry.Type == "event_msg" && entry.Payload.Type == "user_message":
		_ = json.Unmarshal(entry.Payload.Message, &text)
	case provider == "claude" && entry.Type == "user" && !entry.IsSidechain && !entry.IsMeta:
		if json.Unmarshal(entry.Message.Content, &text) != nil {
			var parts []struct{ Type, Text string }
			_ = json.Unmarshal(entry.Message.Content, &parts)
			for _, part := range parts {
				if part.Type == "text" && text == "" {
					text = part.Text
				}
			}
		}
	}
	return titleOfMessage(text)
}

// titleOfMessage is one line of a message that a person wrote. A provider's own
// wrappers and Marshal's notices are no title.
func titleOfMessage(text string) string {
	text = strings.TrimSpace(importer.WithoutEarlier(text))
	for _, own := range []string{"<", "[Marshal]", "Decision request (", "Reminder: decision request "} {
		if strings.HasPrefix(text, own) {
			return ""
		}
	}
	return chattransport.OneLine(text, sessionTitleRunes)
}

// claudeOwnTitle reads the title from the end of a history file, where Claude
// Code repeats it. The owner's own title wins over a generated one.
func claudeOwnTitle(f *os.File, size int64) string {
	tail := make([]byte, min(size, 64<<10))
	if n, err := f.ReadAt(tail, size-int64(len(tail))); err != nil && n < len(tail) {
		return ""
	}
	title := ""
	for _, line := range strings.Split(string(tail), "\n") {
		var entry struct{ Type, AITitle, CustomTitle string }
		if !strings.Contains(line, `-title"`) || json.Unmarshal([]byte(line), &entry) != nil {
			continue
		}
		switch {
		case entry.Type == "custom-title" && entry.CustomTitle != "":
			return chattransport.OneLine(entry.CustomTitle, sessionTitleRunes)
		case entry.Type == "ai-title" && entry.AITitle != "":
			title = entry.AITitle
		}
	}
	return chattransport.OneLine(title, sessionTitleRunes)
}
