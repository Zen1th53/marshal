package tui

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/api"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/authz"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/testutil/testgit"
)

// pictureHost takes the messages that the Web Board sends with pictures.
type pictureHost struct {
	control.Client
	receipt control.Receipt
	err     error
	got     []control.Command
}

func (h *pictureHost) Submit(_ context.Context, c control.Command) (control.Receipt, error) {
	h.got = append(h.got, c)
	return h.receipt, h.err
}

// The Web Board says what became of a message with pictures, and sends it under
// the ID of the request, so that a repeated request is the same message.
func TestWebMessageWithPictures(t *testing.T) {
	w, _ := realControlWorkspace(t, "SESSION-web-pictures", false)
	broken := errors.New("connection reset")
	for _, tc := range []struct {
		name string
		host pictureHost
		want string // "" when it was taken
		is   error
	}{
		{name: "taken", host: pictureHost{receipt: control.Receipt{State: control.Accepted}}},
		{name: "no host answers", host: pictureHost{err: api.ErrRuntimeNotRunning}, want: "Marshal's host did not answer"},
		{name: "not the owner", host: pictureHost{err: authz.ErrDenied}, want: "only the owner of this project can send it", is: model.ErrPolicyDenied},
		{name: "the answer is lost", host: pictureHost{err: broken}, want: "connection reset", is: broken},
		{name: "not taken", host: pictureHost{receipt: control.Receipt{State: control.Failed}}, want: "the Marshal did not take this message", is: model.ErrConflict},
	} {
		t.Run(tc.name, func(t *testing.T) {
			host := tc.host
			w.executionClient = &host
			for range 2 {
				err := w.sendWithPictures(t.Context(), "chat-1", "request-1", "look at these", []control.Ref{"pic-a", "pic-b", "pic-c"})
				switch {
				case tc.want == "" && err != nil:
					t.Fatal(err)
				case tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)):
					t.Fatalf("the page reads %v, want %q", err, tc.want)
				case tc.is != nil && !errors.Is(err, tc.is):
					t.Fatalf("%v is not %v", err, tc.is)
				}
			}
			if len(host.got) != 2 || host.got[0] != host.got[1] {
				t.Fatalf("a repeated request is another message: %+v", host.got)
			}
			c := host.got[0]
			send, ok := c.Operation.(control.ChatSend)
			if !ok || c.RequestID != "request-1" || c.IdempotencyKey != "request-1" || c.TargetID != "chat-1" ||
				send.TurnID != "request-1" || send.Text != "look at these" || send.Attachments != "pic-a,pic-b,pic-c" {
				t.Fatalf("the host got %+v", c)
			}
		})
	}

	w.executionClient = nil
	if err := w.sendWithPictures(t.Context(), "chat-1", "request-2", "text", nil); !errors.Is(err, model.ErrUnavailable) {
		t.Fatalf("a Board without a host: %v", err)
	}
}

// The page shows the branch, "detached" without one and nothing outside a
// repository. Git is asked once for all pages that ask within a few seconds.
func TestWebBranch(t *testing.T) {
	git := func(t *testing.T, dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	committed := func(t *testing.T) string {
		dir := testgit.New(t).Path()
		git(t, dir, "commit", "--allow-empty", "-m", "first")
		git(t, dir, "checkout", "-b", "work/pictures")
		return dir
	}
	in := func(dir string) *Workspace {
		w := emptyBoardWorkspace(t)
		w.workDir = dir
		return w
	}
	t.Run("a branch", func(t *testing.T) {
		dir := committed(t)
		w := in(dir)
		read := w.webBranch()
		if got := read(t.Context()); got != "work/pictures" {
			t.Fatalf("branch %q", got)
		}
		git(t, dir, "checkout", "-b", "another")
		if got := read(t.Context()); got != "work/pictures" {
			t.Fatalf("asked Git again at once: %q", got)
		}
		if got := w.webBranch()(t.Context()); got != "another" {
			t.Fatalf("a new reader says %q", got)
		}
	})
	t.Run("a detached HEAD", func(t *testing.T) {
		dir := committed(t)
		git(t, dir, "checkout", "--detach")
		if got := in(dir).webBranch()(t.Context()); got != "detached" {
			t.Fatalf("branch %q", got)
		}
	})
	t.Run("no repository", func(t *testing.T) {
		if got := in(t.TempDir()).webBranch()(t.Context()); got != "" {
			t.Fatalf("branch %q", got)
		}
	})
}

// Every command the page offers is one that the Web Board's message box runs.
func TestWebOffersOnlyCommandsItRuns(t *testing.T) {
	for _, c := range webMarshalCommands {
		line := c.Line
		for _, part := range strings.Fields(c.Hint) {
			if strings.HasPrefix(part, "<") {
				line += " TASK-1"
				break
			}
		}
		if _, step := typedRunStep(strings.Fields(line)); !step && !webSlashChat(line) {
			t.Errorf("%q is offered and not run", line)
		}
		if c.Meaning == "" {
			t.Errorf("%q does not say what it does", line)
		}
	}
}
