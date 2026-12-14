package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/api"
	"github.com/Zen1th53/marshal/internal/centreproc"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/workerenv"
)

type homeOffer int

const (
	homeHandshakeUnavailable homeOffer = iota
	homeOfferMatched
	homeOfferPending
)

const legacyHomeNotice = "The running control centre could not report its provider homes. It may be using different homes from this launch."

const legacyHostHomeChoice = legacyHomeNotice + " Keep it running with its existing homes, or stop it from its owning terminal and start Marshal again with the requested homes."

// The project session has already been identified by the supervisor. Older
// centres cannot render the new card, so ask before using the upgrade restart.
func (c *command) confirmRestartForUnknownHomes() bool {
	if !c.isInteractiveTerminal() {
		fmt.Fprintln(c.stderr, legacyHostHomeChoice)
		return false
	}
	fmt.Fprint(c.stderr, legacyHomeNotice+"\nRestart the control centre with this launch's provider homes? Anything it is running stops. [y/N] ")
	line, _ := bufio.NewReader(c.stdin).ReadString('\n')
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return true
	default:
		fmt.Fprintln(c.stderr, "The control centre keeps using its existing provider homes. Their values are unavailable.")
		return false
	}
}

// offerControlCentreHomes raises the same owner decision on the terminal and
// Web Boards through the running centre's private operator handshake.
func (c *command) offerControlCentreHomes(ctx context.Context, client *api.Client) homeOffer {
	probe, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	state, err := client.OfferProviderHomes(probe, workerenv.ReadProviderHomes(os.Getenv))
	if err != nil {
		return homeHandshakeUnavailable
	}
	if state.Revision == "" {
		return homeOfferMatched
	}
	fmt.Fprintln(c.stderr, "Provider homes differ. Choose whether to restart the control centre on either Board.")
	return homeOfferPending
}

func (c *command) offerRunningControlCentreHomes(ctx context.Context, root string, wait bool) homeOffer {
	probe, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	layout, err := project.DiscoverContext(probe, root)
	if err != nil {
		return homeHandshakeUnavailable
	}
	for {
		client, err := api.NewOperatorClient(layout.RuntimeDir)
		if err != nil {
			return homeHandshakeUnavailable
		}
		_, err = client.OperatorVersion(probe)
		if err == nil {
			offered := c.offerControlCentreHomes(probe, client)
			client.HTTP().CloseIdleConnections()
			return offered
		}
		client.HTTP().CloseIdleConnections()
		if !wait || !errors.Is(err, api.ErrRuntimeNotRunning) {
			return homeHandshakeUnavailable
		}
		select {
		case <-probe.Done():
			return homeHandshakeUnavailable
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func watchControlCentreRestart(ctx context.Context, homes *centreproc.HomeRestart) (context.Context, context.CancelFunc) {
	run, cancel := context.WithCancel(ctx)
	go func() {
		select {
		case <-homes.Approved():
			cancel()
		case <-run.Done():
		}
	}()
	return run, cancel
}

func (c *command) restartWithProviderHomes(exe string, argv []string, homes workerenv.ProviderHomes) error {
	if c.stopTelemetry != nil {
		c.stopTelemetry()
	}
	if err := relaunchExec(exe, argv, homes.Apply(os.Environ())); err != nil {
		return fmt.Errorf("restart with the requested provider homes: %w", err)
	}
	return nil
}
