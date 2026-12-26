package history

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNewestFirstAndNeverLong(t *testing.T) {
	folder := t.TempDir()
	if Last(folder) != nil {
		t.Error("entries before the first one")
	}
	for i := range 100 {
		e := Entry{Time: time.Unix(int64(i+1), 0), About: fmt.Sprint(i), Sentence: strings.Repeat("x", 2000)}
		if err := Add(folder, e); err != nil {
			t.Fatal(err)
		}
	}
	file := filepath.Join(folder, name)
	info, err := os.Stat(file)
	if err != nil || info.Size() > maxFile+4096 || info.Mode().Perm() != 0o600 {
		t.Errorf("%v, %v", info, err)
	}
	damaged, _ := os.OpenFile(file, os.O_APPEND|os.O_WRONLY, 0)
	damaged.WriteString("{\"time\": half a line\n")
	damaged.Close()
	all := Last(folder)
	if len(all) != most || all[0].About != "99" || all[most-1].About != "80" {
		t.Errorf("%d entries, the first is %q", len(all), all[0].About)
	}
}
