package tui

import (
	"reflect"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/permission"
	boardmodel "github.com/Zen1th53/marshal/internal/tui/board/model"
	"github.com/Zen1th53/marshal/internal/webboard"
)

func TestConsoleCoreCopyNoticeParity(t *testing.T) {
	v := boardVisual{theme: NewTheme(ThemeDefault, true, true)}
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
				lines := v.coreCopyNotice(c.Status, cols)
				if cols == 80 && len(lines) > 1 || tc.want == "" && len(lines) != 0 {
					t.Fatalf("unexpected status rows: %q", lines)
				}
				for _, line := range lines {
					if VisibleLen(line) > cols {
						t.Fatalf("status overflows %d columns: %q", cols, line)
					}
				}
				if got := StripANSI(strings.Join(lines, " ")); got != tc.want {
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
