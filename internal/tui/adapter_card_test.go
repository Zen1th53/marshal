//go:build linux

package tui

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/tui/board/console"
)

var ansiCodes = regexp.MustCompile("\x1b\\[[0-9;]*m")

// scriptedDesk is a desk that notes what the owner's clicks ask of it.
type scriptedDesk struct {
	cards []app.AdapterCard
	asked []string
	err   error
	needs error
}

func (d *scriptedDesk) Cards() []app.AdapterCard               { return slices.Clone(d.cards) }
func (d *scriptedDesk) CanFetch(context.Context, string) error { return d.needs }
func (d *scriptedDesk) Fetch(provider string) error {
	d.asked = append(d.asked, "fetch "+provider)
	d.cards[0] = app.AdapterCard{Provider: provider, Number: d.cards[0].Number + 1, Kind: app.AdapterWorking, Title: "Setting up Codex…", Line: "Installing @agentclientprotocol/codex-acp 2.17.0."}
	return d.err
}
func (d *scriptedDesk) CloseCard(provider string, number uint64) error {
	if number != d.cards[0].Number {
		return errors.New("another card")
	}
	d.asked = append(d.asked, "close "+provider)
	d.cards = nil
	return nil
}
func (d *scriptedDesk) Remove(_ context.Context, provider string) (string, error) {
	d.asked = append(d.asked, "remove "+provider)
	return "The Codex adapter is removed.", d.err
}

func useDesk(t *testing.T, cards ...app.AdapterCard) *scriptedDesk {
	t.Helper()
	desk, before := &scriptedDesk{cards: cards}, hostAdapterDesk
	hostAdapterDesk = func() adapterDesk { return desk }
	t.Cleanup(func() { hostAdapterDesk = before })
	return desk
}

var (
	askDownload = app.AdapterCard{Provider: "codex", Number: 7, Kind: app.AdapterDownload, Title: "Download the Codex adapter?",
		Line: "Codex is running on Marshal's own connection: the ACP adapter is not downloaded yet.", Detail: "Marshal installs it into its own folder."}
	tryAgain = app.AdapterCard{Provider: "codex", Number: 7, Kind: app.AdapterRetry, Title: "The Codex adapter was not downloaded",
		Line: "Codex is running on Marshal's own connection: the adapter could not be downloaded (no network)."}
	needNode = app.AdapterCard{Provider: "codex", Number: 7, Kind: app.AdapterNeedNode, Title: "The Codex adapter needs Node.js",
		Line: "Codex is running on Marshal's own connection: the ACP adapter needs Node.js 22 or newer, and this machine has none."}
	settingUp = app.AdapterCard{Provider: "codex", Number: 7, Kind: app.AdapterWorking, Title: "Setting up Codex…",
		Line: "Installing @agentclientprotocol/codex-acp 2.17.0.", Detail: "added 41 packages"}
)

// adapterDock is the Console's card dock of a window with the desk's cards.
func adapterDock(t *testing.T) (screen func() string, press func(string)) {
	t.Helper()
	w := emptyBoardWorkspace(t)
	t.Cleanup(func() { v2Cards.Delete(w); w.Close() })
	a := &consoleAttention{w: w}
	draw := func() string {
		a.sync(true, KeyEvent{})
		return ansiCodes.ReplaceAllString(strings.Join(a.dock.Render(console.ThreadView{Cols: 110, Rows: 30}), "\n"), "")
	}
	draw()
	return draw, func(keys string) {
		for _, r := range keys {
			event := KeyEvent{Type: KeyRune, Rune: r}
			if r == '\n' {
				event = KeyEvent{Type: KeyEnter}
			}
			a.handle(event, true, false)
			draw()
		}
	}
}

func TestAdapterCardInTheConsole(t *testing.T) {
	for name, c := range map[string]struct {
		card  app.AdapterCard
		shows []string
		keys  string
		asked string
	}{
		"download": {askDownload, []string{"Download the Codex adapter?", "1 Download the adapter", "2 not now", "its own folder"}, "1", "fetch codex"},
		"not now":  {askDownload, nil, "2", "close codex"},
		"again":    {tryAgain, []string{"(no network)", "1 Try again", "2 close"}, "1", "fetch codex"},
		"no Node":  {needNode, []string{"Node.js 22 or newer", "1 How to get Node.js"}, "2", "close codex"},
		"progress": {settingUp, []string{"Setting up Codex", "@agentclientprotocol/codex-acp 2.17.0", "added 41 packages", "under way"}, "1", ""},
	} {
		t.Run(name, func(t *testing.T) {
			desk := useDesk(t, c.card)
			screen, press := adapterDock(t)
			shown := screen()
			for _, want := range c.shows {
				if !strings.Contains(shown, want) {
					t.Errorf("the card does not show %q:\n%s", want, shown)
				}
			}
			if strings.Contains(shown, "waits on you") == (c.card.Kind == app.AdapterWorking) {
				t.Errorf("who waits for whom:\n%s", shown)
			}
			press(c.keys + "\n")
			if got := strings.Join(desk.asked, ", "); got != c.asked {
				t.Errorf("the click asked %q, want %q", got, c.asked)
			}
		})
	}
}

func TestHowToGetNodeOpensThePage(t *testing.T) {
	useDesk(t, needNode)
	var opened []string
	before := openHelpPage
	t.Cleanup(func() { openHelpPage = before })
	openHelpPage = func(_ context.Context, url string) error { opened = append(opened, url); return nil }
	w, _ := boardWorkspace(t)
	defer w.Close()
	key := adapterDecision(needNode).key
	env := map[string]string{"DISPLAY": ":1"}
	realEnv := v2Getenv
	t.Cleanup(func() { v2Getenv = realEnv })
	v2Getenv = func(name string) string { return env[name] }
	if text, err := w.decideStateCard(key, adapterNode, nodeHelpPage); err != nil || len(opened) != 1 || opened[0] != nodeHelpPage {
		t.Errorf("%q %v, opened %v", text, err, opened)
	}
	// Without a browser the owner gets the address.
	env["MARSHAL_WEB_OPEN"] = "0"
	if text, err := w.decideStateCard(key, adapterNode, nodeHelpPage); err != nil || len(opened) != 1 || !strings.Contains(text, nodeHelpPage) {
		t.Errorf("%q %v, opened %v", text, err, opened)
	}
	if _, err := w.decideStateCard(key, adapterNode, "https://example.test/"); !errors.Is(err, errStateCardGone) {
		t.Errorf("a page that the card does not name: %v", err)
	}
}

// A click from an attached window or from the Web counts once, and only for the
// card that was shown.
func TestAdapterClickCountsForItsCardOnly(t *testing.T) {
	desk := useDesk(t, tryAgain)
	w, _ := boardWorkspace(t)
	defer w.Close()
	press := func(key, choice string) error {
		_, err := w.pressForClient(t.Context(), hostCardPress{Kind: pressStateCard, Key: key, Choice: choice})
		return err
	}
	shown := adapterDecision(tryAgain).key
	older := tryAgain
	older.Number--
	for name, p := range map[string][2]string{
		"an older card":          {adapterDecision(older).key, adapterFetch + "=codex"},
		"another provider":       {shown, adapterFetch + "=claude"},
		"an answer not offered":  {shown, limitLowWait + "="},
		"a page instead of Node": {shown, adapterNode + "=" + nodeHelpPage},
	} {
		if err := press(p[0], p[1]); !errors.Is(err, errCardGone) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if len(desk.asked) != 0 {
		t.Fatalf("asked %v", desk.asked)
	}
	if err := press(shown, adapterFetch+"=codex"); err != nil {
		t.Fatal(err)
	}
	if err := press(shown, adapterFetch+"=codex"); !errors.Is(err, errCardGone) || len(desk.asked) != 1 {
		t.Errorf("the second click: %v, asked %v", err, desk.asked)
	}
}

func TestAdapterCardOnTheWeb(t *testing.T) {
	desk := useDesk(t, askDownload)
	w := emptyBoardWorkspace(t)
	defer w.Close()
	defer v2Cards.Delete(w)
	f := webCard(t, w)
	d := f.Decision
	if d == nil || d.Kind != decisionAdapter || len(d.Choices) != 2 || d.Choices[0].ID != adapterFetch || d.Choices[0].Value != "codex" || d.Choices[0].Label != "Download the adapter" || d.Choices[0].Local {
		t.Fatalf("the page gets %+v", d)
	}
	if res := webDecideNow(t, w, f, adapterFetch, "codex", nil); res.Status != "done" || strings.Join(desk.asked, ",") != "fetch codex" {
		t.Fatalf("%+v, asked %v", res, desk.asked)
	}
	if f = webCard(t, w); f.Decision == nil || len(f.Decision.Choices) != 0 || !strings.Contains(f.Decision.Summary, "@agentclientprotocol/codex-acp 2.17.0") {
		t.Errorf("the page does not show the progress: %+v", f.Decision)
	}
}

// What the owner has just started comes before the cards that can wait as long.
func TestAdapterCardIsNotBehindAnotherCard(t *testing.T) {
	for name, card := range map[string]app.AdapterCard{"set-up": settingUp, "no Node": needNode} {
		useDesk(t, card)
		w, _ := boardWorkspace(t)
		w.v2CardState().state.low = &limitLow{provider: "codex", window: "weekly", resets: time.Now().Add(time.Hour), left: 6}
		found, _ := w.v2Candidates(nil, time.Now(), nil, nil, nil, "")
		first, ok := w.selectV2Decision(found, nil, "", false)
		if len(found) < 2 || !ok || first.kind != decisionAdapter {
			t.Errorf("%s: of %d cards the owner sees %q first", name, len(found), first.kind)
		}
		v2Cards.Delete(w)
		w.Close()
	}
}
