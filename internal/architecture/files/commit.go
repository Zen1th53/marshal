package files

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

// Commit lists the files of the folder as they are at a commit. Paths are
// relative to the folder, also when the repository begins above it.
func Commit(ctx context.Context, folder, commit string) (*Tree, error) {
	id, err := git(ctx, folder, "rev-parse", "--verify", "--quiet", "--end-of-options", commit+"^{commit}")
	if err != nil {
		if ctx.Err() != nil || errors.Is(err, exec.ErrNotFound) {
			return nil, err
		}
		return nil, fmt.Errorf("there is no commit %q in this project", commit)
	}
	out, err := git(ctx, folder, "ls-tree", "-r", "-z", "-l", strings.TrimSpace(string(id)))
	if err != nil {
		return nil, err
	}
	blobs := map[string]string{}
	t := &Tree{}
	for record := range strings.SplitSeq(string(out), "\x00") {
		about, p, ok := strings.Cut(record, "\t")
		f := strings.Fields(about) // mode, type, id, size
		if !ok || len(f) != 4 || f[1] != "blob" || f[0] == "120000" || Hidden(p) {
			continue
		}
		size, _ := strconv.ParseInt(f[3], 10, 64)
		blobs[p] = f[2]
		t.Files = append(t.Files, File{Path: p, Size: size, Source: isSource(p)})
	}
	t.each = func(ctx context.Context, paths []string, visit func(string, []byte, string)) error {
		return readBlobs(ctx, folder, blobs, paths, visit)
	}
	return t, nil
}

// readBlobs reads all files with one Git process.
func readBlobs(ctx context.Context, folder string, blobs map[string]string, paths []string, visit func(string, []byte, string)) error {
	var known []string
	var asked strings.Builder
	for _, p := range paths {
		if blobs[p] == "" {
			visit(p, nil, p+" does not exist at this commit")
			continue
		}
		known = append(known, p)
		asked.WriteString(blobs[p] + "\n")
	}
	if len(known) == 0 {
		return nil
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := gitCommand(ctx, folder, "cat-file", "--batch")
	cmd.Stdin = strings.NewReader(asked.String())
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	readErr := func() error {
		r := bufio.NewReader(pipe)
		for _, p := range known {
			line, err := r.ReadString('\n')
			f := strings.Fields(line)
			if err != nil || len(f) != 3 {
				return fmt.Errorf("Git could not read %s", p)
			}
			size, err := strconv.ParseInt(f[2], 10, 64)
			if err != nil {
				return fmt.Errorf("Git could not read %s", p)
			}
			if size > MaxBytes {
				if _, err := io.CopyN(io.Discard, r, size+1); err != nil {
					return err
				}
				visit(p, nil, fmt.Sprintf("%s is larger than %d MB", p, MaxBytes>>20))
				continue
			}
			data := make([]byte, size+1) // and the line break after it
			if _, err := io.ReadFull(r, data); err != nil {
				return err
			}
			visit(p, data[:size], "")
		}
		return nil
	}()
	if readErr != nil {
		cancel()
	}
	waitErr := cmd.Wait()
	if readErr != nil {
		return readErr
	}
	return waitErr
}

func gitCommand(ctx context.Context, folder string, args ...string) *exec.Cmd {
	// fsmonitor may name a program of the project; it is not started.
	cmd := exec.CommandContext(ctx, "git", append([]string{"--no-pager", "-C", folder, "-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false"}, args...)...)
	for _, v := range os.Environ() {
		if !strings.HasPrefix(v, "GIT_") {
			cmd.Env = append(cmd.Env, v)
		}
	}
	// Even a blob read can otherwise fetch a missing object in a partial clone.
	cmd.Env = append(cmd.Env, "GIT_NO_LAZY_FETCH=1", "GIT_ALLOW_PROTOCOL=", "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0", "LC_ALL=C")
	return cmd
}

func git(ctx context.Context, folder string, args ...string) ([]byte, error) {
	cmd := gitCommand(ctx, folder, args...)
	var problem bytes.Buffer
	cmd.Stderr = &problem
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		if text := strings.TrimSpace(problem.String()); text != "" {
			return nil, fmt.Errorf("Git could not read the project: %s", text)
		}
		return nil, err
	}
	return out, nil
}
