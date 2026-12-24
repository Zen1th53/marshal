package app

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/acpadapter"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
)

const (
	codexPackage = "@agentclientprotocol/codex-acp"
	codexTested  = "2.17.0"
	codexNewer   = "2.18.0"
)

// deskBench is a desk with the real installer. The stand-ins play npm, Node.js,
// Codex and the registry; nothing is downloaded.
type deskBench struct {
	*AdapterDesk
	t    *testing.T
	kit  string
	mu   sync.Mutex
	said []string
	seen []AdapterCard // each state that a card had
}

// standInProgram builds the stand-ins; Go's cache makes the later builds short.
func standInProgram(t *testing.T) string {
	t.Helper()
	program := filepath.Join(t.TempDir(), "acp-standin")
	build := exec.Command("go", "build", "-o", program, "github.com/Zen1th53/marshal/tools/acp-standin")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	return program
}

func newDeskBench(t *testing.T) *deskBench {
	t.Helper()
	program := standInProgram(t) // before the home changes, which has the cache
	hostTestHome(t)
	b := &deskBench{t: t, kit: filepath.Join(t.TempDir(), "kit")}
	if out, err := exec.Command(program, "new", b.kit).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	ctx, stop := context.WithCancel(context.Background())
	registry := exec.CommandContext(ctx, program, "serve", b.kit)
	out, err := registry.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stop(); _ = registry.Wait() })
	address, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	m, err := acpadapter.New("test")
	if err != nil {
		t.Fatal(err)
	}
	m.Dir, m.RegistryURL = filepath.Join(t.TempDir(), "adapters"), strings.TrimSpace(address)
	m.Env = b.path("npm", "node", "claude", "codex")
	b.AdapterDesk = newAdapterDesk(context.Background(), m, func(text string) {
		b.mu.Lock()
		defer b.mu.Unlock()
		b.said = append(b.said, text)
	})
	b.OnChange(func() {
		cards := b.Cards()
		b.mu.Lock()
		defer b.mu.Unlock()
		b.seen = append(b.seen, cards...)
	})
	t.Cleanup(func() { b.cancel(); b.work.Wait() })
	return b
}

// path is an environment in which only these programs of the kit are found.
func (b *deskBench) path(programs ...string) []string {
	b.t.Helper()
	dir := b.t.TempDir()
	for _, name := range programs {
		if err := os.Symlink(filepath.Join(b.kit, "bin", name), filepath.Join(dir, name)); err != nil {
			b.t.Fatal(err)
		}
	}
	return []string{"PATH=" + dir, "HOME=" + os.Getenv("HOME")}
}

// world changes what the stand-ins do from now on.
func (b *deskBench) world(change func(k map[string]any)) {
	b.t.Helper()
	file := filepath.Join(b.kit, "kit.json")
	raw, err := os.ReadFile(file)
	if err != nil {
		b.t.Fatal(err)
	}
	k := map[string]any{}
	if err := json.Unmarshal(raw, &k); err != nil {
		b.t.Fatal(err)
	}
	change(k)
	if raw, err = json.Marshal(k); err != nil {
		b.t.Fatal(err)
	}
	if err := os.WriteFile(file, raw, 0o600); err != nil {
		b.t.Fatal(err)
	}
}

func (b *deskBench) newVersion() {
	b.world(func(k map[string]any) {
		k["adapters"].(map[string]any)["codex"] = map[string]any{"registry": codexNewer, "versions": map[string]string{codexTested: "plain", codexNewer: "plain"}}
	})
}

// calls counts the lines of the stand-ins' journal with this text.
func (b *deskBench) calls(text string) int {
	raw, _ := os.ReadFile(filepath.Join(b.kit, "journal.jsonl"))
	return strings.Count(string(raw), text)
}

func (b *deskBench) start(wish ACPAdapterWish) (*ACPAdapter, string) {
	b.t.Helper()
	wish.CLI = filepath.Join(b.kit, "bin", "codex")
	a, err := b.Adapter(b.t.Context(), "codex", wish)
	if err != nil {
		return nil, err.Error()
	}
	b.t.Cleanup(a.Close)
	return a, ""
}

func (b *deskBench) card() AdapterCard {
	b.t.Helper()
	cards := b.Cards()
	if len(cards) != 1 {
		b.t.Fatalf("%d cards are open: %+v", len(cards), cards)
	}
	return cards[0]
}

func (b *deskBench) noCard() {
	b.t.Helper()
	if cards := b.Cards(); len(cards) != 0 {
		b.t.Fatalf("a card is left: %+v", cards)
	}
}

// clicks fetches the adapter and returns what the owner reads at the end.
func (b *deskBench) clicks() string {
	b.t.Helper()
	b.mu.Lock()
	n := len(b.said)
	b.mu.Unlock()
	if err := b.Fetch("codex"); err != nil {
		b.t.Fatal(err)
	}
	b.work.Wait()
	b.mu.Lock()
	defer b.mu.Unlock()
	return strings.Join(b.said[n:], "\n")
}

func (b *deskBench) choose(key, value string) {
	b.t.Helper()
	path, err := settingscatalog.PreferencesPath()
	if err != nil {
		b.t.Fatal(err)
	}
	p, err := settingscatalog.ReadPreferences(path)
	if err == nil {
		_, err = settingscatalog.ApplyPreference(path, key, value, "owner", p.Revision)
	}
	if err != nil {
		b.t.Fatal(err)
	}
}

func (b *deskBench) codex() AdapterStatus {
	b.t.Helper()
	s, err := b.adapters.Status(acpadapter.Codex, adapterPolicy("codex"))
	if err != nil {
		b.t.Fatal(err)
	}
	return AdapterStatus{Installed: s.Installed, Previous: s.Previous, Next: s.Available}
}

// confirmed is the version that a conversation has opened with.
func (b *deskBench) confirmed() string {
	b.t.Helper()
	files, _ := filepath.Glob(filepath.Join(b.adapters.Dir, "codex*", "*.json"))
	for _, file := range files {
		var state struct{ Current string }
		if raw, err := os.ReadFile(file); err == nil && json.Unmarshal(raw, &state) == nil && state.Current != "" {
			return state.Current
		}
	}
	return ""
}

// The first conversation installs the adapter, and a card says so meanwhile.
func TestFirstConversationSetsUpItsAdapter(t *testing.T) {
	b := newDeskBench(t)
	var titles []string
	a, line := b.start(ACPAdapterWish{Progress: func(title string) { titles = append(titles, title) }})
	if a == nil || a.Version != codexTested {
		t.Fatalf("no adapter: %s", line)
	}
	b.noCard()
	if i := slices.IndexFunc(b.seen, func(c AdapterCard) bool {
		return c.Kind == AdapterWorking && strings.Contains(c.Title, "Setting up Codex") && strings.Contains(c.Line+c.Detail, codexPackage+" "+codexTested)
	}); i < 0 {
		t.Errorf("no card named what is installed: %+v", b.seen)
	}
	if len(titles) == 0 {
		t.Error("the conversation says nothing while it waits")
	}
	if got := b.confirmed(); got != "" {
		t.Errorf("%q is in use before a conversation opened with it", got)
	}
	a.Opened()
	if got := b.confirmed(); got != codexTested {
		t.Errorf("%q is in use after a conversation opened", got)
	}
	before := b.calls(`"install"`)
	if again, line := b.start(ACPAdapterWish{}); again == nil || b.calls(`"install"`) != before {
		t.Errorf("the second conversation installed it again %s", line)
	}
}

// Without the owner's word the first download does not begin; one click does it.
func TestDownloadWaitsForTheClick(t *testing.T) {
	b := newDeskBench(t)
	a, line := b.start(ACPAdapterWish{NoDownload: true})
	if a != nil || !strings.Contains(line, "not downloaded yet") || b.calls(`"install"`) != 0 {
		t.Fatalf("adapter %v, %q, %d installs", a, line, b.calls(`"install"`))
	}
	card := b.card()
	if card.Kind != AdapterDownload || !strings.Contains(card.Detail, codexPackage+" "+codexTested) || !strings.Contains(card.Detail, "without sudo") {
		t.Errorf("the card does not say what is downloaded: %+v", card)
	}
	// Another conversation does not make another question of it.
	if b.start(ACPAdapterWish{NoDownload: true}); b.card() != card {
		t.Error("the card changed below the owner's finger")
	}
	if said := b.clicks(); !strings.Contains(said, codexTested+" is installed") || !strings.Contains(said, "next Codex conversation") {
		t.Errorf("the owner reads %q", said)
	}
	b.noCard()
	installs := b.calls(`"install"`)
	if a, line = b.start(ACPAdapterWish{NoDownload: true}); a == nil || b.calls(`"install"`) != installs {
		t.Errorf("the next conversation does not use it: %s", line)
	}
}

func TestDownloadThatFailedCanBeTriedAgain(t *testing.T) {
	for name, fail := range map[string]func(k map[string]any){
		"no network": func(k map[string]any) { k["network"] = "down" },
		"npm fails":  func(k map[string]any) { k["npm"] = map[string]any{"mode": "fail"} },
	} {
		t.Run(name, func(t *testing.T) {
			b := newDeskBench(t)
			b.world(fail)
			a, line := b.start(ACPAdapterWish{})
			if a != nil || !strings.Contains(line, "the adapter could not be downloaded") {
				t.Fatalf("adapter %v, %q", a, line)
			}
			card := b.card()
			if card.Kind != AdapterRetry || card.Line != line {
				t.Errorf("the card is %+v, the conversation says %q", card, line)
			}
			if said := b.clicks(); !strings.Contains(said, "could not be downloaded") || b.card().Kind != AdapterRetry {
				t.Errorf("a second failure says %q", said)
			}
			b.world(func(k map[string]any) { k["network"], k["npm"] = "up", map[string]any{} })
			if said := b.clicks(); !strings.Contains(said, "is installed") {
				t.Errorf("the owner reads %q", said)
			}
			b.noCard()
		})
	}
}

// The provider cannot start with the owner's own setup: the card and the
// conversation name what is wrong, and the click after the repair is enough.
func TestAdapterCardForTheOwnersOwnFault(t *testing.T) {
	b := newDeskBench(t)
	raw, err := os.ReadFile(filepath.Join(b.kit, "kit.json"))
	if err != nil {
		t.Fatal(err)
	}
	broken := `{"about":"the folder of Codex is missing","on":{"initialize":{"error":{"code":-32603,"message":"Codex process has exited with code 1: Error: CODEX_HOME points to \"/home/me/work\", but that path does not exist"}}}}`
	if err := os.WriteFile(filepath.Join(b.kit, "broken.json"), []byte(broken), 0o600); err != nil {
		t.Fatal(err)
	}
	b.world(func(k map[string]any) {
		versions := k["adapters"].(map[string]any)["codex"].(map[string]any)["versions"].(map[string]any)
		for version := range versions {
			versions[version] = "broken.json"
		}
	})
	a, line := b.start(ACPAdapterWish{})
	if a != nil || !strings.Contains(line, "the folder /home/me/work, which CODEX_HOME names, does not exist") {
		t.Fatalf("adapter %v, %q", a, line)
	}
	if card := b.card(); card.Kind != AdapterRetry || card.Title != "The Codex adapter could not start" || card.Line != line {
		t.Errorf("the card is %+v", card)
	}
	if err := os.WriteFile(filepath.Join(b.kit, "kit.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	b.clicks()
	b.noCard()
	if a, line := b.start(ACPAdapterWish{}); a == nil {
		t.Error(line)
	}
}

func TestMachineWithoutNode(t *testing.T) {
	for name, c := range map[string]struct {
		node string
		want string
	}{"none": {want: "this machine has none"}, "too old": {node: "v20.11.0", want: "this machine has Node.js 20.11"}} {
		t.Run(name, func(t *testing.T) {
			b := newDeskBench(t)
			if c.node == "" {
				b.adapters.Env = b.path("npm", "codex")
			} else {
				b.world(func(k map[string]any) { k["node"] = c.node })
			}
			a, line := b.start(ACPAdapterWish{})
			if a != nil || !strings.Contains(line, "Node.js 22 or newer") || !strings.Contains(line, c.want) {
				t.Fatalf("adapter %v, %q", a, line)
			}
			card := b.card()
			if card.Kind != AdapterNeedNode || card.Line != line {
				t.Errorf("the card is %+v", card)
			}
			if err := b.CloseCard("codex", card.Number+1); err == nil {
				t.Error("another card was closed than the one shown")
			}
			if err := b.CloseCard("codex", card.Number); err != nil {
				t.Fatal(err)
			}
			b.start(ACPAdapterWish{})
			if directConnections {
				b.noCard() // the owner has read it
			} else if again := b.card(); again.Kind != AdapterNeedNode {
				t.Errorf("nothing says why Codex does not start: %+v", again)
			}
		})
	}
}

// A Codex that is too old: where nothing else reaches it, the card stays until it
// was updated and tried again.
func TestProgramTooOld(t *testing.T) {
	b := newDeskBench(t)
	b.world(func(k map[string]any) { k["vendors"].(map[string]any)["codex"] = map[string]any{"version": "0.99.0"} })
	if a, line := b.start(ACPAdapterWish{}); a != nil || !strings.Contains(line, "0.99.0") {
		t.Errorf("adapter %v, %q", a, line)
	}
	if directConnections {
		b.noCard()
		return
	}
	if card := b.card(); card.Kind != AdapterRetry || !strings.Contains(card.Line, "0.99.0") {
		t.Errorf("the card is %+v", card)
	}
	b.world(func(k map[string]any) { k["vendors"].(map[string]any)["codex"] = map[string]any{"version": "0.170.0"} })
	b.clicks()
	b.noCard()
}

func TestUpdateNow(t *testing.T) {
	b := newDeskBench(t)
	first, line := b.start(ACPAdapterWish{})
	if first == nil {
		t.Fatal(line)
	}
	first.Opened()
	if said := b.clicks(); !strings.Contains(said, codexTested+" is up to date") {
		t.Errorf("the owner reads %q", said)
	}
	b.newVersion()
	if said := b.clicks(); !strings.Contains(said, codexNewer+" is installed") {
		t.Errorf("the owner reads %q", said)
	}
	b.noCard()
	next, line := b.start(ACPAdapterWish{})
	if next == nil || next.Version != codexNewer {
		t.Fatalf("the next conversation uses %+v %s", next, line)
	}
	next.Opened()
	if s := b.codex(); s.Installed != codexNewer || s.Previous != codexTested {
		t.Errorf("in use: %+v", s)
	}
}

// The registry is read in the background, and only when the owner follows it.
func TestWhoLooksForNewerAdapters(t *testing.T) {
	for name, c := range map[string]struct {
		updates, env string
		asks         bool
	}{"by default": {asks: true}, "tested version": {updates: settingscatalog.AdapterUpdatesTested}, "no checks at all": {env: "1"}} {
		t.Run(name, func(t *testing.T) {
			b := newDeskBench(t)
			t.Setenv("MARSHAL_NO_UPDATE_CHECK", c.env)
			if c.updates != "" {
				b.choose(settingscatalog.CodexAdapterUpdatesKey, c.updates)
			}
			b.lookForNewer("codex")
			b.work.Wait()
			if got := b.calls(`"registry"`) > 0; got != c.asks {
				t.Errorf("the registry was asked: %v", got)
			}
		})
	}
}

func TestRemoveAdapter(t *testing.T) {
	b := newDeskBench(t)
	a, line := b.start(ACPAdapterWish{})
	if a == nil {
		t.Fatal(line)
	}
	a.Opened()
	a.Close()
	said, err := b.Remove(t.Context(), "codex")
	if err != nil || !strings.Contains(said, "sets it up again") {
		t.Errorf("%q %v", said, err)
	}
	if got := b.codex().Installed; got != "" {
		t.Errorf("%s is still there", got)
	}
	if directConnections {
		b.choose(settingscatalog.CodexAdapterKey, "off")
		if said, err = b.Remove(t.Context(), "codex"); err != nil || strings.Contains(said, "sets it up again") {
			t.Errorf("%q %v", said, err)
		}
	}
	if _, err = b.Remove(t.Context(), "agy"); err == nil {
		t.Error("another provider has no adapter to remove")
	}
}

// Settings shows the same choice that the conversations follow.
func TestAdaptersUntilTheOwnerChooses(t *testing.T) {
	b := newDeskBench(t)
	before, had := hostBridges["claude"]
	t.Cleanup(func() {
		if delete(hostBridges, "claude"); had {
			hostBridges["claude"] = before
		}
	})
	stop := b.open()
	defer stop()
	source := *acpAdapters.Load()
	if !source.Wanted("claude") || !source.Wanted("codex") || Adapters() != b.AdapterDesk {
		t.Error("the switches are not in place")
	}
	if !directConnections {
		return // there is no choice
	}
	b.choose(settingscatalog.CodexAdapterKey, "off")
	if !source.Wanted("claude") || source.Wanted("codex") {
		t.Error("a saved choice does not count at once")
	}
}

// The adapter takes part in a conversation from its start to the version in use.
func TestConversationTakesTheAdapterIntoUse(t *testing.T) {
	b := newDeskBench(t)
	before, had := hostBridges["claude"]
	t.Cleanup(func() {
		if delete(hostBridges, "claude"); had {
			hostBridges["claude"] = before
		}
	})
	stop := b.open()
	defer stop()
	host := serveTestHost(t, diffTestRepo(t))
	if hostEdition() == hostEditionGoverned {
		b.clicks() // the first download needs the owner's word there
		// Codex's own configuration has to name its rules there.
		home := filepath.Join(t.TempDir(), "codex")
		t.Setenv("CODEX_HOME", home)
		if err := os.Mkdir(home, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte("approval_policy = \"on-request\"\nsandbox_mode = \"workspace-write\"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	session, err := host.Sessions().Launch(t.Context(), HostLaunch{ID: "own", Role: HostRoleSession, Provider: "codex", Binary: filepath.Join(b.kit, "bin", "codex")})
	if err != nil {
		t.Fatal(err)
	}
	chat := &hostChat{HostSession: session, t: t, host: host}
	if got := chat.State().Conversation.Connection; got != "ACP "+codexTested {
		t.Errorf("the connection is %q: %s", got, chat.transcriptText())
	}
	if got := chat.facts().Connection; got != "ACP "+codexTested {
		t.Errorf("the screens are told %q", got)
	}
	for end := time.Now().Add(20 * time.Second); b.confirmed() != codexTested; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("the version is not in use: %q", b.confirmed())
		}
	}
	b.noCard()
}

// A settings file of the owner that is broken costs them no adapter: the line
// names the file, and the next conversation tries the same version again.
func TestOwnersOwnFaultKeepsTheAdapter(t *testing.T) {
	b := newDeskBench(t)
	refused := errors.New("refused: Codex: session/new: Error loading /home/x/.codex/config.toml:3:1: unknown key (-32603)")
	for range 2 {
		a, line := b.start(ACPAdapterWish{})
		if a == nil {
			t.Fatal(line)
		}
		if again := a.Failed(refused); again != "" {
			t.Errorf("another version was offered: %q", again)
		}
		if got := a.Explain(refused); !strings.Contains(got, "/home/x/.codex/config.toml") || strings.Contains(got, "own connection") != directConnections {
			t.Errorf("the owner reads %q", got)
		}
		a.Close()
	}
}
