package store

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
)

const safetyLimitRefusal = "Only the owner can change safety limits."

// synthetic values that differ from both the default and the saved value.
var authoritySamples = map[string]string{
	"work-mode": "manual", "review-provider": "codex", "final-provider": "claude",
	"acceptance-mode": "user", "control": "strict",
	"cross-review": "off", "design-review": "required", "architecture-conformance": "warn",
	"rework-limit": "1", "worker-stall-minutes": "7", "manual-build-minutes": "7",
	"marshal-model": "synthetic-model", "marshal-effort": "high",
	"codex-enabled": "off", "claude-enabled": "off", "agy-enabled": "off", "opencode-enabled": "off",
	"codex-limit": "1", "claude-limit": "1", "agy-limit": "1", "opencode-limit": "1", "global-cap": "1",
	"failover-order": "claude", "infra-retry-limit": "1", "infra-failover-streak": "1", "infra-cooldown-seconds": "7",
	"verification-timeout-seconds": "7", "fresh-session-retry-limit": "1",
	"worker-test-command": "make synthetic", "worker-allow-commands": "make",
	"codex-worker-model": "synthetic-model", "claude-worker-model": "synthetic-model", "agy-worker-model": "synthetic-model", "opencode-worker-model": "synthetic-model",
	"codex-worker-effort": "low", "claude-worker-effort": "low", "agy-worker-effort": "low", "opencode-worker-effort": "low",
}

func auditCount(t *testing.T, st *Store) int64 {
	t.Helper()
	return int64(queryInt(t, st.db, "SELECT COUNT(*) FROM audit_events WHERE event_type='marshal.settings.changed'"))
}

// Every stored setting of this edition, tried by every kind of actor.
func TestSettingAuthorityByActorAndKey(t *testing.T) {
	st := openTestStore(t)
	marshalTestProject(t, st)
	start := marshal.DefaultSettings()
	rev, err := st.SetMarshalSettingsAs(t.Context(), "p", start, 0, "system")
	if err != nil {
		t.Fatal(err)
	}
	samples := maps.Clone(authoritySamples)
	samples[settingscatalog.WorkerDirsKey] = t.TempDir()
	safety := map[string]bool{"infra-retry-limit": true, "verification-timeout-seconds": true, "fresh-session-retry-limit": true}
	seen := map[string]bool{}
	for _, d := range settingscatalog.Catalogue() {
		if d.LockReason != "" {
			if err := CheckSettingAuthority("Marshal", d.Key); err == nil || !settingscatalog.OwnerOnlyKey(d.Key) && !strings.Contains(err.Error(), d.LockReason) {
				t.Errorf("%s is locked, refusal %v", d.Key, err)
			}
			continue
		}
		seen[d.Key] = true
		next, err := settingscatalog.Apply(start, d.Key, samples[d.Key])
		if err != nil || samples[d.Key] == "" {
			t.Fatalf("%s needs a sample value: %v", d.Key, err)
		}
		// Asked by the owner, or chosen automatically until the owner sets it.
		allowed := d.Policy.Decider.Automatic() || d.Key == "acceptance-mode" || d.Key == "control"
		for _, actor := range []string{"Marshal", "Local request (unverified)", "worker", "Owner"} {
			audits := auditCount(t, st)
			asked := CheckSettingAuthority(actor, d.Key)
			got, changes, err := st.CommitMarshalSettings(t.Context(), "p", next, rev, actor)
			if allowed {
				if asked != nil || err != nil || len(changes) != 1 || changes[0].Actor != actor {
					t.Fatalf("%s by %q: asked %v, commit %v %+v", d.Key, actor, asked, err, changes)
				}
				if rev, err = st.SetMarshalSettingsAs(t.Context(), "p", start, got, "owner"); err != nil {
					t.Fatal(err)
				}
				continue
			}
			if asked == nil || err == nil || asked.Error() != err.Error() || !errors.Is(err, model.ErrInvalid) || !errors.Is(err, settingscatalog.ErrOwnerOnly) {
				t.Errorf("%s by %q: asked %v, commit %v", d.Key, actor, asked, err)
				continue
			}
			if safety[d.Key] != (err.Error() == safetyLimitRefusal) {
				t.Errorf("%s by %q: %v", d.Key, actor, err)
			}
			if saved, err := st.GetMarshalSettings(t.Context(), "p"); err != nil || saved.Revision != rev || auditCount(t, st) != audits {
				t.Fatalf("a refused %s left a trace: %+v, %v", d.Key, saved, err)
			}
		}
		for _, actor := range []string{"owner", "system"} {
			if err := CheckSettingAuthority(actor, d.Key); err != nil {
				t.Errorf("%s by %s: %v", d.Key, actor, err)
			}
			got, changes, err := st.CommitMarshalSettings(t.Context(), "p", next, rev, actor)
			if err != nil || len(changes) != 1 {
				t.Fatalf("%s by %s: %v %+v", d.Key, actor, err, changes)
			}
			if rev, err = st.SetMarshalSettingsAs(t.Context(), "p", start, got, actor); err != nil {
				t.Fatal(err)
			}
		}
	}
	for key := range safety {
		if editionHas := settingscatalog.EditionLabel == "default"; seen[key] != editionHas {
			t.Errorf("%s tried = %v", key, seen[key])
		}
	}
}

func TestSettingAuthorityOutsideTheProject(t *testing.T) {
	for _, r := range settingscatalog.Registry() {
		if r.Place == settingscatalog.PlaceProject {
			continue
		}
		if err := CheckSettingAuthority("Marshal", r.Key); (err == nil) != r.Policy.Decider.Automatic() {
			t.Errorf("%s, decided by %q: %v", r.Key, r.Policy.Decider, err)
		}
	}
	err := CheckSettingAuthority("Marshal", "synthetic-setting")
	if err == nil || errors.Is(err, settingscatalog.ErrOwnerOnly) {
		t.Errorf("unknown setting: %v", err)
	}
	if CheckSettingAuthority("", "rework-limit") != nil || CheckSettingAuthority("", "work-mode") == nil {
		t.Error("a missing actor is not treated as somebody other than the owner")
	}
}

// One refused key refuses the whole commit, whatever else it holds. The governed
// edition stores the worker commands, folders and test command without showing
// them; a direct write by the Marshal is refused there too.
func TestSettingAuthorityRefusesMixedCommit(t *testing.T) {
	st := openTestStore(t)
	marshalTestProject(t, st)
	for name, change := range map[string]func(*marshal.Settings){
		"provider switch": func(s *marshal.Settings) { s.DisabledProviders = "codex" },
		"work mode":       func(s *marshal.Settings) { s.WorkMode = marshal.WorkModeManual },
		"design review":   func(s *marshal.Settings) { s.ReviewPolicy.Design = marshal.DesignReviewRequired },
		"commands":        func(s *marshal.Settings) { s.WorkerAllowCommands = "make" },
		"folders":         func(s *marshal.Settings) { s.WorkerReadDirs = "/synthetic" },
		"test command":    func(s *marshal.Settings) { s.WorkerTestCommand = "make" },
	} {
		s := marshal.DefaultSettings()
		s.ReworkLimit = 1
		change(&s)
		if _, _, err := st.CommitMarshalSettings(t.Context(), "p", s, 0, "Marshal"); !errors.Is(err, settingscatalog.ErrOwnerOnly) {
			t.Errorf("%s: %v", name, err)
		}
	}
	saved, err := st.GetMarshalSettings(t.Context(), "p")
	if err != nil || saved.Revision != 0 || auditCount(t, st) != 0 {
		t.Fatalf("a refused commit left a trace: %+v, %v", saved, err)
	}
}

// The Marshal's change was read before the owner's. It must hear that the
// settings moved on, not that it tried to undo the owner's choice.
func TestSettingAuthorityStaleChangeIsAConflict(t *testing.T) {
	st := openTestStore(t)
	marshalTestProject(t, st)
	read := marshal.DefaultSettings()
	owner := read
	owner.DisabledProviders = "codex"
	if _, err := st.SetMarshalSettingsAs(t.Context(), "p", owner, 0, "owner"); err != nil {
		t.Fatal(err)
	}
	read.ReworkLimit = 1
	if _, err := st.SetMarshalSettingsAs(t.Context(), "p", read, 0, "Marshal"); !errors.Is(err, model.ErrConflict) || errors.Is(err, settingscatalog.ErrOwnerOnly) {
		t.Fatal(err)
	}
}

// A project from an older release keeps what it stored, including a blank
// review policy and commands that could not be added today. Its other settings
// can still be changed, by the owner and at the owner's request.
func TestSettingAuthorityKeepsOlderProjects(t *testing.T) {
	st := openTestStore(t)
	marshalTestProject(t, st)
	const stored = `{"AcceptanceMode":"marshal","ReworkLimit":2,"disabled_providers":"opencode","worker_allow_commands":"brew, make","worker_test_command":"sudo make synthetic","infra_retry_limit":0,"verification_timeout_seconds":0,"fresh_session_retry_limit":9}`
	if _, err := st.db.Exec(`INSERT INTO marshal_settings(project_id,revision,data_json) VALUES('p',4,?)`, stored); err != nil {
		t.Fatal(err)
	}
	before, err := st.GetMarshalSettings(t.Context(), "p")
	if err != nil {
		t.Fatal(err)
	}
	rev := before.Revision
	for i, actor := range []string{"Marshal", "owner"} {
		next, err := settingscatalog.Apply(before.Value, "rework-limit", []string{"1", "3"}[i])
		if err != nil {
			t.Fatal(err)
		}
		if rev, err = st.SetMarshalSettingsAs(t.Context(), "p", next, rev, actor); err != nil {
			t.Fatalf("%s: %v", actor, err)
		}
		after, err := st.GetMarshalSettings(t.Context(), "p")
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range settingscatalog.Catalogue() {
			was, _ := settingscatalog.Get(before.Value, d.Key)
			is, _ := settingscatalog.Get(after.Value, d.Key)
			if d.Key != "rework-limit" && was != is {
				t.Errorf("%s changed %s from %q to %q", actor, d.Key, was, is)
			}
		}
		if after.Value.WorkerTestCommand != "sudo make synthetic" || after.Value.WorkerAllowCommands != "brew, make" {
			t.Errorf("%s changed the saved commands: %+v", actor, after.Value)
		}
	}
	// Writing out a default that already applies is not a change of the check.
	explicit, _ := st.GetMarshalSettings(t.Context(), "p")
	explicit.Value.ReviewPolicy = explicit.Value.ReviewPolicy.Effective()
	if _, err := st.SetMarshalSettingsAs(t.Context(), "p", explicit.Value, rev, "Marshal"); err != nil {
		t.Fatal(err)
	}
}

func TestOutsideProgramsAreRefusedForEveryone(t *testing.T) {
	st := openTestStore(t)
	marshalTestProject(t, st)
	try := func(actor string, change func(*marshal.Settings)) error {
		saved, err := st.GetMarshalSettings(t.Context(), "p")
		if err != nil {
			t.Fatal(err)
		}
		change(&saved.Value)
		_, err = st.SetMarshalSettingsAs(t.Context(), "p", saved.Value, saved.Revision, actor)
		return err
	}
	for command, reason := range map[string]string{
		"doas make": "never uses sudo", "/usr/bin/sudo make": "never uses sudo", "env sudo make": "never uses sudo",
		"env -u SYNTHETIC /usr/bin/pkexec make": "never uses sudo", `"sudo" make`: "never uses sudo",
		"brew": "never installs programs", "apt-get install make": "never installs programs", "timeout 5 dnf": "never installs programs", "env CI=1 nice -n 5 apt install make": "never installs programs",
	} {
		for field, change := range map[string]func(*marshal.Settings){
			settingscatalog.WorkerCommandsKey:    func(s *marshal.Settings) { s.WorkerAllowCommands = "make, " + command },
			settingscatalog.WorkerTestCommandKey: func(s *marshal.Settings) { s.WorkerTestCommand = command },
		} {
			err := try("owner", change)
			if err == nil || !errors.Is(err, model.ErrInvalid) || errors.Is(err, settingscatalog.ErrOwnerOnly) ||
				!strings.HasPrefix(err.Error(), field+" cannot use ") || !strings.Contains(err.Error(), reason) {
				t.Errorf("%s %q: %v", field, command, err)
			}
		}
	}
	// Private arguments of a test command stay out of the refusal.
	if err := try("owner", func(s *marshal.Settings) { s.WorkerTestCommand = "sudo vmtest --token=synthetic-secret" }); err == nil || strings.Contains(err.Error(), "synthetic-secret") {
		t.Error(err)
	}
	// A project's own dependencies and files are not system programs.
	for _, command := range []string{"npm install", "make install", "go test ./sudo", "env GOFLAGS=-v go test ./port", "timeout 600 make rpm", "env CI=1 make snap", "time -p go test port", "./brew", "vendor/bin/sudo-check"} {
		if err := try("owner", func(s *marshal.Settings) { s.WorkerAllowCommands, s.WorkerTestCommand = command, command }); err != nil {
			t.Errorf("%q: %v", command, err)
		}
	}
	// A restored or migrated project is carried as it is.
	if err := try("system", func(s *marshal.Settings) { s.WorkerTestCommand = "sudo make" }); err != nil {
		t.Error(err)
	}
}

func TestWebEditIsTheOwners(t *testing.T) {
	st := openTestStore(t)
	marshalTestProject(t, st)
	keys := []string{"work-mode", "design-review", "codex-enabled"}
	if settingscatalog.EditionLabel == "default" {
		keys = append(keys, "infra-retry-limit", "verification-timeout-seconds", "fresh-session-retry-limit")
	}
	for n, key := range keys {
		i := webTestIntent()
		i.RequestID, i.Key, i.Value, i.Revision = strings.Repeat(string(rune('a'+n)), 32), key, authoritySamples[key], int64(n)
		if _, err := st.AdmitWebSetting(t.Context(), i); err != nil {
			t.Fatal(key, err)
		}
		if r, err := st.ApplyWebSetting(t.Context(), i); err != nil || r.Status != "applied" {
			t.Fatal(key, r, err)
		}
	}
	changes, err := st.MarshalSettingsChanges(t.Context(), "p")
	if err != nil || len(changes) != len(keys) || slices.ContainsFunc(changes, func(c SettingChange) bool { return c.Actor != "owner" }) {
		t.Fatal(changes, err)
	}
}
