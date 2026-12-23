package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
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
	if err := relaunchExec(exe, argv, append(homes.Apply(os.Environ()), hostRestartedEnv+"=1")); err != nil {
		return fmt.Errorf("restart with the requested provider homes: %w", err)
	}
	return nil
}
