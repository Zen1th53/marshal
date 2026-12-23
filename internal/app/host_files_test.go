package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/testutil/testgit"
)

func putFile(t *testing.T, root, name, text string) {
	t.Helper()
	place := filepath.Join(root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(place), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(place, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func putLink(t *testing.T, root, name, target string) {
	t.Helper()
	if err := os.Symlink(target, filepath.Join(root, filepath.FromSlash(name))); err != nil {
		t.Fatal(err)
	}
}

func messageFiles(t *testing.T, root string) *MessageFiles {
	t.Helper()
	// An owner's own Git settings must not decide these tests.
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", "")
	files, err := NewMessageFiles(root)
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func findFiles(t *testing.T, files *MessageFiles, query string) []string {
	t.Helper()
	found, err := files.Find(context.Background(), query, 200)
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func wantFiles(t *testing.T, files *MessageFiles, want ...string) {
	t.Helper()
	found := findFiles(t, files, "")
	slices.Sort(found)
	slices.Sort(want)
	if !slices.Equal(found, want) {
		t.Fatalf("found %q, want %q", found, want)
	}
}

func TestMessageFilesLeaveIgnoredFilesOut(t *testing.T) {
	root := testgit.New(t).Path()
	files := messageFiles(t, root)
	before := findFiles(t, files, "")
	putFile(t, root, ".gitignore", "build/\n*.log\n")
	putFile(t, root, "main.go", "package main\n")
	putFile(t, root, "build/out.txt", "built")
	putFile(t, root, "run.log", "log")
	putFile(t, root, "personal.txt", "mine")
	// What the owner ignores in every project is ignored here too.
	home := os.Getenv("HOME")
	putFile(t, home, ".config/git/ignore", "personal.txt\n")

	files.at = time.Time{}
	wantFiles(t, files, append(before, ".gitignore", "main.go")...)
	for _, name := range []string{"build/out.txt", "run.log", "personal.txt"} {
		got, err := files.Read(context.Background(), name)
		if err != nil || got.NameOnly != MessageFileIgnored || got.Text != "" {
			t.Fatalf("%s: %+v, %v", name, got, err)
		}
	}
}

func TestMessageFilesOfAFolderInARepository(t *testing.T) {
	root := testgit.New(t).Path()
	putFile(t, root, ".gitignore", "ignored.txt\n")
	putFile(t, root, "outside.txt", "outside")
	putFile(t, root, "part[1]/in.txt", "in")
	putFile(t, root, "part[1]/ignored.txt", "ignored")
	putFile(t, root, "part1/other.txt", "other")
	files := messageFiles(t, filepath.Join(root, "part[1]"))
	wantFiles(t, files, "in.txt")
	if got, err := files.Read(context.Background(), "in.txt"); err != nil || got.Text != "in" {
		t.Fatalf("%+v, %v", got, err)
	}
}

// A list made without Git would hold the files that Git ignores.
func TestMessageFilesDoNotGuessWhenGitFails(t *testing.T) {
	root := t.TempDir()
	putFile(t, root, ".git/broken", "")
	putFile(t, root, "main.go", "package main\n")
	files := messageFiles(t, root)
	if found, err := files.Find(context.Background(), "", 0); !errors.Is(err, ErrMessageFileList) || found != nil {
		t.Fatalf("%q, %v", found, err)
	}
	if got, err := files.Read(context.Background(), "main.go"); !errors.Is(err, ErrMessageFileList) || got.Text != "" {
		t.Fatalf("%+v, %v", got, err)
	}
}

func TestMessageFilesRefuseWhatIsOutside(t *testing.T) {
	outside := t.TempDir()
	putFile(t, outside, "private.txt", "private")
	for _, git := range []bool{true, false} {
		t.Run(fmt.Sprintf("git=%v", git), func(t *testing.T) {
			root := t.TempDir()
			if git {
				root = testgit.New(t).Path()
			}
			putFile(t, root, "real.txt", "real")
			putLink(t, root, "leaves.txt", filepath.Join(outside, "private.txt"))
			putLink(t, root, "leaves", outside)
			putLink(t, root, "stays.txt", "real.txt")
			putLink(t, root, "nowhere.txt", "gone.txt")
			files := messageFiles(t, root)
			found := findFiles(t, files, "")
			if !slices.Contains(found, "real.txt") || !slices.Contains(found, "stays.txt") {
				t.Fatalf("found %q", found)
			}
			for _, name := range found {
				if strings.HasPrefix(name, "leaves") || name == "nowhere.txt" {
					t.Fatalf("offered %q", name)
				}
			}
			for _, name := range []string{"leaves.txt", "leaves/private.txt", "leaves", "../x", "/etc/hosts", filepath.Join(outside, "private.txt")} {
				got, err := files.Read(context.Background(), name)
				if !errors.Is(err, ErrMessageFileOutside) || got != (MessageFile{}) {
					t.Fatalf("%s: %+v, %v", name, got, err)
				}
				if strings.Contains(err.Error(), outside) || strings.Contains(err.Error(), root) {
					t.Fatalf("the error names a folder: %v", err)
				}
			}
			if got, err := files.Read(context.Background(), "stays.txt"); err != nil || got.Path != "real.txt" || got.Text != "real" {
				t.Fatalf("%+v, %v", got, err)
			}
			if _, err := files.Read(context.Background(), "nowhere.txt"); !errors.Is(err, ErrMessageFileMissing) {
				t.Fatal(err)
			}
		})
	}
}

func TestMessageFilesHideWhatAgentsMayNotRead(t *testing.T) {
	forbidden := []string{
		".env", "deploy/.env.production", "deploy/.ENV", ".envrc", ".npmrc", "keys/server.pem", "keys/id_ed25519",
		"secrets/token.txt", "credentials", "app/credentials.json", ".netrc", ".marshal/state.db", "sub/.marshal/state.db",
		".marshal-extreme/state.db", ".ssh/config",
	}
	for _, git := range []bool{true, false} {
		t.Run(fmt.Sprintf("git=%v", git), func(t *testing.T) {
			root := t.TempDir()
			if git {
				root = testgit.New(t).Path()
			}
			for _, name := range forbidden {
				putFile(t, root, name, "secret value")
			}
			allowed := []string{".env.example", "credential.go", "session_transcript.go", "events.jsonl", "vendor/lib.go"}
			for _, name := range allowed {
				putFile(t, root, name, "text")
			}
			putLink(t, root, "notes.txt", ".env")
			putLink(t, root, "state", ".marshal")
			files := messageFiles(t, root)
			found := findFiles(t, files, "")
			for _, name := range append([]string{"notes.txt", "state/state.db"}, forbidden...) {
				if slices.Contains(found, name) {
					t.Errorf("offered %q", name)
				}
				got, err := files.Read(context.Background(), name)
				if !errors.Is(err, ErrMessageFileForbidden) || got != (MessageFile{}) {
					t.Errorf("%s: %+v, %v", name, got, err)
				}
			}
			for _, name := range allowed {
				if !slices.Contains(found, name) {
					t.Errorf("%q is not offered in %q", name, found)
				}
			}
		})
	}
}

// The owner's credentials stay closed also when the project is a folder that
// holds them.
func TestMessageFilesHideCredentialsOfTheOwner(t *testing.T) {
	root := t.TempDir()
	files := messageFiles(t, root)
	t.Setenv("HOME", root)
	putFile(t, root, ".docker/config.json", "secret")
	if _, err := files.Read(context.Background(), ".docker/config.json"); !errors.Is(err, ErrMessageFileForbidden) {
		t.Fatal(err)
	}
}

func TestMessageFileTextOrName(t *testing.T) {
	root := t.TempDir()
	putFile(t, root, "fits.txt", strings.Repeat("a", MessageFileBytes))
	putFile(t, root, "large.txt", strings.Repeat("a", MessageFileBytes+1))
	putFile(t, root, "zero.bin", "a\x00b")
	putFile(t, root, "other.bin", "\xff\xfe")
	putFile(t, root, "empty.txt", "")
	putFile(t, root, "folder/in.txt", "in")
	if err := syscall.Mkfifo(filepath.Join(root, "pipe"), 0o600); err != nil {
		t.Fatal(err)
	}
	files := messageFiles(t, root)
	for name, want := range map[string]MessageFileNote{
		"fits.txt": "", "empty.txt": "", "large.txt": MessageFileLarge, "zero.bin": MessageFileBinary,
		"other.bin": MessageFileBinary, "folder": MessageFileFolder,
	} {
		got, err := files.Read(context.Background(), name)
		if err != nil || got.NameOnly != want || got.Path != name || want != "" && got.Text != "" {
			t.Fatalf("%s: %q %q, %v", name, got.Path, got.NameOnly, err)
		}
	}
	if got, _ := files.Read(context.Background(), "fits.txt"); len(got.Text) != MessageFileBytes {
		t.Fatalf("%d bytes", len(got.Text))
	}
	for _, name := range []string{"pipe", "gone.txt", "fits.txt/x", ".", "", "a\x00b"} {
		if _, err := files.Read(context.Background(), name); err == nil {
			t.Fatalf("read %q", name)
		}
	}
	if found := findFiles(t, files, "pipe"); len(found) != 0 {
		t.Fatalf("offered %q", found)
	}
}

func TestMessageFilesWalkIsBounded(t *testing.T) {
	root := t.TempDir()
	deep := "d1/d2/d3/d4/d5/d6"
	putFile(t, root, deep+"/last.txt", "")
	putFile(t, root, deep+"/d7/below.txt", "")
	for _, name := range []string{"node_modules/a.js", "target/a.o", ".hidden/a.txt", "__pycache__/a.pyc"} {
		putFile(t, root, name, "")
	}
	putFile(t, root, ".visible", "")
	putLink(t, root, "d1/loop", "..")
	files := messageFiles(t, root)
	wantFiles(t, files, deep+"/last.txt", ".visible")

	for i := range messageWalkFiles + 10 {
		putFile(t, root, fmt.Sprintf("many/%05d", i), "")
	}
	names, err := walkFiles(context.Background(), root)
	if err != nil || len(names) != messageWalkFiles {
		t.Fatalf("%d files, %v", len(names), err)
	}
	stopped, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := walkFiles(stopped, root); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestMessageFilesListingIsKeptForAWhile(t *testing.T) {
	root := testgit.New(t).Path()
	putFile(t, root, "one.txt", "one")
	files := messageFiles(t, root)
	now := time.Now()
	files.now = func() time.Time { return now }
	if found := findFiles(t, files, ".txt"); !slices.Equal(found, []string{"one.txt"}) {
		t.Fatalf("found %q", found)
	}
	putFile(t, root, "two.txt", "two")
	if err := os.Remove(filepath.Join(root, "one.txt")); err != nil {
		t.Fatal(err)
	}
	now = now.Add(messageFilesFresh - time.Second)
	if found := findFiles(t, files, ".txt"); len(found) != 0 {
		t.Fatalf("found %q: the listing is new, or a deleted file is offered", found)
	}
	// Reading does not take a new file for an ignored one.
	if got, err := files.Read(context.Background(), "two.txt"); err != nil || got.Text != "two" {
		t.Fatalf("%+v, %v", got, err)
	}
	putFile(t, root, "three.txt", "three")
	now = now.Add(messageFilesFresh)
	if found := findFiles(t, files, ".txt"); !slices.Equal(found, []string{"two.txt", "three.txt"}) {
		t.Fatalf("found %q", found)
	}
}

// A file that waits for a merge is in Git's index once for each side.
func TestMessageFilesListAConflictOnce(t *testing.T) {
	root := testgit.New(t).Path()
	putFile(t, root, "both.txt", "text")
	blob := "e69de29bb2d1d6434b8b29ae775ad8c2e48c5391"
	hash := exec.Command("git", "-C", root, "hash-object", "-w", "--stdin")
	if out, err := hash.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	index := exec.Command("git", "-C", root, "update-index", "--index-info")
	index.Stdin = strings.NewReader("100644 " + blob + " 1\tboth.txt\n100644 " + blob + " 2\tboth.txt\n100644 " + blob + " 3\tboth.txt\n")
	if out, err := index.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if found := findFiles(t, messageFiles(t, root), "both"); !slices.Equal(found, []string{"both.txt"}) {
		t.Fatalf("found %q", found)
	}
}

func TestMessageFilesBestMatchFirst(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"queue/readme.txt", "app/queue.go", "app/queue_test.go", "app/host_queue.go", "q/u/e/u/e.txt", "other.go"} {
		putFile(t, root, name, "")
	}
	files := messageFiles(t, root)
	want := []string{"app/queue.go", "app/queue_test.go", "app/host_queue.go", "queue/readme.txt", "q/u/e/u/e.txt"}
	if found := findFiles(t, files, "QUEUE"); !slices.Equal(found, want) {
		t.Fatalf("found %q", found)
	}
	if found, err := files.Find(context.Background(), "queue", 2); err != nil || !slices.Equal(found, want[:2]) {
		t.Fatalf("found %q, %v", found, err)
	}
	if found := findFiles(t, files, "nothing"); len(found) != 0 {
		t.Fatalf("found %q", found)
	}
}

func TestMessageFilesMentioned(t *testing.T) {
	root := t.TempDir()
	putFile(t, root, "main.go", "package main")
	putFile(t, root, "a b.txt", "spaces")
	putFile(t, root, ".env", "secret")
	putLink(t, root, "same.go", "main.go")
	files := messageFiles(t, root)
	got, refused, err := files.Mentioned(context.Background(),
		"Look at @main.go, @same.go and @'a b.txt' or @a\\ b.txt; ask @alice, mail me@main.go. Not @.env or @../up. It's @\"open")
	if err != nil {
		t.Fatal(err)
	}
	want := []MessageFile{{Path: "main.go", Text: "package main"}, {Path: "a b.txt", Text: "spaces"}}
	if !slices.Equal(got, want) {
		t.Fatalf("files %+v", got)
	}
	if len(refused) != 2 || refused[0].Name != ".env" || !errors.Is(refused[0].Err, ErrMessageFileForbidden) || !errors.Is(refused[1].Err, ErrMessageFileOutside) {
		t.Fatalf("refused %+v", refused)
	}
}

func TestMessageFilesMentionedSkipsWhatCannotBeRead(t *testing.T) {
	root := t.TempDir()
	putFile(t, root, "good.txt", "good")
	putFile(t, root, "closed.txt", "closed")
	if err := os.Chmod(filepath.Join(root, "closed.txt"), 0); err != nil {
		t.Fatal(err)
	}
	putLink(t, root, "a", "b")
	putLink(t, root, "b", "a")
	files := messageFiles(t, root)
	got, refused, err := files.Mentioned(context.Background(), "@a @closed.txt @good.txt")
	if err != nil || !slices.Equal(got, []MessageFile{{Path: "good.txt", Text: "good"}}) {
		t.Fatalf("%+v, %v", got, err)
	}
	if len(refused) != 2 || refused[0].Err != ErrMessageFileUnreadable || refused[1].Err != ErrMessageFileUnreadable {
		t.Fatalf("refused %+v", refused)
	}
	stopped, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := files.Mentioned(stopped, "@good.txt"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestMessageFilesMentionedIsBounded(t *testing.T) {
	root := t.TempDir()
	var small, large strings.Builder
	for i := range messageTextFiles + 3 {
		putFile(t, root, fmt.Sprintf("s%d", i), "x")
		fmt.Fprintf(&small, "@s%d ", i)
	}
	for i := range messageTextBytes/MessageFileBytes + 1 {
		putFile(t, root, fmt.Sprintf("l%d", i), strings.Repeat("x", MessageFileBytes))
		fmt.Fprintf(&large, "@l%d ", i)
	}
	files := messageFiles(t, root)
	for text, want := range map[string]int{small.String(): messageTextFiles, large.String(): messageTextBytes / MessageFileBytes} {
		got, _, err := files.Mentioned(context.Background(), text)
		if err != nil || len(got) != strings.Count(text, "@") {
			t.Fatalf("%d files, %v", len(got), err)
		}
		for i, file := range got {
			if full := file.NameOnly == MessageFileNoRoom; full != (i >= want) || full && file.Text != "" {
				t.Fatalf("file %d: %q with %d bytes", i, file.NameOnly, len(file.Text))
			}
		}
	}
}
