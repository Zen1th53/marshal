package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/update"
)

// Updates are two separate things, and the split is the point. Checking reads
// a public feed and changes nothing, so the workspace may do it on its own.
// Installing replaces the binary the user is running, so it happens when they
// press the key or type the command, and never because a check found something.

// updateCheckTimeout bounds the check the workspace runs for itself. A release
// feed that is slow is not worth waiting on: the workspace has already opened.
const updateCheckTimeout = 8 * time.Second

// newUpdateChecker lets tests supply release fixtures and a disposable binary.
var newUpdateChecker = update.NewChecker

// handleUpdate implements /update.
//
//	/update           check, and say what is available
//	/update install   download the release and replace this binary
func (h *CommandHandler) handleUpdate(ctx context.Context, args []string) (string, error) {
	install := false
	if len(args) > 0 {
		switch args[0] {
		case "install", "apply":
			install = true
		case "check", "status":
		default:
			return "Usage: /update [check|install]", nil
		}
	}

	if update.PrivateEdition() {
		return update.PrivateGuidance, nil
	}
	if !update.IsRelease(h.ws.buildVersion()) {
		return update.DevGuidance, nil
	}
	checker := newUpdateChecker()
	current := h.ws.buildVersion()
	offered := h.pendingUpdate.Load()
	if install && offered != nil && len(args) >= 3 && args[1] == "confirm" &&
		args[2] == offered.Tag && h.pendingUpdate.CompareAndSwap(offered, nil) {
		// Confirm the release shown to the operator. The release feed can
		// go down or advance while the operator is answering the prompt.
		return h.installUpdate(ctx, checker, current, *offered), nil
	}

	checkCtx, cancel := context.WithTimeout(ctx, updateCheckTimeout)
	defer cancel()
	release, newer, err := checker.Available(checkCtx, current)
	if err != nil {
		return fmt.Sprintf("Update check failed: %v\nThis says nothing about the build you are running; it is still %s.", err, current), nil
	}

	if !newer {
		h.ws.setUpdateAvailable("")
		if !install {
			return fmt.Sprintf("No newer release to install. Current: %s.", current), nil
		}
		return fmt.Sprintf("Nothing to install. No newer release to install. Current: %s.", current), nil
	}
	h.ws.setUpdateAvailable(release.Tag)

	if !install {
		var b strings.Builder
		fmt.Fprintf(&b, "MARSHAL %s is available. You are running %s.\n", release.Tag, current)
		if release.URL != "" {
			fmt.Fprintf(&b, "  %s\n", release.URL)
		}
		b.WriteString("  [F10] or /update install asks for confirmation, checks it against the release's published checksums, and replaces this binary.")
		return b.String(), nil
	}

	h.pendingUpdate.Store(&release)
	return fmt.Sprintf("Confirm update: from %s → to %s\nReplace this binary? Type /update install confirm %s\nAny other command cancels.", current, release.Tag, release.Tag), nil
}

func (h *CommandHandler) installUpdate(ctx context.Context, checker *update.Checker, current string, release update.Release) string {
	if err := update.ValidateInstall(current, release, store.LatestSchemaVersion); err != nil {
		return err.Error()
	}

	// The download is given its own, longer window: a release archive is not a
	// feed lookup, and a slow connection is not a failure.
	installCtx, cancelInstall := context.WithTimeout(ctx, 10*time.Minute)
	defer cancelInstall()
	path, err := checker.Install(installCtx, release)
	if err != nil {
		return fmt.Sprintf("Update failed: %v\nThe binary in place was not changed; you are still running %s.", err, current)
	}
	h.ws.setUpdateAvailable("")
	return fmt.Sprintf("MARSHAL %s installed to %s.\nThis session keeps running %s: exit and start MARSHAL again to use it.",
		release.Tag, path, current)
}

// checkForUpdateInBackground looks the release feed up once, off the input
// loop, and records what it found so the workspace can show it.
//
// It never installs, never reports a failure to the user, and does nothing at
// all when MARSHAL_NO_UPDATE_CHECK is set: a workspace that opened is not the
// place to explain that GitHub was unreachable.
func (w *Workspace) checkForUpdateInBackground(ctx context.Context) {
	if update.Disabled() || update.PrivateEdition() || !update.IsRelease(w.buildVersion()) {
		return
	}
	w.startBackground(ctx, func(ctx context.Context) {
		checkCtx, cancel := context.WithTimeout(ctx, updateCheckTimeout)
		defer cancel()
		release, newer, err := update.NewChecker().Available(checkCtx, w.buildVersion())
		if err != nil || !newer {
			return
		}
		w.setUpdateAvailable(release.Tag)
		w.requestRepaint()
	})
}

// buildVersion is the version this binary was stamped with at release build
// time.
func (w *Workspace) buildVersion() string { return BuildVersion }

// updateKeyCommand is what F10 runs. With a release already found it is the
// install the notice offers; with none found it is the check, so the key means
// the same thing either way and never installs something the user has not been
// shown.
func (w *Workspace) updateKeyCommand() string {
	w.mu.RLock()
	available := w.state.UpdateAvailable
	w.mu.RUnlock()
	if available != "" {
		return "/update install"
	}
	return "/update"
}

func (w *Workspace) setUpdateAvailable(tag string) {
	w.mu.Lock()
	w.state.UpdateAvailable = tag
	w.mu.Unlock()
}

// BuildVersion is the running build's version, set from the same variable the
// CLI reports. It is a variable rather than an import so the TUI does not
// depend on the CLI package.
var BuildVersion = "dev"
