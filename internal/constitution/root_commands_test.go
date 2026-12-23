package constitution_test

import (
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/constitution"
	"github.com/Zen1th53/marshal/internal/marshal"
)

// The Marshal is told, in both work modes, to refuse commands run as root and
// to say the sentence the Board shows.
func TestProtocolsRefuseRootCommands(t *testing.T) {
	for name, load := range map[string]func() (string, error){"auto": constitution.MarshalProtocol, "manual": constitution.ManualPlanningProtocol} {
		text, err := load()
		if err != nil {
			t.Fatal(err)
		}
		text = strings.Join(strings.Fields(text), " ")
		if !strings.Contains(text, "Never run a command as root (sudo, sudoedit, doas, su, pkexec, run0)") || !strings.Contains(text, marshal.RootCommandRefusal) {
			t.Errorf("%s protocol does not refuse commands run as root", name)
		}
	}
}
