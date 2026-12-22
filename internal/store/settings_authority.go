package store

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
)

// settingRefusal carries one sentence for every surface. It matches
// model.ErrInvalid and, when only the owner may make the change,
// settingscatalog.ErrOwnerOnly.
type settingRefusal struct {
	text  string
	owner bool
}

func (e *settingRefusal) Error() string { return e.text }

func (e *settingRefusal) Is(target error) bool {
	return target == model.ErrInvalid || e.owner && target == settingscatalog.ErrOwnerOnly
}

// CheckSettingAuthority reports whether actor may change key at all. The answer
// comes from the registry of who decides a setting and does not depend on the
// value: a non-owner is refused in both directions. Surfaces ask here instead
// of keeping a list of their own. The system carries values as they are, for
// migrations.
func CheckSettingAuthority(actor, key string) error {
	if ownerOrSystem(actor) {
		return nil
	}
	r, ok := settingscatalog.Registered(key)
	if !ok {
		return &settingRefusal{text: fmt.Sprintf("unknown setting %q", settingscatalog.Canonical(key))}
	}
	return refuseNonOwner(r)
}

func ownerOrSystem(actor string) bool { return actor == "owner" || actor == "system" }

// refuseNonOwner is the decision table for everyone who is not the owner.
func refuseNonOwner(r settingscatalog.Registration) error {
	decider := r.Policy.Decider
	switch r.Key {
	case "acceptance-mode", "control":
		// The owner may ask the Marshal to change these two. Before it
		// commits, ApplyProposedSetting has the owner confirm a loosening.
		return nil
	}
	switch {
	case settingscatalog.OwnerOnlyKey(r.Key):
		return ownerOnlySwitch(r.Key)
	case decider.Automatic():
		return nil
	case decider == settingscatalog.DeciderFixed || decider == settingscatalog.DeciderInternal:
		if d, err := settingscatalog.Find(r.Key); err == nil && d.LockReason != "" {
			return &settingRefusal{text: r.Key + ": " + d.LockReason}
		}
		return &settingRefusal{text: r.Key + " cannot be changed."}
	}
	switch r.Key {
	case "fresh-session-retry-limit", "verification-timeout-seconds", "infra-retry-limit":
		return &settingRefusal{text: "Only the owner can change safety limits.", owner: true}
	}
	return &settingRefusal{text: "Only the owner can change " + r.Key + ".", owner: true}
}

func ownerOnlySwitch(key string) error {
	return &settingRefusal{text: key + ": " + settingscatalog.ErrOwnerOnly.Error(), owner: true}
}

// checkSettingsAuthority refuses a non-owner commit that changes a setting its
// actor may not decide. It compares what the values do, so a blank and the
// default it stands for are the same.
func checkSettingsAuthority(actor string, old, next marshal.Settings) error {
	if ownerOrSystem(actor) {
		return nil
	}
	// The governed edition stores these three without registering them.
	for _, f := range []struct{ key, old, next string }{
		{settingscatalog.WorkerDirsKey, old.WorkerReadDirs, next.WorkerReadDirs},
		{settingscatalog.WorkerCommandsKey, old.WorkerAllowCommands, next.WorkerAllowCommands},
		{settingscatalog.WorkerTestCommandKey, old.WorkerTestCommand, next.WorkerTestCommand},
	} {
		if f.old == f.next {
			continue
		}
		if r, ok := settingscatalog.Registered(f.key); ok {
			return refuseNonOwner(r)
		}
		return ownerOnlySwitch(f.key)
	}
	// Review checks count as weakened even where the edition fixes them.
	for _, r := range settingscatalog.Registry() {
		if r.Place != settingscatalog.PlaceProject {
			continue
		}
		refused := refuseNonOwner(r)
		if refused != nil && settingscatalog.Effective(old, r.Key) != settingscatalog.Effective(next, r.Key) {
			return refused
		}
	}
	return nil
}

var (
	raisingPrograms    = []string{"sudo", "doas", "su", "pkexec", "run0"}
	installingPrograms = []string{"apt", "apt-get", "aptitude", "dpkg", "dnf", "yum", "rpm", "zypper", "pacman", "yay", "paru", "apk", "snap", "flatpak", "brew", "port"}
	wrappingPrograms   = []string{"env", "command", "exec", "nice", "nohup", "time", "timeout", "setsid", "stdbuf"}
)

// checkOutsidePrograms refuses a new worker command that would raise rights or
// install system programs, for the owner too: Marshal shows such a command and
// never runs it. An entry that is already saved stays, so an older project can
// still change its other settings.
func checkOutsidePrograms(actor string, old, next marshal.Settings) error {
	if actor == "system" {
		return nil
	}
	saved := commandEntries(old.WorkerAllowCommands)
	for _, entry := range commandEntries(next.WorkerAllowCommands) {
		if slices.Contains(saved, entry) {
			continue
		}
		if err := refuseOutsideProgram(settingscatalog.WorkerCommandsKey, strings.Fields(entry)); err != nil {
			return err
		}
	}
	if next.WorkerTestCommand == old.WorkerTestCommand {
		return nil
	}
	words, err := marshal.ParseWorkerTestPrefix(next.WorkerTestCommand)
	if err != nil {
		return errors.Join(model.ErrInvalid, err)
	}
	return refuseOutsideProgram(settingscatalog.WorkerTestCommandKey, words)
}

func commandEntries(raw string) []string {
	entries := strings.Split(raw, ",")
	for i := range entries {
		entries[i] = strings.TrimSpace(entries[i])
	}
	return entries
}

// refuseOutsideProgram names only the program: a test command may hold private
// arguments.
func refuseOutsideProgram(key string, words []string) error {
	program := startedProgram(words)
	switch {
	case slices.Contains(raisingPrograms, program):
		return &settingRefusal{text: fmt.Sprintf("%s cannot use %s. Marshal never uses sudo; run that command yourself.", key, program)}
	case slices.Contains(installingPrograms, program):
		return &settingRefusal{text: fmt.Sprintf("%s cannot use %s. Marshal never installs programs; run that command yourself.", key, program)}
	}
	return nil
}

// startedProgram is the program a command starts, looking behind wrappers such
// as env and their options. What that program is told to do is its own affair:
// "env CI=1 make rpm" starts make.
func startedProgram(words []string) string {
	optionValue := false
	for i, word := range words {
		word = strings.NewReplacer(`'`, "", `"`, "", `\`, "").Replace(word)
		program := filepath.Base(word)
		if strings.Contains(word, "/") && !filepath.IsAbs(word) {
			program = "" // a file of the project, not a program on PATH
		}
		if slices.Contains(raisingPrograms, program) || slices.Contains(installingPrograms, program) {
			return program
		}
		switch {
		case slices.Contains(wrappingPrograms, program):
			optionValue = false
		case i > 0 && strings.HasPrefix(word, "-"):
			optionValue = len(word) == 2 // -u NAME
		case i > 0 && (optionValue || strings.Contains(word, "=") || word != "" && word[0] >= '0' && word[0] <= '9'):
			optionValue = false
		default:
			return program
		}
	}
	return ""
}
