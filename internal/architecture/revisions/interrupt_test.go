//go:build external

package revisions

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"testing"
)

func TestInterruptedPublication(t *testing.T) {
	const key = "MAP_TEST_CHILD_DIR"
	if folder := os.Getenv(key); folder != "" {
		book := In(folder)
		err := book.write(book.file(2, ".json"), func(w io.Writer) error {
			if _, err := io.WriteString(w, `{"number":2,`); err != nil {
				return err
			}
			os.Exit(23) // leave the partial write without running any cleanup
			return nil
		})
		t.Fatal(err)
	}
	dir := t.TempDir()
	book := In(dir)
	first, err := book.Save(Map{Title: "First"}, 0, "", By{})
	if err != nil {
		t.Fatal(err)
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	child := exec.CommandContext(t.Context(), executable, "-test.run=^TestInterruptedPublication$")
	child.Env = append(os.Environ(), key+"="+dir)
	var exit *exec.ExitError
	if err := child.Run(); !errors.As(err, &exit) || exit.ExitCode() != 23 {
		t.Fatal(err)
	}
	again := In(dir)
	if got, err := again.Newest(false); err != nil || got.Digest != first.Digest {
		t.Fatal(got, err)
	}
	if next, err := again.Save(Map{Title: "Next"}, 1, "", By{}); err != nil || next.Number != 2 {
		t.Fatal(next, err)
	}
}
