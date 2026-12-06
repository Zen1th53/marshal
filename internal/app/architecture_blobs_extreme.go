//go:build !governed

package app

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/Zen1th53/marshal/internal/hostgit"
)

// architectureBlobs is what one read of files at a commit found.
type architectureBlobs struct {
	// Texts are the files read whole.
	Texts map[string]string
	// Unread are files that exist at the commit but were not read: larger
	// than the byte limit, not a regular file, or a name that cannot be
	// asked for. A file absent at the commit is in neither map.
	Unread map[string]string
}

// readArchitectureBlobs reads files at commit with one git cat-file process,
// streaming its output: a blob over limit is skipped as it arrives and never
// held in memory. Anything else that fails is an error, never a file read
// as empty.
func readArchitectureBlobs(ctx context.Context, dir, commit string, files []string, limit int64) (architectureBlobs, error) {
	out := architectureBlobs{Texts: map[string]string{}, Unread: map[string]string{}}
	var input strings.Builder
	named := make([]string, 0, len(files))
	for _, f := range files {
		// A name with a line break cannot be asked for on a line of its
		// own; it stays unread instead of shifting every later reply.
		if strings.ContainsAny(f, "\r\n") {
			out.Unread[f] = "its name has a line break"
			continue
		}
		named = append(named, f)
	}
	if len(named) == 0 {
		return out, nil
	}
	// cat-file answers a symbolic link with its target's name as a blob, and
	// that text is not the source it points to; ls-tree names each entry's
	// mode, so a link or a submodule is unread, never read as a file.
	modes, err := architectureEntryModes(ctx, dir, commit, named)
	if err != nil {
		return out, err
	}
	asked := make([]string, 0, len(named))
	for _, f := range named {
		if mode := modes[f]; mode == "120000" || mode == "160000" {
			out.Unread[f] = "not a regular file"
			continue
		}
		asked = append(asked, f)
		input.WriteString(commit + ":" + f + "\n")
	}
	if len(asked) == 0 {
		return out, nil
	}
	cmd, err := hostgit.Command(ctx, dir, "cat-file", "--batch")
	if err != nil {
		return out, err
	}
	cmd.Stdin = strings.NewReader(input.String())
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return out, err
	}
	if err := cmd.Start(); err != nil {
		return out, err
	}
	readErr := func() error {
		r := bufio.NewReaderSize(pipe, 64<<10)
		for _, f := range asked {
			line, err := r.ReadString('\n')
			if err != nil {
				return fmt.Errorf("git cat-file ended before %s", f)
			}
			line = strings.TrimSuffix(line, "\n")
			if strings.HasSuffix(line, " missing") || strings.HasSuffix(line, " ambiguous") {
				continue
			}
			header := strings.Fields(line)
			if len(header) != 3 {
				return fmt.Errorf("git cat-file: unexpected reply for %s: %s", f, line)
			}
			size, err := strconv.ParseInt(header[2], 10, 64)
			if err != nil || size < 0 {
				return fmt.Errorf("git cat-file: bad size for %s", f)
			}
			if header[1] != "blob" || size > limit {
				if _, err := io.CopyN(io.Discard, r, size+1); err != nil {
					return fmt.Errorf("git cat-file: short object for %s", f)
				}
				if header[1] != "blob" {
					out.Unread[f] = "not a regular file"
				} else {
					out.Unread[f] = fmt.Sprintf("larger than %d KiB", limit>>10)
				}
				continue
			}
			body := make([]byte, size+1)
			if _, err := io.ReadFull(r, body); err != nil {
				return fmt.Errorf("git cat-file: short object for %s", f)
			}
			out.Texts[f] = string(body[:size])
		}
		return nil
	}()
	if readErr != nil {
		_, _ = io.Copy(io.Discard, pipe)
	}
	waitErr := cmd.Wait()
	if readErr != nil {
		return out, readErr
	}
	if waitErr != nil {
		return out, fmt.Errorf("%w: %s", waitErr, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

// architectureEntryModesBatch bounds how many paths one ls-tree is given.
const architectureEntryModesBatch = 256

// architectureEntryModes maps each of files that exists at commit to its
// tree mode ("100644", "120000" for a link, "160000" for a submodule). The
// paths are literal: a name with "*" or ":" matches only itself.
func architectureEntryModes(ctx context.Context, dir, commit string, files []string) (map[string]string, error) {
	modes := map[string]string{}
	for start := 0; start < len(files); start += architectureEntryModesBatch {
		args := append([]string{"--literal-pathspecs", "ls-tree", "-z", "--full-tree", commit, "--"}, files[start:min(start+architectureEntryModesBatch, len(files))]...)
		listing, err := gitMarshalStdout(ctx, dir, args...)
		if err != nil {
			return nil, fmt.Errorf("architecture: cannot list file modes at %s: %w", commit, err)
		}
		for _, entry := range strings.Split(listing, "\x00") {
			meta, name, ok := strings.Cut(entry, "\t")
			if fields := strings.Fields(meta); ok && len(fields) == 3 {
				modes[name] = fields[0]
			}
		}
	}
	return modes, nil
}
