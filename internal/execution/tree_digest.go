package execution

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"syscall"
)

type WorkspaceFileChanged struct{ Path string }

func (e *WorkspaceFileChanged) Error() string {
	return fmt.Sprintf("workspace file %q changed while it was being read", e.Path)
}

// WorkspaceTreeDigest binds verification to dirty and untracked source files.
// Large files are bound by metadata. Git workspaces exclude ignored untracked
// files. Symlinks are hashed as links.
func WorkspaceTreeDigest(root string) (string, error) {
	return WorkspaceTreeDigestContext(context.Background(), root)
}

// WorkspaceTreeDigestContext runs only when a function needs the digest
// (delivery verification, dispatch, an on-demand context read), never at
// launch or on the Board's paint path. A progress callback attached with
// WithDigestProgress sees each file as it is bound; cancelling ctx stops it.
func WorkspaceTreeDigestContext(ctx context.Context, root string) (string, error) {
	return workspaceTreeDigest(ctx, root, defaultWorkspaceLimits)
}

// DigestProgress receives how many of the listed files a digest pass has
// bound so far. A pass that continues after the time limit starts again at
// zero; cached files are bound without being read, so it advances quickly.
// It is called on the digest's goroutine and should return promptly.
type DigestProgress func(done, total int)

type digestProgressKey struct{}

// WithDigestProgress attaches an optional progress callback to digests run
// with the returned context. A nil callback leaves ctx unchanged.
func WithDigestProgress(ctx context.Context, progress DigestProgress) context.Context {
	if progress == nil {
		return ctx
	}
	return context.WithValue(ctx, digestProgressKey{}, progress)
}

func digestProgressFrom(ctx context.Context) DigestProgress {
	progress, _ := ctx.Value(digestProgressKey{}).(DigestProgress)
	return progress
}

// treeDigestFormat names the digest layout. A regular file is bound by the
// SHA-256 of its bytes, so a file whose identity and timestamps are unchanged
// since Marshal last read it need not be read again (see digestCache).
const treeDigestFormat = "marshal.workspace-tree.v2"

// digestFileRead, when set by a test, sees every file the digest read
// instead of taking its hash from the cache.
var digestFileRead func(rel string)

// maxDigestPasses bounds how many time-limited passes one digest makes.
const maxDigestPasses = 30

// workspaceTreeDigest reads the tree in passes of workspaceScanTime. A
// first read of a new worktree, or a read on a loaded machine, may need
// longer than one pass: the hashes a pass finished are kept and the next
// pass continues from them, so a final check never stops on the time limit
// while the read still advances.
func workspaceTreeDigest(ctx context.Context, root string, limits workspaceLimits) (string, error) {
	for pass := 1; ; pass++ {
		digest, stored, err := workspaceTreeDigestPass(ctx, root, limits)
		var limit *WorkspaceScanLimit
		if err == nil || !errors.As(err, &limit) || !limit.timeout || stored == 0 || pass >= maxDigestPasses || ctx.Err() != nil {
			return digest, err
		}
	}
}

func workspaceTreeDigestPass(ctx context.Context, root string, limits workspaceLimits) (string, int, error) {
	if err := ctx.Err(); err != nil {
		return "", 0, err
	}
	workspace, err := os.OpenRoot(root)
	if err != nil {
		return "", 0, err
	}
	_, err = workspace.Lstat(".git")
	workspace.Close()
	if err != nil && !os.IsNotExist(err) {
		return "", 0, err
	}
	h := sha256.New()
	io.WriteString(h, treeDigestFormat)
	h.Write([]byte{0})
	cache := workspaceDigests.begin(root)
	progress := digestProgressFrom(ctx)
	err = withWorkspaceFiles(ctx, root, err == nil, limits, func(s *workspaceFiles) error {
		files := slices.Sorted(maps.Keys(s.files))
		if progress != nil {
			progress(0, len(files))
		}
		for done, rel := range files {
			if err := s.ctx.Err(); err != nil {
				return err
			}
			if progress != nil && done > 0 {
				progress(done, len(files))
			}
			info := s.files[rel]
			large := info.Mode().IsRegular() && info.Size() > workspaceLargeFile
			mode := info.Mode().String()
			if large {
				mode += " metadata"
			}
			fmt.Fprintf(h, "%s\x00%s\x00", filepath.ToSlash(rel), mode)
			switch {
			case info.Mode()&os.ModeSymlink != 0:
				target, err := s.readlink(rel)
				if err != nil {
					return err
				}
				io.WriteString(h, target)
			case large:
				current, err := s.lstat(rel)
				if err != nil {
					return err
				}
				if !os.SameFile(info, current) || info.Mode() != current.Mode() ||
					info.Size() != current.Size() || !info.ModTime().Equal(current.ModTime()) {
					return &WorkspaceFileChanged{Path: rel}
				}
				stat, ok := info.Sys().(*syscall.Stat_t)
				if !ok {
					return fmt.Errorf("cannot identify workspace file %q", rel)
				}
				fmt.Fprintf(h, "%d\x00%d\x00%d\x00%d", info.Size(), info.ModTime().UnixNano(), stat.Dev, stat.Ino)
			case info.Mode().IsRegular():
				sum, ok := cache.lookup(rel, info)
				if !ok {
					content := sha256.New()
					if err := s.hashFile(content, rel, info); err != nil {
						return err
					}
					content.Sum(sum[:0])
					cache.store(rel, info, sum)
					if digestFileRead != nil {
						digestFileRead(rel)
					}
				}
				h.Write(sum[:])
			}
			h.Write([]byte{0})
		}
		if progress != nil && len(files) > 0 {
			progress(len(files), len(files))
		}
		return nil
	})
	cache.finish(err == nil)
	if err != nil {
		return "", cache.stored, err
	}
	return hex.EncodeToString(h.Sum(nil)), cache.stored, nil
}

func (s *workspaceFiles) hashFile(tree io.Writer, relative string, info os.FileInfo) error {
	changed := &WorkspaceFileChanged{Path: relative}
	// Nonblocking open also avoids waiting on a FIFO swapped in after Lstat.
	f, err := s.openFile(relative, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK)
	if err != nil {
		return err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(info, opened) || info.Mode() != opened.Mode() || info.Size() != opened.Size() {
		return changed
	}
	content := sha256.New()
	if err := s.copyBytes(io.MultiWriter(tree, content), f, opened.Size()); err != nil {
		return err
	}
	after, err := s.lstat(relative)
	if err != nil {
		return err
	}
	if !os.SameFile(opened, after) || opened.Mode() != after.Mode() || opened.Size() != after.Size() {
		return changed
	}
	if opened.ModTime().Equal(after.ModTime()) {
		return nil
	}
	// An identical-bytes touch during the read is allowed, within the same
	// byte budget. A rewrite must never validate the first read.
	if err := s.consume(opened.Size()); err != nil {
		return err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	reread := sha256.New()
	if err := s.copyBytes(reread, f, opened.Size()); err != nil {
		return err
	}
	current, err := s.lstat(relative)
	if err != nil {
		return err
	}
	if !os.SameFile(after, current) || after.Mode() != current.Mode() || after.Size() != current.Size() ||
		!bytes.Equal(content.Sum(nil), reread.Sum(nil)) {
		return changed
	}
	return nil
}

type workspaceReader struct {
	ctx context.Context
	r   io.Reader
}

func (r workspaceReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}

func (s *workspaceFiles) copyBytes(dest io.Writer, src io.Reader, size int64) error {
	if s.buffer == nil {
		s.buffer = make([]byte, 32<<10)
	}
	n, err := io.CopyBuffer(dest, io.LimitReader(workspaceReader{ctx: s.ctx, r: src}, size), s.buffer)
	if err == nil && n != size {
		err = io.ErrUnexpectedEOF
	}
	return err
}
