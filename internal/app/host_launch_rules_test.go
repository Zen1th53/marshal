package app

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/chattransport/sessiontest"
	"github.com/Zen1th53/marshal/internal/codexconfig"
)

// startRunner looks at a provider at the moment it would start.
type startRunner struct {
	argvRunner
	look func(dir string, args, env []string)
}

func (r *startRunner) Start(_ context.Context, _, dir string, args, env []string) (chattransport.Process, error) {
	r.look(dir, args, env)
	return nil, errNotStarted
}

// However a conversation of the owner's own goes on, its provider starts with
// Marshal's rules against commands as root, in the folder it works in.
func TestConversationThatGoesOnKeepsTheRules(t *testing.T) {
	for _, provider := range []string{"claude", "codex", "agy", "opencode"} {
		for _, way := range []string{"resumed", "taken over", "after a host restart"} {
			t.Run(provider+" "+way, func(t *testing.T) {
				hostTestHome(t)
				t.Setenv("CODEX_HOME", t.TempDir())
				t.Setenv("MARSHAL_CODEX_TRUST_PROFILE", "")
				before, held := CodexRootRule, ""
				t.Cleanup(func() { CodexRootRule = before })
				CodexRootRule = func(dir string, _ []string, _ bool) (func(), string) {
					held = dir
					return func() { held = "" }, ""
				}
				root := diffTestRepo(t)
				h := serveTestHost(t, root)
				folder := h.runtime.ProjectRoot()
				l := HostLaunch{ID: "own", Role: HostRoleSession, Provider: provider, Binary: "/bin/" + provider}
				var start HostSessionStart
				var err error
				switch way {
				case "resumed":
					l.ProviderSession = "earlier"
					start, err = h.Sessions().Prepare(t.Context(), l)
				case "taken over":
					folder = t.TempDir()
					l.Folder, l.RunID, l.TaskID = folder, "run", "order-1"
					start, err = h.Sessions().Prepare(t.Context(), l)
				default:
					restore := SetHostDriverForTest(func(string) chattransport.DriverFactory {
						return newHostChatDriver(chattransport.Capabilities{Resume: true}).factory()
					})
					_, err = h.Sessions().Launch(t.Context(), l)
					restore()
					if err != nil {
						t.Fatal(err)
					}
					h.end()
					h = serveTestHost(t, root)
					known := h.Sessions().Conversations()
					if len(known) != 1 {
						t.Fatalf("the new host knows %+v", known)
					}
					start, err = h.Sessions().StartAgain(known[0])
				}
				if err != nil {
					t.Fatal(err)
				}
				started := false
				d, err := start.Driver(chattransport.DriverOptions{Generation: 2, Runner: &startRunner{look: func(dir string, args, env []string) {
					started = true
					if realDir(dir) != realDir(folder) {
						t.Errorf("it works in %s, want %s", dir, folder)
					}
					has := func(name string) bool {
						return slices.ContainsFunc(env, func(e string) bool { return strings.HasPrefix(e, name+"=") && len(e) > len(name)+1 })
					}
					if !has("PATH") || !has("HOME") {
						t.Errorf("it starts without PATH or HOME: %q", env)
					}
					ruled := false
					switch provider {
					case "claude":
						if !directConnections { // they go with the session, see TestClaudeSettingsForACP
							ruled = has("CLAUDE_CODE_EXECUTABLE")
							break
						}
						at := slices.Index(args, "--settings")
						ruled = at >= 0 && strings.Contains(args[at+1], `"deny"`) && strings.Contains(args[at+1], "sudo")
					case "codex":
						ruled = held != "" && realDir(held) == realDir(folder)
					case "agy":
						ruled = IsAgyGuardFile(filepath.Join(folder, ".agents", "hooks.json")) && slices.Contains(env, AgyGuardRoleVar+"="+string(HostRoleSession))
					case "opencode":
						ruled = slices.ContainsFunc(env, func(e string) bool {
							return strings.HasPrefix(e, "OPENCODE_") && strings.Contains(e, "sudo") && strings.Contains(e, "deny")
						})
					}
					if !ruled {
						t.Errorf("it starts without the rules: %q", args)
					}
				}}})
				if err != nil {
					t.Fatal(err)
				}
				defer d.Close()
				if err := d.Start(t.Context(), start.Session); !errors.Is(err, errNotStarted) || !started {
					t.Errorf("started %v: %v", started, err)
				}
			})
		}
	}
}

// Two conversations with agy in one folder share the hooks file. The last one to
// end takes it away.
func TestAgyConversationsShareTheHooksFile(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, ".agents", "hooks.json")
	first, err := holdAgyGuard(t.Context(), root, root)
	if err != nil {
		t.Fatal(err)
	}
	second, err := holdAgyGuard(t.Context(), root, root)
	if err != nil {
		t.Fatal(err)
	}
	first()
	first() // a second end of the same conversation counts once
	SweepAgyGuard(root)
	if !IsAgyGuardFile(file) {
		t.Fatal("the second conversation lost its guard")
	}
	second()
	if _, err := os.Stat(filepath.Dir(file)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the last one left the file behind: %v", err)
	}
}

func TestHooksFileOfACrashedMarshalIsSwept(t *testing.T) {
	gone := exec.Command("true")
	if err := gone.Run(); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		pid    int
		remain bool
	}{"its Marshal is gone": {gone.Process.Pid, false}, "its Marshal runs": {os.Getppid(), true}} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			file := filepath.Join(root, ".agents", "hooks.json")
			release, err := holdAgyGuard(t.Context(), root, root)
			if err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			release()
			// The same file, written by another Marshal.
			at := strings.LastIndex(string(data), "--owner-pid ")
			_, rest, ok := strings.Cut(string(data)[at+len("--owner-pid "):], " ")
			if at < 0 || !ok {
				t.Fatalf("the file names no Marshal: %s", data)
			}
			other := string(data)[:at] + "--owner-pid " + strconv.Itoa(c.pid) + " " + rest
			if err := errors.Join(os.MkdirAll(filepath.Dir(file), 0o755), os.WriteFile(file, []byte(other), 0o600)); err != nil {
				t.Fatal(err)
			}
			if !IsAgyGuardFile(file) {
				t.Fatalf("not a hooks file of Marshal's: %s", other)
			}
			SweepAgyGuard(root)
			if IsAgyGuardFile(file) != c.remain {
				t.Errorf("the file remains %v, want %v", !c.remain, c.remain)
			}
		})
	}
}

// The owner's configuration goes over the one of the whole computer, setting by
// setting, and folders count from the file that names them.
func TestCodexConfigurationInTwoLayers(t *testing.T) {
	var own codexOwn
	for _, layer := range []struct{ dir, text string }{
		{"/etc/codex", "sandbox_mode = \"danger-full-access\"\napproval_policy = \"never\"\n[projects.\"/a\"]\ntrust_level = \"untrusted\"\n[sandbox_workspace_write]\nnetwork_access = true\nexclude_slash_tmp = true\nwritable_roots = [\"shared\"]\n"},
		{"/home/o/.codex", "sandbox_mode = \"read-only\"\n[projects.\"/b\"]\ntrust_level = \"trusted\"\n[sandbox_workspace_write]\nnetwork_access = false\nwritable_roots = [\"mine\"]\n"},
	} {
		config, err := codexconfig.Parse(layer.text)
		if err != nil {
			t.Fatal(err)
		}
		if err := own.add(config, layer.dir); err != nil {
			t.Fatal(err)
		}
	}
	if own.mode != "read-only" || own.approval != `"never"` || own.network || !own.noSlashTmp || own.noTmpdir {
		t.Errorf("%+v", own)
	}
	if !own.trusts || !slices.Equal(own.untrusted, []string{"/a"}) || !slices.Equal(own.roots, []string{"/home/o/.codex/mine"}) {
		t.Errorf("projects and folders: %+v", own)
	}
}

// The journal fails at the moment the provider is started again. Nothing starts
// unrecorded, and once the journal works, the start goes through without
// another word of the owner.
func TestJournalFailsWhileAProviderIsStartedAgain(t *testing.T) {
	hostTestHome(t)
	h := serveTestHost(t, diffTestRepo(t))
	chat := startHostChat(t, h, "chat", chattransport.Capabilities{Resume: true})
	chat.turn("one", "answer one")
	chat.driver.script.Fail(sessiontest.StepOutput, sessiontest.Crash)
	chat.driver.Say("lost")
	chat.until("the process ends", func() bool { return !chat.State().Running })
	s := h.Sessions()
	s.mu.Lock()
	working := s.journal
	s.journal = nil
	s.mu.Unlock()
	chat.allowResume() // as an action of the owner does
	_, failed := chat.ensureRunning()
	s.mu.Lock()
	s.journal = working
	s.mu.Unlock()
	if !errors.Is(failed, os.ErrClosed) {
		t.Fatalf("the journal did not fail: %v", failed)
	}
	if len(chat.driver.script.Launches()) != 1 {
		t.Fatalf("a provider was started that nobody recorded: %q", chat.driver.script.Launches())
	}
	// Nothing was started, so what the owner asked for still counts.
	chat.until("the provider starts again", func() bool {
		_, err := chat.ensureRunning()
		return err == nil
	})
	if n := len(chat.driver.script.Launches()); n != 2 {
		t.Errorf("%d starts, want 2", n)
	}
	chat.turn("two", "answer two")
	chat.receivedAre("one", "two")
}
