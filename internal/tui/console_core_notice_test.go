//go:build linux

package tui

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/doctor"
	"github.com/Zen1th53/marshal/internal/permission"
	"github.com/Zen1th53/marshal/internal/tui/board/console"
	boardmodel "github.com/Zen1th53/marshal/internal/tui/board/model"
	"github.com/Zen1th53/marshal/internal/webboard"
)

func TestConsoleCoreCopyNoticeParity(t *testing.T) {
	w := &Workspace{}
	for _, tc := range []struct {
		name string
		file *vm.CoreCopy
		want string
	}{
		{"absent", nil, ""},
		{"unknown", new(vm.CoreCopy("OTHER.yaml")), ""},
		{"skill", new(vm.CoreCopy("skills/custom/SKILL.md")), ""},
		{"nested", new(vm.CoreCopy("skills/CAPABILITIES.yaml")), ""},
		{"capabilities", new(vm.CoreCapabilities), "CAPABILITIES.yaml was changed outside Marshal; Marshal uses its own copy"},
		{"pack", new(vm.CorePackVersion), "PACK-VERSION.yaml was changed outside Marshal; Marshal uses its own copy"},
		{"runtime", new(vm.CoreRuntimeVersion), "RUNTIME-VERSION.yaml was changed outside Marshal; Marshal uses its own copy"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pending := inboxDecision(boardmodel.NewInboxItem(permission.Request{Kind: "read", Object: "file"}))
			b := vm.Board{
				Top:    vm.TopBar{WorkMode: "manual", State: "YOUR TURN", Inbox: 2},
				Screen: vm.ScreenDecision, Inbox: vm.Inbox{Count: 2},
				Decision: &pending.card,
			}
			before := webboard.FromBoard(b)
			b.Home.ChangedCoreCopy = tc.file
			c := vm.ProjectConsole(b)
			if c.Run != vm.RunNeedsYou || c.Attention == nil || c.Attention.Kind != vm.AttentionDecision ||
				c.Attention.Remaining == nil || *c.Attention.Remaining != 1 {
				t.Fatalf("lost pending decision: %+v", c.Attention)
			}
			f := webboard.FromBoard(b)
			if f.Console == nil || f.Console.Status.CoreCopyNotice != tc.want {
				t.Fatalf("unexpected Web status: %+v", f.Console)
			}
			for _, cols := range []int{80, 40} {
				lines := w.hostWarningRows(console.ThreadView{Cols: cols, Rows: 20}, b)
				if cols == 80 && len(lines) > 2 || tc.want == "" && len(lines) != 0 {
					t.Fatalf("unexpected status rows: %q", lines)
				}
				for _, line := range lines {
					if VisibleLen(line) > cols {
						t.Fatalf("status overflows %d columns: %q", cols, line)
					}
				}
				got := strings.TrimPrefix(strings.Join(strings.Fields(StripANSI(strings.Join(lines, " "))), " "), "· ")
				if got != strings.Replace(tc.want, "; ", ". ", 1) {
					t.Fatalf("terminal %q, Web %q", got, f.Console.Status.CoreCopyNotice)
				}
			}
			f.Console.Status.CoreCopyNotice = ""
			if !reflect.DeepEqual(f, before) {
				t.Fatal("notice changed other frame data")
			}
		})
	}
}

// The check at opening and every later one say what the project's files are now.
func TestLaunchCheckNamesAChangedCoreCopy(t *testing.T) {
	root := newLaunchRepo(t)
	orig := launchDoctor
	launchDoctor = func(context.Context, string, doctor.Options) doctor.Report { return passReport() }
	defer func() { launchDoctor = orig }()
	w := &Workspace{workDir: root}
	check := func() string {
		w.runLaunchCheck(t.Context())
		var b vm.Board
		w.collectV2Cards(&b)
		return b.Home.ChangedCoreCopy.Notice()
	}
	if got := check(); got != "" {
		t.Fatalf("no file, but %q", got)
	}
	file := filepath.Join(root, "CAPABILITIES.yaml")
	if err := os.WriteFile(file, []byte("changed: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := check(); !strings.HasPrefix(got, "CAPABILITIES.yaml was changed outside Marshal") {
		t.Fatalf("the changed file is not named: %q", got)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if got := check(); got != "" {
		t.Fatalf("the note stays: %q", got)
	}
}
