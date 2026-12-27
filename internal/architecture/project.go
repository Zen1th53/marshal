package architecture

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/architecture/builders"
	"github.com/Zen1th53/marshal/internal/architecture/files"
	"github.com/Zen1th53/marshal/internal/architecture/inside"
	"github.com/Zen1th53/marshal/internal/architecture/links"
	"github.com/Zen1th53/marshal/internal/architecture/lookup"
	"github.com/Zen1th53/marshal/internal/architecture/problems"
	"github.com/Zen1th53/marshal/internal/architecture/revisions"
)

// Project is one opened project. It is safe for several goroutines.
type Project struct {
	folder, keep string
	home         string                                                                                    // keep of the project itself, also when folder is a copy of it
	bound        *place                                                                                    // set in the tools of a worker
	converseWith func(context.Context, Worker, string) (<-chan Event, func(question, choice string) error) // or nil
	who          func() Worker                                                                             // or nil
	index        *lookup.Index
	book         *revisions.Book

	compared *problems.Book // what the comparisons found
	looked   *inside.Book   // what engines read in the parts
	builders *builders.Book // whom the user chose for the parts

	following sync.Mutex
	scans     links.Cache
	growing   sync.Mutex // the tree is being written

	mu    sync.Mutex
	busy  bool // a map is being drawn or a part is being read
	asked map[string]*asked
	count int // of the questions so far
}

// Open gives a handle on a project. It reads and writes nothing in the folder.
func (h *Head) Open(n Needs) (*Project, error) {
	if n.Folder == "" || n.Keep == "" {
		return nil, errors.New("a project needs its folder and a place to keep the map")
	}
	folder, err := resolve(n.Folder)
	if err != nil {
		return nil, err
	}
	if info, err := os.Stat(folder); err != nil || !info.IsDir() {
		return nil, fmt.Errorf("%s is not a folder", folder)
	}
	keep, err := resolve(n.Keep)
	if err != nil {
		return nil, err
	}
	if rel, err := filepath.Rel(folder, keep); err == nil && filepath.IsLocal(rel) {
		return nil, errors.New("the map and the index must be kept outside the project folder")
	}
	return project(folder, keep, keep, n), nil
}

// project puts a project together. of is where the map is; keep has the rest.
func project(folder, keep, of string, n Needs) *Project {
	p := &Project{home: of, folder: folder, keep: keep, converseWith: n.ConverseWith, who: n.Who, book: revisions.In(filepath.Join(of, "map")),
		compared: problems.In(keep, replace), looked: inside.In(filepath.Join(of, "inside"), replace), builders: builders.In(of, replace)}
	p.index = lookup.At(filepath.Join(keep, "index"), lookup.Needs{
		Files: func(ctx context.Context) ([]lookup.File, error) {
			t, err := files.Folder(ctx, folder)
			if err != nil {
				return nil, err
			}
			out := make([]lookup.File, len(t.Files))
			for i, f := range t.Files {
				out[i] = lookup.File{Path: f.Path, Size: f.Size, Stamp: f.Stamp}
			}
			return out, nil
		},
		Read: func(p string) ([]byte, error) { return files.Read(folder, p) },
		Imports: func(ctx context.Context, file string, paths []string, emit func(string, string, int)) error {
			return links.Related(ctx, file, paths, files.Reader(folder), emit)
		},
		Tools: p.mapTools,
		Guard: p.guarded,
	})
	return p
}

// replace writes a file whole or not at all, in place of the one before.
func replace(file string, data []byte) error {
	folder := filepath.Dir(file)
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(folder, "new-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), file)
}

// resolve follows the links of a path as far as it exists.
func resolve(p string) (string, error) {
	p, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	rest := ""
	for at := p; ; at = filepath.Dir(at) {
		if real, err := filepath.EvalSymlinks(at); err == nil {
			return filepath.Join(real, rest), nil
		}
		if at == filepath.Dir(at) {
			return p, nil
		}
		rest = filepath.Join(filepath.Base(at), rest)
	}
}

// Close gives the index back.
func (p *Project) Close() error { return p.index.Close() }

// Indexed tells whether the lookups can answer; if not, Index has to run first. It
// builds nothing and does not wait for an index that is being built.
func (p *Project) Indexed() bool { return p.index.Ready() }

// Index builds the index, or brings it up to date. Besides this, only an
// engine's first question to the lookup tools builds one.
// Cancelling ctx stops it; the next run goes on from there.
func (p *Project) Index(ctx context.Context) <-chan Progress {
	out := make(chan Progress, 16)
	go func() {
		defer close(out)
		// A window that does not read must not hold up the index and its lock.
		tell := func(v Progress) {
			select {
			case out <- v:
			default:
			}
		}
		tell(Progress{Text: "Looking at the project's files"})
		c, err := p.index.Refresh(ctx, func(done, total int) {
			if total > 0 {
				tell(Progress{Text: fmt.Sprintf("Read %d of %d changed files", done, total), Done: done, Total: total})
			}
		})
		if err != nil {
			end(out, Progress{Text: plain(ctx, err), Failed: true})
			return
		}
		end(out, Progress{Text: fmt.Sprintf("The index is ready: %d files, %d names", c.Files, c.Names), Done: c.Files, Total: c.Files, Finished: true})
	}()
	return out
}

// send gives up when nobody listens any more.
func send[T any](ctx context.Context, out chan<- T, v T) {
	select {
	case out <- v:
	case <-ctx.Done():
	}
}

// end sends the last event also after a cancel, but does not wait for ever.
func end[T any](out chan<- T, v T) {
	select {
	case out <- v:
	case <-time.After(5 * time.Second):
	}
}

func plain(ctx context.Context, err error) string {
	if ctx.Err() != nil {
		return "Stopped."
	}
	return err.Error()
}

func answer(a lookup.Answer, err error) (Answer, error) {
	if err != nil {
		return Answer{}, err
	}
	out := Answer{Total: a.Total, Next: a.Next, Note: a.Note}
	for _, x := range a.Places {
		out.Places = append(out.Places, Place(x))
	}
	return out, nil
}

// Find returns where a name is defined; "Type.Method" works too.
func (p *Project) Find(ctx context.Context, name string, page Page) (Answer, error) {
	return answer(p.index.Find(ctx, name, lookup.Page{Offset: page.Offset}))
}

// Uses returns every line on which a name is used.
func (p *Project) Uses(ctx context.Context, name string, page Page) (Answer, error) {
	return answer(p.index.Uses(ctx, name, lookup.Page{Offset: page.Offset}))
}

// Related returns the files to look at together with a file.
func (p *Project) Related(ctx context.Context, file string, page Page) (Answer, error) {
	return answer(p.index.Related(ctx, file, lookup.Page{Offset: page.Offset}))
}

// Search finds plain text in names, paths and lines.
func (p *Project) Search(ctx context.Context, text string, page Page) (Answer, error) {
	return answer(p.index.Search(ctx, text, lookup.Page{Offset: page.Offset}))
}

// Overview returns one place for each folder with code.
func (p *Project) Overview(ctx context.Context, page Page) (Answer, error) {
	return answer(p.index.Overview(ctx, lookup.Page{Offset: page.Offset}))
}

// Lines returns exactly these lines; to = 0 means to the end. It needs no index.
func (p *Project) Lines(file string, from, to int) (Place, error) {
	x, err := p.index.Lines(file, from, to)
	return Place(x), err
}

// toolsWord is the first argument with which Marshal starts as the tools' server.
const toolsWord = "lookup-server"

// Tools says how an engine starts the lookup tools. program is Marshal's own file.
func (p *Project) Tools(program string) Launch {
	return Launch{Name: "marshal-lookup", Command: program, Args: []string{toolsWord, p.folder, p.keep}}
}

// ToolsIn is Tools for an engine that works in folder, a copy of the project, so that
// it finds the lines of that copy. The map is that of the project. Each copy gets an
// index of its own, which goes at the next call after the copy is gone.
func (p *Project) ToolsIn(program, folder string) (Launch, error) {
	folder, err := resolve(folder)
	if err != nil || folder == p.folder {
		return p.Tools(program), err
	}
	copies := filepath.Join(p.keep, "copies")
	if rel, err := filepath.Rel(folder, copies); err == nil && filepath.IsLocal(rel) {
		return Launch{}, errors.New("the index must be kept outside the copy of the project")
	}
	left, _ := os.ReadDir(copies) // what cannot be tidied up does no harm
	for _, d := range left {
		named, err := os.ReadFile(filepath.Join(copies, d.Name(), "folder"))
		if err != nil {
			continue
		}
		if _, err := os.Stat(string(named)); errors.Is(err, os.ErrNotExist) {
			os.RemoveAll(filepath.Join(copies, d.Name()))
		}
	}
	sum := sha256.Sum256([]byte(folder))
	keep := filepath.Join(copies, hex.EncodeToString(sum[:8]))
	if err := os.MkdirAll(keep, 0o700); err != nil {
		return Launch{}, err
	}
	if err := os.WriteFile(filepath.Join(keep, "folder"), []byte(folder), 0o600); err != nil {
		return Launch{}, err
	}
	return Launch{Name: "marshal-lookup", Command: program, Args: []string{toolsWord, folder, keep, p.keep}}, nil
}

// ServeTools runs the lookup tools over stdio until in ends. args are all the
// arguments of the program; ok is false when they do not ask for the tools.
func (h *Head) ServeTools(ctx context.Context, args []string, in io.Reader, out io.Writer) (ok bool, err error) {
	if len(args) < 3 || len(args) > 5 || args[0] != toolsWord {
		return false, nil
	}
	p, err := h.Open(Needs{Folder: args[1], Keep: args[2]})
	if err != nil {
		return true, err
	}
	if len(args) >= 4 { // a copy; the map is that of the project
		p = project(p.folder, p.keep, args[3], Needs{})
	}
	defer p.Close()
	if len(args) == 5 {
		if err := p.bind(args[4]); err != nil {
			return true, err
		}
	}
	return true, p.index.Serve(ctx, in, out)
}

var namePattern = regexp.MustCompile(`[A-Za-z_$][\w$]*(?:\.[A-Za-z_$][\w$]*)*`)

// namedIn finds what a sentence names among these files. Without an index it
// finds nothing.
func (p *Project) namedIn(ctx context.Context, sentence string, among []string) []lookup.Place {
	var names []string
	for _, name := range namePattern.FindAllString(sentence, -1) {
		if len(name) > 2 && !slices.Contains(names, name) && len(names) < 100 {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return nil
	}
	found, err := p.index.Defined(ctx, names)
	if err != nil {
		return nil
	}
	found = slices.DeleteFunc(found, func(x lookup.Place) bool { return !slices.Contains(among, x.File) })
	return found[:min(20, len(found))]
}

// lineCount counts the lines of a file, 0 when it is not text.
func (p *Project) lineCount(file string) (int, bool) {
	data, err := files.Read(p.folder, file)
	if err != nil {
		_, gone := os.Lstat(filepath.Join(p.folder, filepath.FromSlash(file)))
		return 0, gone == nil
	}
	if slices.Contains(data, 0) {
		return 0, true
	}
	n := strings.Count(string(data), "\n")
	if len(data) > 0 && data[len(data)-1] != '\n' {
		n++
	}
	return n, true
}

// files lists the project's files, now or at a commit.
func (p *Project) files(ctx context.Context, commit string) (*files.Tree, error) {
	if commit == "" {
		return files.Folder(ctx, p.folder)
	}
	return files.Commit(ctx, p.folder, commit)
}

// scanSplit finds the uses inside the Go packages of which several parts have files.
func scanSplit(ctx context.Context, tree *files.Tree, owner map[string]string) (uses []links.Use, split bool, err error) {
	there := map[string]string{} // the map can still name files that went
	for _, f := range tree.Files {
		if part := owner[f.Path]; part != "" {
			there[f.Path] = part
		}
	}
	return links.Within(ctx, there, tree.Each)
}

// scanCode reads what files use of each other by imports.
func scanCode(ctx context.Context, tree *files.Tree) ([]files.File, []links.Use, []links.Problem, error) {
	paths := make([]string, len(tree.Files))
	for i, f := range tree.Files {
		paths[i] = f.Path
	}
	uses, problems, err := links.Read(ctx, paths, tree.Each)
	return tree.Files, uses, problems, err
}
