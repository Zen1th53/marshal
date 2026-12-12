package worktree

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/Zen1th53/marshal/internal/hostgit"
)

func unmergedFileNames(ctx context.Context, path string) ([]string, error) {
	output, err := new(Manager).git(ctx, path, "ls-files", "--unmerged", "-z")
	if err != nil {
		return nil, err
	}
	var files []string
	for entry := range strings.SplitSeq(strings.TrimSuffix(output, "\x00"), "\x00") {
		if _, file, ok := strings.Cut(entry, "\t"); ok {
			files = append(files, file)
		}
	}
	return slices.Compact(files), nil
}

// ConflictBrief lists paths relative to the worker's checkout.
func ConflictBrief(ctx context.Context, path string) (string, error) {
	files, err := unmergedFileNames(ctx, path)
	if err != nil || len(files) == 0 {
		return "", err
	}
	return "MERGE CONFLICT TO RESOLVE FIRST\nResolve these Git conflicts and stage each resolution with git add -- <path> before handing in:\n- " +
		strings.Join(quotedFileNames(files), "\n- ") + "\n\n", nil
}

// CheckHandInConflicts runs before the normal hand-in staging step. Git's
// unmerged entries can be staged once their working files have been resolved.
func CheckHandInConflicts(ctx context.Context, path string) error {
	files, err := unmergedFileNames(ctx, path)
	if err != nil || len(files) == 0 {
		return err
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return err
	}
	defer root.Close()
	cmd, err := hostgit.Command(ctx, path, "check-attr", "-z", "--stdin", "conflict-marker-size")
	if err != nil {
		return err
	}
	cmd.Stdin = strings.NewReader(strings.Join(files, "\x00") + "\x00")
	output, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("read Git conflict marker sizes: %w", err)
	}
	attrs := strings.Split(string(output), "\x00")
	var blocked []string
	for i, file := range files {
		if err := ctx.Err(); err != nil {
			return err
		}
		if 3*i+2 >= len(attrs) || attrs[3*i] != file {
			return errors.New("unexpected Git conflict marker attributes")
		}
		size, err := strconv.Atoi(attrs[3*i+2])
		if err != nil || size <= 0 {
			size = 7
		}
		marked, err := fileHasConflictMarkers(root, file, size)
		if err != nil {
			return fmt.Errorf("inspect conflicted path %q: %w", file, err)
		}
		if marked {
			blocked = append(blocked, file)
		}
	}
	if len(blocked) > 0 {
		return fmt.Errorf("resolve remaining conflict markers in %s before handing in", strings.Join(quotedFileNames(blocked), ", "))
	}
	return nil
}

func quotedFileNames(files []string) []string {
	quoted := make([]string, 0, len(files))
	for _, file := range files {
		quoted = append(quoted, strconv.Quote(file))
	}
	return quoted
}

func fileHasConflictMarkers(root *os.Root, path string, size int) (bool, error) {
	info, err := root.Lstat(path)
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
		return false, nil // A resolution may delete the path.
	}
	if err != nil {
		return false, err
	}
	if info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return false, nil // Git stages directory entries or link text.
	}
	if !info.Mode().IsRegular() {
		return false, errors.New("expected a regular file")
	}
	file, err := root.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return false, err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil {
		return false, err
	}
	if !os.SameFile(info, opened) {
		return false, errors.New("file changed during conflict inspection")
	}
	return scanConflictMarkers(bufio.NewReader(file), size)
}

func scanConflictMarkers(reader *bufio.Reader, size int) (bool, error) {
	for {
		first, err := reader.ReadByte()
		if err != nil {
			return false, markerReadError(err)
		}
		last := first
		if strings.ContainsRune("<=>|", rune(first)) {
			count := 1
			for last == first {
				last, err = reader.ReadByte()
				if err != nil {
					return count == size && errors.Is(err, io.EOF), markerReadError(err)
				}
				if last == first {
					count++
				}
			}
			if count == size && strings.ContainsRune(" \t\n\v\f\r", rune(last)) {
				return true, nil
			}
		}
		if last != '\n' {
			if err := skipConflictLine(reader); err != nil {
				return false, markerReadError(err)
			}
		}
	}
}

func skipConflictLine(reader *bufio.Reader) error {
	for {
		_, err := reader.ReadSlice('\n')
		if !errors.Is(err, bufio.ErrBufferFull) {
			return err
		}
	}
}

func markerReadError(err error) error {
	if errors.Is(err, io.EOF) {
		return nil
	}
	return err
}
