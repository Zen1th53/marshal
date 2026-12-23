package app

import (
	"cmp"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Zen1th53/marshal/internal/hostgit"
	"github.com/Zen1th53/marshal/internal/statepath"
)

const (
	// messageFilesFresh is how long a listing of the project is used again.
	messageFilesFresh = 30 * time.Second
	// messageFilesGitTime bounds one listing by Git.
	messageFilesGitTime = 10 * time.Second

	// Without Git the project is walked, within these limits.
	messageWalkDepth   = 6
	messageWalkFiles   = 5000
	messageWalkEntries = 50000

	messageFindDefault = 50
	messageFindMax     = 200
	messageFindQuery   = 1024

	// MessageFileBytes is the largest file whose text goes into a message.
	MessageFileBytes = 256 << 10
	// One message carries the text of so many files, and so much text.
	messageTextFiles = 32
	messageTextBytes = 1 << 20
)

var (
	// ErrMessageFileMissing means that there is no such file or folder.
	ErrMessageFileMissing = errors.New("the project has no such file")
	// ErrMessageFileOutside refuses what is not in the project, also when a
	// link in the project leads there.
	ErrMessageFileOutside = errors.New("the file is outside the project")
	// ErrMessageFileForbidden refuses a file that agents may not read: secrets,
	// credentials, and the folders of Marshal and Git.
	ErrMessageFileForbidden = errors.New("agents may not read this file")
	// ErrMessageFileUnreadable means that the file is there but cannot be read.
	ErrMessageFileUnreadable = errors.New("the file cannot be read")
	// ErrMessageFileList means that Git could not list the files. There is no
	// other list then, because it could hold files that Git ignores.
	ErrMessageFileList = errors.New("Git could not list the project's files")
)

// MessageFileNote says why only the name of a file goes into a message.
type MessageFileNote string

const (
	MessageFileFolder  MessageFileNote = "folder"
	MessageFileLarge   MessageFileNote = "too large"
	MessageFileBinary  MessageFileNote = "not text"
	MessageFileIgnored MessageFileNote = "ignored by Git"
	MessageFileNoRoom  MessageFileNote = "the message is full"
)

// MessageFile is a file or folder that a message names. Path is relative to the
// project, with slashes; for a link it is the target. Text is only meaningful
// while NameOnly is empty.
type MessageFile struct {
	Path     string
	Text     string
	NameOnly MessageFileNote
}

// MessageFileRefusal is a name in a message that Marshal does not follow. Err
// matches ErrMessageFileOutside, ErrMessageFileForbidden or
// ErrMessageFileUnreadable.
type MessageFileRefusal struct {
	Name string
	Err  error
}

// MessageFiles finds the files of a project for the owner's messages. No result
// and no error names a place outside the project. It is safe for concurrent use.
type MessageFiles struct {
	root string
	now  func() time.Time

	mu     sync.Mutex
	at     time.Time
	listed messageListing
}

// messageListing is never changed once it is made.
type messageListing struct {
	paths []string
	git   map[string]bool // the same paths; nil without Git
}

// NewMessageFiles finds files in the project at root.
func NewMessageFiles(root string) (*MessageFiles, error) {
	absolute, err := filepath.Abs(root)
	if err == nil {
		absolute, err = filepath.EvalSymlinks(absolute)
	}
	if err != nil {
		return nil, withoutPath(err)
	}
	return &MessageFiles{root: absolute, now: time.Now}, nil
}

// Find returns the project files that match what the owner typed, the best match
// first: names before folders, and at last names that have the letters in this
// order. Without a query it returns the first files. A limit of zero is the
// default. Files that Git ignores and files that agents may not read are not
// among them.
func (f *MessageFiles) Find(ctx context.Context, query string, limit int) ([]string, error) {
	if limit <= 0 {
		limit = messageFindDefault
	}
	limit = min(limit, messageFindMax)
	if len(query) > messageFindQuery {
		return nil, nil
	}
	listed, err := f.list(ctx, false)
	if err != nil {
		return nil, err
	}
	places := messageForbiddenPlaces()
	var found []string
	for _, name := range matchFiles(listed.paths, query) {
		if len(found) == limit {
			break
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		// The listing can be older than the project, and it does not say where
		// a link leads.
		if _, info, err := f.resolve(name, places); err == nil && info.Mode().IsRegular() {
			found = append(found, name)
		}
	}
	return found, nil
}

// Read returns the text of a project file, or only its name when it is too
// large, not text, a folder or ignored by Git.
func (f *MessageFiles) Read(ctx context.Context, name string) (MessageFile, error) {
	return f.read(ctx, name, &messageLook{places: messageForbiddenPlaces()}, true)
}

// Mentioned returns the files that a message names as @path, @"a path" or
// @a\ path. A name that the project does not have stays plain text. What the
// message may not include, or what cannot be read, is returned as refused: one
// bad name does not hold back the message.
func (f *MessageFiles) Mentioned(ctx context.Context, text string) ([]MessageFile, []MessageFileRefusal, error) {
	var files []MessageFile
	var refused []MessageFileRefusal
	look := &messageLook{places: messageForbiddenPlaces()}
	seen, names := map[string]bool{}, map[string]bool{}
	texts, size := 0, 0
	for _, name := range mentionedNames(text) {
		if names[name] {
			continue
		}
		names[name] = true
		file, err := f.read(ctx, name, look, texts < messageTextFiles)
		if errors.Is(err, ErrMessageFileMissing) {
			// The end of a sentence is not part of the name.
			if short := strings.TrimRight(name, ".,;:!?)"); short != name && short != "" {
				name = short
				file, err = f.read(ctx, name, look, texts < messageTextFiles)
			}
		}
		switch {
		case errors.Is(err, ErrMessageFileMissing):
			continue
		case errors.Is(err, ErrMessageFileOutside), errors.Is(err, ErrMessageFileForbidden):
			refused = append(refused, MessageFileRefusal{Name: name, Err: err})
			continue
		case ctx.Err() != nil:
			return nil, nil, ctx.Err()
		case errors.Is(err, ErrMessageFileList):
			return nil, nil, err
		case err != nil:
			refused = append(refused, MessageFileRefusal{Name: name, Err: ErrMessageFileUnreadable})
			continue
		}
		if seen[file.Path] {
			continue
		}
		seen[file.Path] = true
		if file.NameOnly == "" {
			if size+len(file.Text) > messageTextBytes {
				file.Text, file.NameOnly = "", MessageFileNoRoom
			} else {
				texts++
				size += len(file.Text)
			}
		}
		files = append(files, file)
	}
	return files, refused, nil
}

// messageLook is what the files of one message share.
type messageLook struct {
	places []string
	listed bool // the project was listed again for this message
}

func (f *MessageFiles) read(ctx context.Context, name string, look *messageLook, withText bool) (MessageFile, error) {
	target, info, err := f.resolve(name, look.places)
	if err != nil {
		return MessageFile{}, err
	}
	file := MessageFile{Path: target}
	switch {
	case info.IsDir():
		file.NameOnly = MessageFileFolder
		return file, nil
	case !info.Mode().IsRegular():
		return MessageFile{}, ErrMessageFileMissing
	}
	ignored, err := f.ignored(ctx, target, look)
	switch {
	case err != nil:
		return MessageFile{}, err
	case ignored:
		file.NameOnly = MessageFileIgnored
		return file, nil
	case !withText:
		file.NameOnly = MessageFileNoRoom
		return file, nil
	}
	root, err := os.OpenRoot(f.root)
	if err != nil {
		return MessageFile{}, withoutPath(err)
	}
	defer root.Close()
	// Something else can be there by now. Opening it must not wait or leave the
	// project.
	opened, err := root.OpenFile(filepath.FromSlash(target), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return MessageFile{}, withoutPath(err)
	}
	defer opened.Close()
	if info, err = opened.Stat(); err != nil {
		return MessageFile{}, withoutPath(err)
	}
	if !info.Mode().IsRegular() {
		return MessageFile{}, ErrMessageFileMissing
	}
	data, err := io.ReadAll(io.LimitReader(opened, MessageFileBytes+1))
	switch {
	case err != nil:
		return MessageFile{}, withoutPath(err)
	case len(data) > MessageFileBytes:
		file.NameOnly = MessageFileLarge
	case !utf8.Valid(data) || slices.Contains(data, 0):
		file.NameOnly = MessageFileBinary
	default:
		file.Text = string(data)
	}
	return file, nil
}

// resolve follows the links of a name. Both the name and where it leads must be
// in the project and open to agents.
func (f *MessageFiles) resolve(name string, places []string) (string, fs.FileInfo, error) {
	if strings.ContainsRune(name, 0) {
		return "", nil, ErrMessageFileMissing
	}
	name = filepath.FromSlash(name)
	if !filepath.IsLocal(name) {
		return "", nil, ErrMessageFileOutside
	}
	if name = filepath.Clean(name); messageForbidden(filepath.ToSlash(name)) {
		return "", nil, ErrMessageFileForbidden
	}
	place, err := filepath.EvalSymlinks(filepath.Join(f.root, name))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) || errors.Is(err, syscall.ENAMETOOLONG) {
			return "", nil, ErrMessageFileMissing
		}
		return "", nil, withoutPath(err)
	}
	target, err := filepath.Rel(f.root, place)
	if err != nil || !filepath.IsLocal(target) {
		return "", nil, ErrMessageFileOutside
	}
	if target == "." {
		return "", nil, ErrMessageFileMissing
	}
	if messageForbidden(filepath.ToSlash(target)) || inReadLocations(place, place, places) {
		return "", nil, ErrMessageFileForbidden
	}
	info, err := os.Lstat(place)
	if err != nil {
		return "", nil, withoutPath(err)
	}
	return filepath.ToSlash(target), info, nil
}

// ignored reports whether Git leaves the file out. A new file can be missing
// from a kept listing, so the project is listed again, once, before it counts.
func (f *MessageFiles) ignored(ctx context.Context, target string, look *messageLook) (bool, error) {
	listed, err := f.list(ctx, false)
	if err != nil || listed.git == nil || listed.git[target] {
		return false, err
	}
	if !look.listed {
		if listed, err = f.list(ctx, true); err != nil {
			return false, err
		}
		look.listed = true
	}
	return !listed.git[target] && f.leftOut(ctx, target), nil
}

// leftOut asks Git about a file that its listing does not have: one of a
// submodule, or a name typed in another letter case. What Git cannot tell counts
// as left out.
func (f *MessageFiles) leftOut(ctx context.Context, target string) bool {
	ctx, cancel := context.WithTimeout(ctx, messageFilesGitTime)
	defer cancel()
	path := filepath.Join(f.root, filepath.FromSlash(target))
	for {
		top := filepath.Dir(path)
		for {
			if _, err := os.Lstat(filepath.Join(top, ".git")); err == nil {
				break
			}
			if top == filepath.Dir(top) {
				return true
			}
			top = filepath.Dir(top)
		}
		name, err := filepath.Rel(top, path)
		if err != nil {
			return true
		}
		cmd, err := hostgit.IgnoredCommand(ctx, top, filepath.ToSlash(name))
		if err != nil {
			return true
		}
		var exit *exec.ExitError
		if err := cmd.Run(); !errors.As(err, &exit) || exit.ExitCode() != 1 {
			return true
		}
		if rel, err := filepath.Rel(top, f.root); err != nil || filepath.IsLocal(rel) {
			return err != nil
		}
		path = top // the repository inside can itself be left out
	}
}

func (f *MessageFiles) list(ctx context.Context, again bool) (messageListing, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if age := f.now().Sub(f.at); !again && !f.at.IsZero() && age >= 0 && age < messageFilesFresh {
		return f.listed, nil
	}
	names, git, err := listFilesWithGit(ctx, f.root)
	if err == nil && !git {
		names, err = walkFiles(ctx, f.root)
	}
	if err != nil {
		return messageListing{}, err
	}
	var listed messageListing
	if git {
		listed.git = make(map[string]bool, len(names))
	}
	for _, name := range names {
		if !utf8.ValidString(name) || strings.ContainsFunc(name, unicode.IsControl) || messageForbidden(name) {
			continue
		}
		if git {
			if listed.git[name] {
				continue // an unmerged file is listed once for each side
			}
			listed.git[name] = true
		}
		listed.paths = append(listed.paths, name)
	}
	f.listed, f.at = listed, f.now()
	return listed, nil
}

// listFilesWithGit reports false when the project is in no repository. It can be
// a folder of one.
func listFilesWithGit(ctx context.Context, root string) ([]string, bool, error) {
	top := root
	for {
		_, err := os.Lstat(filepath.Join(top, ".git"))
		if err == nil {
			break
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return nil, true, ErrMessageFileList
		}
		parent := filepath.Dir(top)
		if parent == top {
			return nil, false, nil
		}
		top = parent
	}
	limited, cancel := context.WithTimeout(ctx, messageFilesGitTime)
	defer cancel()
	cmd, err := hostgit.ListFilesCommand(limited, top, "/"+statepath.DirName, "/"+statepath.OtherDirName)
	if err != nil {
		return nil, true, cmp.Or(ctx.Err(), ErrMessageFileList)
	}
	prefix := ""
	if top != root {
		inside, err := filepath.Rel(top, root)
		if err != nil {
			return nil, true, ErrMessageFileList
		}
		prefix = filepath.ToSlash(inside) + "/"
		cmd.Args = append(cmd.Args, "--", ":(literal)"+prefix)
	}
	out, err := cmd.Output()
	if err != nil {
		return nil, true, cmp.Or(ctx.Err(), ErrMessageFileList)
	}
	var names []string
	for name := range strings.SplitSeq(string(out), "\x00") {
		if name, ok := strings.CutPrefix(name, prefix); ok && name != "" {
			names = append(names, name)
		}
	}
	return names, true, nil
}

// walkFiles lists a project without Git, the upper folders first. It enters no
// links and no hidden folders.
func walkFiles(ctx context.Context, project string) ([]string, error) {
	root, err := os.OpenRoot(project)
	if err != nil {
		return nil, withoutPath(err)
	}
	defer root.Close()
	type folder struct {
		name  string
		depth int
	}
	var files []string
	left := messageWalkEntries
	for queue := []folder{{name: "."}}; len(queue) > 0 && left > 0; queue = queue[1:] {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		at := queue[0]
		entries, err := readSomeEntries(root, at.name, left)
		if err != nil {
			if at.name == "." {
				return nil, withoutPath(err)
			}
			continue
		}
		left -= len(entries)
		for _, entry := range entries {
			name := path.Join(at.name, entry.Name())
			switch {
			case entry.IsDir():
				if at.depth < messageWalkDepth && !skipWalkFolder(entry.Name()) && !messageForbidden(name) {
					queue = append(queue, folder{name: name, depth: at.depth + 1})
				}
			case entry.Type().IsRegular() || entry.Type()&fs.ModeSymlink != 0:
				if files = append(files, name); len(files) == messageWalkFiles {
					return files, nil
				}
			}
		}
	}
	return files, nil
}

func readSomeEntries(root *os.Root, name string, most int) ([]fs.DirEntry, error) {
	folder, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer folder.Close()
	entries, err := folder.ReadDir(most)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	slices.SortFunc(entries, func(a, b fs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	return entries, nil
}

func skipWalkFolder(name string) bool {
	return strings.HasPrefix(name, ".") || name == "node_modules" || name == "target" || hostgit.DisposableCacheDir(name)
}

// messageForbiddenPlaces are the owner's credential places. A project can hold
// one of them.
func messageForbiddenPlaces() []string {
	home, _ := os.UserHomeDir()
	return ownerReadPaths(home)
}

// messageForbidden reports a project path that agents may not read. A folder
// with such a name closes everything in it.
func messageForbidden(name string) bool {
	for part := range strings.SplitSeq(strings.ToLower(name), "/") {
		switch part {
		case ".git", statepath.DirName, statepath.OtherDirName,
			".ssh", ".aws", ".gnupg", ".kube", "secrets", ".envrc", ".npmrc", ".pypirc":
			return true
		case ".env.example", ".env.sample", ".env.template":
			continue
		}
		if credentialFileName(part) || strings.HasPrefix(part, ".env.") {
			return true
		}
		for _, key := range []string{"id_rsa", "id_dsa", "id_ecdsa", "id_ed25519"} {
			if strings.HasPrefix(part, key) {
				return true
			}
		}
		switch path.Ext(part) {
		case ".pem", ".key", ".p12", ".pfx", ".jks", ".keystore":
			return true
		}
	}
	return false
}

// matchFiles orders the names that match a query.
func matchFiles(names []string, query string) []string {
	query = strings.ToLower(strings.TrimSpace(query))
	if query == "" {
		return names
	}
	type match struct {
		name string
		rank int
	}
	var matches []match
	for _, name := range names {
		lower := strings.ToLower(name)
		base := path.Base(lower)
		rank := 0
		switch {
		case base == query || lower == query:
		case strings.HasPrefix(base, query):
			rank = 1
		case strings.Contains(base, query):
			rank = 2
		case strings.Contains(lower, query):
			rank = 3
		case hasLettersInOrder(lower, query):
			rank = 4
		default:
			continue
		}
		matches = append(matches, match{name, rank})
	}
	slices.SortFunc(matches, func(a, b match) int {
		return cmp.Or(cmp.Compare(a.rank, b.rank), cmp.Compare(len(a.name), len(b.name)), cmp.Compare(a.name, b.name))
	})
	found := make([]string, len(matches))
	for i, m := range matches {
		found[i] = m.name
	}
	return found
}

func hasLettersInOrder(text, letters string) bool {
	for _, letter := range letters {
		_, rest, ok := strings.Cut(text, string(letter))
		if !ok {
			return false
		}
		text = rest
	}
	return true
}

// mentionedNames returns the names after an @ that starts a word. Quotes and
// backslashes work as in a shell. A quote that does not end is no name.
func mentionedNames(text string) []string {
	var names []string
	letters := []rune(text)
	for i := 0; i < len(letters); i++ {
		if unicode.IsSpace(letters[i]) {
			continue
		}
		if letters[i] == '@' {
			if name, end, ok := shellWord(letters, i+1); ok {
				if name != "" {
					names = append(names, name)
				}
				i = end
				continue
			}
		}
		for i < len(letters) && !unicode.IsSpace(letters[i]) {
			i++
		}
	}
	return names
}

func shellWord(letters []rune, i int) (string, int, bool) {
	var word strings.Builder
	var quote rune
	for ; i < len(letters); i++ {
		letter := letters[i]
		switch {
		case quote == 0 && unicode.IsSpace(letter):
			return word.String(), i, true
		case quote == 0 && (letter == '\'' || letter == '"'):
			quote = letter
		case letter == quote && quote != 0:
			quote = 0
		case letter == '\\' && quote != '\'' && i+1 < len(letters):
			i++
			word.WriteRune(letters[i])
		default:
			word.WriteRune(letter)
		}
	}
	return word.String(), i, quote == 0
}

// withoutPath keeps the reason of a file error and drops the path, because the
// owner's folders are not part of an answer.
func withoutPath(err error) error {
	var pathErr *fs.PathError
	var linkErr *os.LinkError
	switch {
	case errors.As(err, &pathErr):
		return pathErr.Err
	case errors.As(err, &linkErr):
		return linkErr.Err
	}
	return err
}
