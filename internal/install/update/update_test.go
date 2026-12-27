package update

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Zen1th53/marshal/internal/install/update/replace"
)

const oldProgram, newProgram = "the old program", "the new program"

// release plays GitHub with one release, v2.0.0, and returns an updater for a
// program in a folder of its own.
func release(t *testing.T, checksum string) (*Updater, string) {
	t.Setenv("MARSHAL_CLOUD_ENDPOINT", "")
	t.Helper()
	var packed bytes.Buffer
	zipped := gzip.NewWriter(&packed)
	files := tar.NewWriter(zipped)
	for _, f := range [][2]string{{"README.md", "read me"}, {"marshal", newProgram}} {
		if err := files.WriteHeader(&tar.Header{Name: f[0], Mode: 0o755, Size: int64(len(f[1])), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		files.Write([]byte(f[1]))
	}
	files.Close()
	zipped.Close()
	if checksum == "" {
		checksum = fmt.Sprintf("%x", sha256.Sum256(packed.Bytes()))
	}
	name := fmt.Sprintf("marshal_2.0.0_%s_%s.tar.gz", runtime.GOOS, runtime.GOARCH)

	mux := http.NewServeMux()
	mux.HandleFunc("/api/releases/latest", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"tag_name":"v2.0.0","html_url":"https://example.org/v2.0.0"}`)
	})
	mux.HandleFunc("/pages/releases/latest", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/pages/releases/tag/v2.0.0", http.StatusFound)
	})
	mux.HandleFunc("/pages/releases/download/v2.0.0/"+name, func(w http.ResponseWriter, r *http.Request) {
		w.Write(packed.Bytes())
	})
	mux.HandleFunc("/pages/releases/download/v2.0.0/checksums.txt", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "%064d  other.tar.gz\n%s  %s\n", 0, checksum, name)
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	program := filepath.Join(t.TempDir(), "marshal")
	if err := os.WriteFile(program, []byte(oldProgram), 0o755); err != nil {
		t.Fatal(err)
	}
	return &Updater{
		Current: "v1.9.0", API: server.URL + "/api", Pages: server.URL + "/pages",
		program: replace.Capture(program, nil), Wanted: func() bool { return true },
	}, program
}

// last reads a stream to its end and returns its only final event.
func last(t *testing.T, events <-chan Event) Event {
	t.Helper()
	var final []Event
	for e := range events {
		t.Log(e.Line)
		if e.Done || e.Failed {
			final = append(final, e)
		}
	}
	if len(final) != 1 {
		t.Fatalf("%d final events, want 1", len(final))
	}
	return final[0]
}

// inFolder returns name -> content of the folder that holds the program.
func inFolder(t *testing.T, program string) map[string]string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Dir(program))
	if err != nil {
		t.Fatal(err)
	}
	all := map[string]string{}
	for _, e := range entries {
		data, err := os.ReadFile(filepath.Join(filepath.Dir(program), e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		all[e.Name()] = string(data)
	}
	return all
}

func TestNewerReleaseIsPutInPlace(t *testing.T) {
	u, program := release(t, "")
	found := u.Look(t.Context())
	if !found.Newer || found.Version != "v2.0.0" {
		t.Fatalf("found %+v", found)
	}
	if e := last(t, u.Install(t.Context(), found.Version)); !e.Done {
		t.Fatalf("ended with %+v", e)
	}
	files := inFolder(t, program)
	if len(files) != 2 || files["marshal"] != newProgram {
		t.Fatalf("the folder holds %v", files)
	}
	for name, content := range files {
		if name != "marshal" && (!strings.HasPrefix(name, "marshal.") || content != oldProgram) {
			t.Errorf("the old program is not kept: %s holds %q", name, content)
		}
	}
	if info, _ := os.Stat(program); info.Mode().Perm() != 0o755 {
		t.Errorf("the new program has the rights %v", info.Mode())
	}
	// This program still is v1.9.0, but the update must not be offered again.
	if again := u.Look(t.Context()); again.Newer {
		t.Errorf("offered again: %+v", again)
	}
}

func TestWebsiteAnswersWhenTheAPIDoesNot(t *testing.T) {
	u, _ := release(t, "")
	u.API += "/nothing-here"
	if found := u.Look(t.Context()); !found.Newer || found.Version != "v2.0.0" {
		t.Fatalf("found %+v", found)
	}
}

func TestNothingChanges(t *testing.T) {
	stopped, stop := context.WithCancel(context.Background())
	stop()
	for name, c := range map[string]struct {
		ctx      context.Context
		checksum string
		version  string
	}{
		"wrong checksum": {t.Context(), strings.Repeat("0", 64), "v2.0.0"},
		"stopped":        {stopped, "", "v2.0.0"},
		"older version":  {t.Context(), "", "v1.8.0"},
	} {
		t.Run(name, func(t *testing.T) {
			u, program := release(t, c.checksum)
			if e := last(t, u.Install(c.ctx, c.version)); !e.Failed {
				t.Fatalf("ended with %+v", e)
			}
			if files := inFolder(t, program); len(files) != 1 || files["marshal"] != oldProgram {
				t.Fatalf("the folder holds %v", files)
			}
		})
	}
}

func TestFolderThatCannotBeWritten(t *testing.T) {
	u, program := release(t, "")
	folder := filepath.Dir(program)
	os.Chmod(folder, 0o555)
	t.Cleanup(func() { os.Chmod(folder, 0o755) })
	if f, err := os.CreateTemp(folder, "x"); err == nil {
		f.Close()
		t.Skip("this user may write everywhere")
	}
	e := last(t, u.Install(t.Context(), "v2.0.0"))
	if !e.Failed || !strings.Contains(e.Line, filepath.Base(folder)) {
		t.Fatalf("ended with %+v", e)
	}
}

func TestQuietLook(t *testing.T) {
	t.Setenv("MARSHAL_NO_UPDATE_CHECK", "")
	u, _ := release(t, "")
	if f := u.Quiet(t.Context()); !f.Newer || f.Version != "v2.0.0" || f.Page == "" {
		t.Fatalf("found %+v", f)
	}
	api, pages := u.API, u.Pages
	u.API, u.Pages = "http://127.0.0.1:1", "http://127.0.0.1:1"
	if !u.Quiet(t.Context()).Newer {
		t.Error("it was asked a second time")
	}
	u.API, u.Pages = api, pages
	last(t, u.Install(t.Context(), "v2.0.0"))
	if f := u.Quiet(t.Context()); f != (Found{}) {
		t.Errorf("after the update: %+v", f)
	}
}

func TestQuietLookSaysNothing(t *testing.T) {
	for name, change := range map[string]func(*testing.T, *Updater){
		"switched off by the environment": func(t *testing.T, _ *Updater) { t.Setenv("MARSHAL_NO_UPDATE_CHECK", "1") },
		"switched off by the user":        func(_ *testing.T, u *Updater) { u.Wanted = func() bool { return false } },
		"the newest is there":             func(_ *testing.T, u *Updater) { u.Current = "v2.0.0" },
		"no release":                      func(_ *testing.T, u *Updater) { u.Current = "dev" },
		"no answer":                       func(_ *testing.T, u *Updater) { u.API, u.Pages = "http://127.0.0.1:1", "http://127.0.0.1:1" },
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("MARSHAL_NO_UPDATE_CHECK", "false")
			u, _ := release(t, "")
			change(t, u)
			if f := u.Quiet(t.Context()); f != (Found{}) {
				t.Errorf("found %+v", f)
			}
		})
	}
}

func TestOldOfferCannotReplaceAnotherInstallation(t *testing.T) {
	u, program := release(t, "")
	offer := u.Look(t.Context())
	if !offer.Newer {
		t.Fatal(offer)
	}
	next := program + ".next"
	if err := os.WriteFile(next, []byte("newer installation"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(next, program); err != nil {
		t.Fatal(err)
	}
	if e := last(t, u.Install(t.Context(), offer.Version)); !e.Failed || inFolder(t, program)["marshal"] != "newer installation" {
		t.Fatal("an old offer replaced another installation")
	}
}

func TestOlderThanPlaced(t *testing.T) {
	u, _ := release(t, "")
	u.placed = "v2.0.1"
	if e := last(t, u.Install(t.Context(), "v2.0.0")); !e.Failed {
		t.Fatal("downgraded the installed version")
	}
}

func TestOfflineDisablesUpdateRequests(t *testing.T) {
	u, program := release(t, "")
	t.Setenv("MARSHAL_CLOUD_ENDPOINT", " OFF ")
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1); w.WriteHeader(503) }))
	defer server.Close()
	u.API, u.Pages = server.URL, server.URL
	if u.Quiet(t.Context()).Newer || !u.Look(t.Context()).Failed || !last(t, u.Install(t.Context(), "v2.0.0")).Failed || hits.Load() != 0 || len(inFolder(t, program)) != 1 {
		t.Fatal("offline update reached the server")
	}
}

func TestAmbiguousReleaseIsRefused(t *testing.T) {
	u, program := release(t, "")
	for _, tag := range []string{"v0002.0.0", "v2.0.0\n", "v2.0.0-rc1", "v2.0.0/../", "v" + strings.Repeat("0", 100000) + "2.0.0"} {
		if u.compare(tag, "").Newer {
			t.Fatal("offered a malformed release")
		}
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "HEAD" {
			w.Header().Set("Location", "/releases/tag/v2.0.0")
			w.WriteHeader(500)
			return
		}
		fmt.Fprint(w, `{"tag_name":"v2.0.0"}garbage`)
	}))
	defer server.Close()
	u.API, u.Pages = server.URL, server.URL
	if !u.Look(t.Context()).Failed || len(inFolder(t, program)) != 1 {
		t.Fatal("accepted a damaged response")
	}
}

func TestTwoInstallersAndAnOldClick(t *testing.T) {
	u, path := release(t, "")
	other := &Updater{Current: u.Current, API: u.API, Pages: u.Pages, program: replace.Capture(path, nil)}
	a, b := u.Install(t.Context(), "v2.0.0"), other.Install(t.Context(), "v2.0.0")
	first, second := last(t, a), last(t, b)
	if first.Done == second.Done {
		t.Fatal("expected one installation")
	}
	if second.Done {
		u, other = other, u
	}
	if !last(t, u.Install(t.Context(), "v2.0.0")).Done || !last(t, other.Install(t.Context(), "v2.0.0")).Failed || len(inFolder(t, path)) != 2 {
		t.Fatal("repeated install changed files")
	}
}

// Only the version that ran until the update is kept, and the user is told.
func TestOnlyTheLastVersionIsKept(t *testing.T) {
	u, program := release(t, "")
	original := isMarshal
	t.Cleanup(func() { isMarshal = original })
	isMarshal = func(path string) bool {
		data, _ := os.ReadFile(path)
		return strings.HasSuffix(string(data), "program")
	}
	for name, content := range map[string]string{
		"marshal.20200101-000000":           "the first program",
		"marshal.20200102-000000.123456789": "the second program",
		"marshal.20200103-000000":           "a file of the user",
		"marshal.program":                   "another program",
	} {
		if err := os.WriteFile(filepath.Join(filepath.Dir(program), name), []byte(content), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	var lines []string
	for e := range u.Install(t.Context(), "v2.0.0") {
		if e.Failed {
			t.Fatal(e.Line)
		}
		lines = append(lines, e.Line)
	}
	files := inFolder(t, program)
	kept := ""
	for name, content := range files {
		if content == oldProgram {
			kept = name
		}
	}
	if len(files) != 4 || files["marshal"] != newProgram || kept == "" ||
		files["marshal.20200103-000000"] != "a file of the user" || files["marshal.program"] != "another program" {
		t.Errorf("the folder holds %v", files)
	}
	folder, err := filepath.EvalSymlinks(filepath.Dir(program))
	if err != nil {
		t.Fatal(err)
	}
	want := "The version you had is kept as " + filepath.Join(folder, kept) + ". Versions kept by earlier updates were removed."
	if !strings.Contains(strings.Join(lines, "\n"), want) {
		t.Errorf("the user was told %q, want %q", lines, want)
	}
}

func TestFailedUpdateKeepsEarlierVersions(t *testing.T) {
	u, program := release(t, strings.Repeat("0", 64))
	original := isMarshal
	t.Cleanup(func() { isMarshal = original })
	isMarshal = func(string) bool { return true }
	for _, name := range []string{"marshal.20200101-000000", "marshal.20200102-000000"} {
		if err := os.WriteFile(filepath.Join(filepath.Dir(program), name), []byte("an earlier program"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if e := last(t, u.Install(t.Context(), "v2.0.0")); !e.Failed || len(inFolder(t, program)) != 3 {
		t.Fatalf("ended with %+v and %v", e, inFolder(t, program))
	}
}

// After an update without a restart, the version that still runs is an earlier
// kept one. A second update must not remove it.
func TestSecondUpdateKeepsTheRunningVersion(t *testing.T) {
	u, program := release(t, "")
	u.placed = "v1.9.5"
	original := isMarshal
	t.Cleanup(func() { isMarshal = original })
	isMarshal = func(string) bool { return true }
	running := "marshal.20200101-000000"
	if err := os.WriteFile(filepath.Join(filepath.Dir(program), running), []byte("the running program"), 0o755); err != nil {
		t.Fatal(err)
	}
	for e := range u.Install(t.Context(), "v2.0.0") {
		if e.Failed || strings.Contains(e.Line, "were removed") {
			t.Error(e.Line)
		}
	}
	if files := inFolder(t, program); len(files) != 3 || files[running] != "the running program" {
		t.Errorf("the folder holds %v", files)
	}
}
