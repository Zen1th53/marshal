package tui

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/browser"
)

// The card about an ACP adapter: what is being installed, or the one click that
// helps when there is none. The desk of the host keeps it, see app.AdapterDesk.
const (
	decisionAdapter = "adapter"

	adapterFetch = "adapter.fetch" // download it, or try again
	adapterNode  = "adapter.node"  // how to get Node.js; its value is the page
	adapterClose = "adapter.close"

	nodeHelpPage = "https://marshal.blackhat.uz/docs/installation/#nodejs-for-the-acp-adapters"
)

// adapterDesk is the part of app.AdapterDesk that the screens use.
type adapterDesk interface {
	Cards() []app.AdapterCard
	CanFetch(ctx context.Context, provider string) error
	Fetch(provider string) error
	CloseCard(provider string, number uint64) error
	Remove(ctx context.Context, provider string) (string, error)
}

var (
	// hostAdapterDesk is nil in a process that is not the host.
	hostAdapterDesk = func() adapterDesk {
		if desk := app.Adapters(); desk != nil {
			return desk
		}
		return nil
	}
	openHelpPage = browser.Open
)

func adapterDecision(a app.AdapterCard) v2Decision {
	d := v2Decision{kind: decisionAdapter, key: fmt.Sprintf("%s:%s:%d", decisionAdapter, a.Provider, a.Number),
		card: vm.Decision{Kind: decisionAdapter, Title: a.Title, Summary: a.Line, ChangedNote: a.Detail}}
	switch a.Kind {
	case app.AdapterDownload:
		d.setActions(ownerAction{"1", "Download the adapter", adapterFetch + "=" + a.Provider}, ownerAction{"2", "not now", adapterClose + "=" + a.Provider})
	case app.AdapterRetry:
		d.setActions(ownerAction{"1", "Try again", adapterFetch + "=" + a.Provider}, ownerAction{"2", "close", adapterClose + "=" + a.Provider})
	case app.AdapterNeedNode:
		d.setActions(ownerAction{"1", "How to get Node.js", adapterNode + "=" + nodeHelpPage}, ownerAction{"2", "close", adapterClose + "=" + a.Provider})
	}
	return d
}

func adapterDecisions() (out []v2Decision) {
	if desk := hostAdapterDesk(); desk != nil {
		for _, a := range desk.Cards() {
			out = append(out, adapterDecision(a))
		}
	}
	return out
}

// answerAdapterCard is the owner's click on the open card with this key.
func answerAdapterCard(key, choice, provider string) error {
	desk := hostAdapterDesk()
	if desk == nil {
		return errStateCardGone
	}
	if choice == adapterFetch {
		return desk.Fetch(provider)
	}
	number, err := strconv.ParseUint(key[strings.LastIndexByte(key, ':')+1:], 10, 64)
	if err != nil || desk.CloseCard(provider, number) != nil {
		return errStateCardGone
	}
	return nil
}

// openNodeHelp opens the page from the window that the owner uses; the host has
// no screen. Without a browser there it says the address.
func (w *Workspace) openNodeHelp(ctx context.Context) string {
	err := errors.New("no browser here")
	if w.hostWriter == nil && !headlessDisplay() && !browserKeptClosed() && v2Getenv("SSH_CONNECTION") == "" {
		err = openHelpPage(ctx, nodeHelpPage)
	}
	if err != nil {
		return "How to get Node.js: " + nodeHelpPage
	}
	return "The page about Node.js is open in your browser."
}
