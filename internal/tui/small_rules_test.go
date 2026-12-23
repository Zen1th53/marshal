package tui

import (
	"context"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/adapter/codex"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/hostwatch"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/redaction"
	"github.com/Zen1th53/marshal/internal/statepath"
)

// diskReading is a reading of a disk of 1000 GB; with none free it has no disk.
func diskReading(free uint64, at time.Time) hostwatch.Sample {
	if free == 0 {
		return hostwatch.Sample{At: at}
	}
	return hostwatch.Sample{At: at, DiskMounts: []hostwatch.DiskMountUsage{{MountPoint: "/", Known: true, TotalBytes: 1000e9, FreeBytes: free}}}
}

// A low-disk period begins under the limit and ends at twice the limit. In
// between, and without a reading, it stays what it was.
func TestLowDiskPeriodHasTwoMarks(t *testing.T) {
	w := NewWorkspace(nil, "project", "session")
	if now, total := w.diskPeriodNow(diskLow); now != diskLow || total != 0 {
		t.Fatalf("without a watcher: %v, %d", now, total)
	}
	policy := hostwatch.Policy{DiskFreeThresholdGB: 20}
	for _, step := range []struct {
		free      uint64
		was, want diskPeriod
	}{
		{20e9 - 1, diskFine, diskLow}, {20e9 - 1, diskUnknown, diskLow},
		{20e9, diskLow, diskLow}, {20e9, diskFine, diskFine}, {40e9 - 1, diskLow, diskLow}, {40e9 - 1, diskUnknown, diskUnknown},
		{40e9, diskLow, diskFine}, {0, diskLow, diskLow}, {0, diskFine, diskFine},
	} {
		h := newHostWatcher(nil)
		h.policy = policy
		h.ring.Push(diskReading(step.free, time.Now()))
		w.hostWatch.Store(h)
		if now, _ := w.diskPeriodNow(step.was); now != step.want {
			t.Errorf("%d bytes free after %v: %v, want %v", step.free, step.was, now, step.want)
		}
	}
	h := newHostWatcher(nil)
	h.policy = policy
	h.ring.Push(diskReading(1, time.Now().Add(-2*hostPolicyWindow)))
	w.hostWatch.Store(h)
	if now, _ := w.diskPeriodNow(diskFine); now != diskFine {
		t.Error("an old reading began a period")
	}
}

// Old worker records are offered against a full disk only when they lie on it.
func TestWorkerRecordsOnAnotherDisk(t *testing.T) {
	_, runtime := realControlWorkspace(t, "SESSION-records-disk")
	var disk syscall.Statfs_t
	if err := syscall.Statfs(filepath.Join(runtime.ProjectRoot(), statepath.DirName), &disk); err != nil {
		t.Fatal(err)
	}
	total := disk.Blocks * uint64(disk.Bsize)
	if !runtime.WorkerRecordsOnDisk(total) || runtime.WorkerRecordsOnDisk(total+1) {
		t.Errorf("on their own disk %v, on another one %v", runtime.WorkerRecordsOnDisk(total), runtime.WorkerRecordsOnDisk(total+1))
	}
}

func TestTerminalsThatShowNotices(t *testing.T) {
	for _, c := range []struct {
		env  string
		want bool
	}{
		{"TERM_PROGRAM=iTerm.app", true}, {"TERM_PROGRAM=WezTerm", true}, {"TERM_PROGRAM=ghostty", true}, {"TERM_PROGRAM=WarpTerminal", true},
		{"TERM=xterm-kitty", true}, {"TERM=xterm-ghostty", true},
		{"", false}, {"TERM=xterm-256color", false}, {"TERM_PROGRAM=Apple_Terminal", false}, {"TERM_PROGRAM=vscode", false},
		{"TERM_PROGRAM=ghostty TMUX=synthetic", false}, {"TERM_PROGRAM=WezTerm STY=synthetic", false}, {"TERM=xterm-kitty ZELLIJ=0", false},
		{"TERM_PROGRAM=ghostty TERM=tmux-256color", false}, {"TERM_PROGRAM=ghostty TERM=screen", false},
	} {
		env := map[string]string{}
		for _, pair := range strings.Fields(c.env) {
			name, value, _ := strings.Cut(pair, "=")
			env[name] = value
		}
		if got := showsNotices(func(name string) string { return env[name] }); got != c.want {
			t.Errorf("%q: %v, want %v", c.env, got, c.want)
		}
	}
}

// What needs no notice: a question that stands beside a finished run, and the
// offers that can wait for ever.
func TestOffersGiveNoNotice(t *testing.T) {
	for kind, want := range map[string]int{"ask": 1, "next": 0, "old-workers": 0, "imported-memories": 0} {
		b := vm.Board{Now: time.Unix(100, 0), Decision: &vm.Decision{Kind: kind, Title: "synthetic"}}
		b.Inbox = vm.Inbox{Count: 1, Lines: []string{"synthetic"}, Refs: []string{"a"}}
		if n, _ := newDecisions(b); n != want {
			t.Errorf("%s: %d, want %d", kind, n, want)
		}
	}
}

func TestLeavingSaysWhetherWorkGoesOn(t *testing.T) {
	for _, c := range []struct {
		name                    string
		guest, working, unknown bool
		say, back               string
	}{
		{"", false, false, false, "Marshal is closed. Nothing goes on in the background.", "Run marshal in this folder to come back."},
		{"Fix the menu", false, false, false, "Marshal is closed. Nothing goes on in the background.", "Run marshal in this folder to continue it."},
		{"Fix the menu", true, false, false, "You left Marshal. Nothing was stopped, and no work is running.", "Run marshal in this folder to continue it."},
		{"", true, true, false, "You left Marshal. Nothing was stopped: running work goes on in the background.", "Run marshal in this folder to come back."},
		{"", true, false, true, "You left Marshal. Nothing was stopped: running work goes on in the background.", "Run marshal in this folder to come back."},
	} {
		want := c.say + "\n" + c.back
		if c.name != "" {
			want = "Conversation: " + c.name + "\n" + want
		}
		if got := leavingText(c.name, c.guest, c.working, c.unknown); got != want {
			t.Errorf("%+v:\n%s", c, got)
		}
	}
}

// listedHost is a host that lists these conversations.
type listedHost struct {
	control.Client
	sessions []control.SessionEntry
	err      error
}

func (h *listedHost) SessionOperation(context.Context, control.SessionCommand) (control.SessionReply, error) {
	return control.SessionReply{Sessions: &control.SessionList{Sessions: h.sessions}}, h.err
}

// The name of the conversation stays in the terminal after Marshal, so it is
// masked. Without an answer of the host nothing is named.
func TestLeavingNameIsMasked(t *testing.T) {
	const private = "someone@example.com"
	if strings.Contains(redaction.Private(private), private) {
		t.Fatal("the sample is not masked by itself")
	}
	w, _ := receiptTestWorkspace(t, "leaving-name")
	if name := w.conversationName(t.Context()); name != "" {
		t.Fatalf("no conversation is named %q", name)
	}
	if err := saveChatBinding(w.providerRoot(), chatBinding{Conversation: "own"}); err != nil {
		t.Fatal(err)
	}
	w.executionClient = &listedHost{sessions: []control.SessionEntry{{Session: "other", Title: "Another one"}, {Session: "own", Title: "Write to " + private}}}
	name := w.conversationName(t.Context())
	if !strings.HasPrefix(name, "Write to ") || strings.Contains(name, private) {
		t.Errorf("the name is %q", name)
	}
	w.executionClient = &listedHost{err: model.ErrUnavailable}
	if name := w.conversationName(t.Context()); name != "" {
		t.Errorf("without an answer it is named %q", name)
	}
}

func TestCodexDoctorLineCountsWhatItCannotName(t *testing.T) {
	for _, c := range []struct {
		report codex.DoctorReport
		want   string
	}{
		{codex.DoctorReport{OverallStatus: "ok"}, "Codex doctor: ok, no checks reported."},
		{codex.DoctorReport{OverallStatus: "ok", CheckCount: 9}, "Codex doctor: 9 checks, none needs attention."},
		{codex.DoctorReport{OverallStatus: "fail", CheckCount: 9}, "Codex doctor: fail; none of its 9 checks says why."},
		{codex.DoctorReport{OverallStatus: "fail", CheckCount: 9, NeedAttention: 1, Attention: []string{"auth"}}, "Codex doctor: 1 of 9 needs attention: auth"},
		{codex.DoctorReport{OverallStatus: "fail", CheckCount: 9, NeedAttention: 2, OtherAttention: 2}, "Codex doctor: 2 of 9 need attention; Marshal does not know their names."},
		{codex.DoctorReport{OverallStatus: "fail", CheckCount: 9, NeedAttention: 3, Attention: []string{"auth", "disk"}, OtherAttention: 1}, "Codex doctor: 3 of 9 need attention: auth, disk, and 1 Marshal does not know"},
	} {
		if got := codexDoctorLine(c.report); got != c.want {
			t.Errorf("%+v: %q, want %q", c.report, got, c.want)
		}
	}
}
