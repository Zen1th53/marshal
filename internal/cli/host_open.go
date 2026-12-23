package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Zen1th53/marshal/internal/api"
	"github.com/Zen1th53/marshal/internal/bugreport"
	"github.com/Zen1th53/marshal/internal/legacycentre"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/workerlaunch"
)

// connectHost finds or starts the project's host; tests replace it.
var connectHost = attachHost

// joinProjectHost connects this terminal with the project's background Marshal
// and starts one when none runs. An older Marshal is never stopped without the
// owner's word; proceed is false when the owner stays with it.
func (c *command) joinProjectHost(ctx context.Context, root string) (proceed bool, err error) {
	request := currentHostRequest()
	choice, err := c.legacyBeforeHost(ctx, root, request)
	if err != nil || choice == legacyLeave {
		return false, err
	}
	request.NewConversation = choice == legacyOpenNewConversation
	host, err := connectHost(ctx, root, request)
	switch {
	case err == nil:
	case errors.Is(err, errNewerHost), errors.Is(err, errHostRefused), errors.Is(err, errHostSilent),
		errors.Is(err, errHostIsWindow), errors.Is(err, model.ErrPolicyDenied), ctx.Err() != nil:
		return false, err // what is in the way, in words; nothing is broken
	default:
		return false, bugreport.Reportable(bugreport.KindStartFailed, "start.host_start", err)
	}
	if !host.Older && (host.Version == "" || host.Version == request.Version) {
		c.noticeHost(host, "")
		return true, nil
	}
	version := host.Version
	if version == "" {
		version = "an earlier version"
	}
	still := "still "
	if !host.Older {
		still = "" // neither is known to be the older one
	}
	wait := fmt.Sprintf("This project's background Marshal is %s%s; this program is %s.", still, version, request.Version)
	next := " The next start then uses the new version."
	if host.ByHand {
		wait += " It was started with marshal serve and does not end by itself: stop it where it runs, then run marshal again."
		next = ""
		if host.Version == "" {
			next = " Until then this window cannot open the Marshal's conversation."
		}
	} else {
		wait += " The background one ends by itself about five minutes after its work is done and every window and browser tab of the project is closed."
	}
	if host.OlderState {
		return false, fmt.Errorf("%s It keeps the project in an earlier format, so this program cannot show it yet. Nothing was stopped or changed. Run marshal again when it has ended", wait)
	}
	c.noticeHost(host, wait+next)
	return true, nil
}

// noticeHost says what the owner should know about the background Marshal this
// terminal joined, after what is already known about its version.
func (c *command) noticeHost(host hostAttachment, version string) {
	var says []string
	if version != "" {
		says = append(says, version)
	}
	if host.Edition != "" {
		says = append(says, fmt.Sprintf("This project's background Marshal is the %s edition; this program is the %s edition. Work here runs by the rules of the background one.", host.Edition, api.Edition()))
	}
	if host.Ending {
		says = append(says, "This Marshal is finishing its work and then ends. It takes no new work; run marshal again afterwards.")
	}
	if host.NotReached != "" {
		says = append(says, fmt.Sprintf("%s set in this terminal does not reach the background Marshal, which already runs. It counts from the next start of the background Marshal.", host.NotReached))
	}
	if len(says) == 0 {
		return
	}
	c.workspaceNotice = strings.Join(says, " ")
	fmt.Fprintln(c.stderr, wrapForTerminal(c.stderr, c.workspaceNotice))
}

// legacyBeforeHost looks for a Marshal of an earlier version when no background
// Marshal answers.
func (c *command) legacyBeforeHost(ctx context.Context, root string, request hostRequest) (legacyChoice, error) {
	layout, err := project.Discover(root)
	if err != nil {
		return legacyLeave, err
	}
	client, err := api.NewOperatorClient(layout.RuntimeDir)
	if err != nil {
		return legacyLeave, err
	}
	defer client.HTTP().CloseIdleConnections()
	_, err = findHost(ctx, client, layout, request)
	window := errors.Is(err, errHostIsWindow)
	if !window && !errors.Is(err, api.ErrRuntimeNotRunning) {
		return legacyOpen, nil // it answers, or connecting says why not
	}
	centre, err := legacyDetect(layout.Root)
	if err != nil {
		return legacyLeave, fmt.Errorf("look for an earlier Marshal in this project: %w", err)
	}
	if centre.State == legacycentre.Gone && !window || centre.State == legacycentre.Held && !window {
		// Who holds the project without a record may be a background Marshal
		// that another terminal is starting now. Connecting waits for it.
		return legacyOpen, nil
	}
	return c.chooseLegacyCentre(ctx, layout.Root)
}

// leaveEnclosingTmux makes this process forget the terminal multiplexer it was
// started in: the Board is an ordinary program there. The socket stays known as
// one that workers may not reach. The host was started before, with its own copy.
func leaveEnclosingTmux() {
	if socket, _, ok := strings.Cut(os.Getenv("TMUX"), ","); ok && filepath.IsAbs(socket) {
		_ = os.Setenv(workerlaunch.DeniedTmuxSocketEnv, socket)
	}
	_ = os.Unsetenv("TMUX")
	_ = os.Unsetenv("TMUX_PANE")
}
