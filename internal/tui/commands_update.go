package tui

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/update"
)

// Updates are two separate things, and the split is the point. Checking reads
// a public feed and changes nothing, so the workspace may do it on its own.
// Installing replaces the binary the user is running, so it happens when they
// type the command, and never because a check found something or a key was pressed.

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
		// One quiet line: the check never installs. /update install asks for
		// confirmation, checks the release's published checksums, then replaces
		// this binary.
		return fmt.Sprintf("MARSHAL %s is available (you are running %s) · /update install", release.Tag, current), nil
	}

	h.pendingUpdate.Store(&release)
	return fmt.Sprintf("Confirm update: from %s → to %s\nReplace this binary? Type /update install confirm %s\nAny other command cancels.", current, release.Tag, release.Tag), nil
}

func (h *CommandHandler) installUpdate(ctx context.Context, checker *update.Checker, current string, release update.Release) string {
	path, err := h.ws.replaceBinary(ctx, checker, current, release)
	switch {
	case errors.Is(err, errUpdateRefused):
		return err.Error()
	case err != nil:
		return fmt.Sprintf("Update failed: %v\nThe binary in place was not changed; you are still running %s.", err, current)
	}
	return fmt.Sprintf("MARSHAL %s installed to %s.\nThis session keeps running %s: exit and start MARSHAL again to use it.",
		release.Tag, path, current)
}

// errUpdateRefused marks a release that must not replace this build.
var errUpdateRefused = errors.New("update refused")

type updateRefusal struct{ error }

func (updateRefusal) Is(target error) bool { return target == errUpdateRefused }

// replaceBinary puts a release in place of this binary and returns its path.
func (w *Workspace) replaceBinary(ctx context.Context, checker *update.Checker, current string, release update.Release) (string, error) {
	if err := update.ValidateInstall(current, release, store.LatestSchemaVersion); err != nil {
		return "", updateRefusal{err}
	}

	// The download is given its own, longer window: a release archive is not a
	// feed lookup, and a slow connection is not a failure.
	installCtx, cancelInstall := context.WithTimeout(ctx, 10*time.Minute)
	defer cancelInstall()
	path, err := checker.Install(installCtx, release)
	if err != nil {
		return "", err
	}
	w.setUpdateAvailable("")
	return path, nil
}

// webUpdateOffered is the release that the Web Board offers to install, "" when
// there is none or this build does not replace itself.
func (w *Workspace) webUpdateOffered() string {
	if update.PrivateEdition() || !update.IsRelease(w.buildVersion()) {
		return ""
	}
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.state.UpdateAvailable
}

// webInstallUpdate installs the release that the owner saw on the button, and no
// other one: binding names it.
func (w *Workspace) webInstallUpdate(ctx context.Context, binding string) (string, error) {
	current, tag := w.buildVersion(), w.webUpdateOffered()
	if tag == "" || binding != teamDigest("update", current, tag) {
		return "", errors.New("the release on offer changed. Look at it and press again")
	}
	checker := newUpdateChecker()
	look, cancel := context.WithTimeout(ctx, updateCheckTimeout)
	defer cancel()
	release, newer, err := checker.Available(look, current)
	if err != nil {
		return "", fmt.Errorf("the release could not be looked up, so nothing was installed: %w", err)
	}
	if !newer || release.Tag != tag {
		offer := ""
		if newer {
			offer = release.Tag
		}
		w.setUpdateAvailable(offer)
		return "", errors.New("the release on offer changed, so nothing was installed. Look at it and press again")
	}
	if _, err := w.replaceBinary(ctx, checker, current, release); err != nil {
		return "", fmt.Errorf("%s was not installed, and Marshal %s is unchanged: %w", tag, current, err)
	}
	return "Marshal " + tag + " is installed. This session goes on with " + current + "; the new version runs after you close Marshal and start it again.", nil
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

// updateKeyCommand is what F10 runs: always the check, which says in one line
// whether a release is available and never installs. Installing stays typed
// (/update install, then its confirm), so a key pressed by habit cannot open
// the install confirmation.
func (w *Workspace) updateKeyCommand() string {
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
