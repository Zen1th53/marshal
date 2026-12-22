package tui

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
)

const (
	// branchFactsEvery is how often the branch and its changes are read again
	// while a screen asks for them. In a large repository, where one reading
	// takes long, it is branchFactsShare times that long.
	branchFactsEvery = 15 * time.Second
	branchFactsShare = 20
	// pullRequestEvery is how often gh is asked about the same branch.
	pullRequestEvery = 3 * time.Minute
	pullRequestLimit = 15 * time.Second
)

// branchState is the branch element of the status line. A paint takes what is
// there and never waits for a program.
type branchState struct {
	mu      sync.Mutex
	root    string
	facts   vm.RepoStatus
	next    time.Time
	reading bool
	askedOf string // the root and branch that gh was last asked about
	asked   time.Time
}

// branchFacts is what the last reading said about the project's checkout. It
// starts another one in the background when that is old.
func (w *Workspace) branchFacts() vm.RepoStatus {
	root := w.providerRoot()
	s := &w.v2m.branch
	s.mu.Lock()
	defer s.mu.Unlock()
	if root != s.root {
		s.root, s.facts, s.next = root, vm.RepoStatus{}, time.Time{}
	}
	if root != "" && !s.reading && !time.Now().Before(s.next) {
		s.reading = w.startBackground(context.Background(), func(ctx context.Context) { w.readBranchFacts(ctx, root) })
	}
	return s.facts
}

func (w *Workspace) readBranchFacts(ctx context.Context, root string) {
	s := &w.v2m.branch
	defer func() {
		s.mu.Lock()
		s.reading = false
		s.mu.Unlock()
	}()
	began := time.Now()
	gitCtx, cancel := context.WithTimeout(ctx, launchScanPartTimeout)
	facts, attached := readCheckout(gitCtx, root)
	cancel()
	took := time.Since(began)

	key := root + "\x00" + facts.Branch
	s.mu.Lock()
	ask := attached && (key != s.askedOf || time.Since(s.asked) >= pullRequestEvery)
	if key == s.askedOf {
		facts.PullRequest = s.facts.PullRequest
	}
	if ask {
		s.askedOf, s.asked = key, time.Now()
	}
	s.mu.Unlock()
	w.keepBranchFacts(root, facts, took)
	if ask {
		facts.PullRequest = openPullRequest(ctx, root)
		w.keepBranchFacts(root, facts, took)
	}
}

func (w *Workspace) keepBranchFacts(root string, facts vm.RepoStatus, took time.Duration) {
	s := &w.v2m.branch
	s.mu.Lock()
	changed := s.root == root && !reflect.DeepEqual(s.facts, facts)
	if s.root == root {
		s.facts, s.next = facts, time.Now().Add(max(branchFactsEvery, branchFactsShare*took))
	}
	s.mu.Unlock()
	if changed {
		w.requestRepaint()
	}
}

// readCheckout reads the branch and what differs from its last commit. What git
// does not answer stays unknown. attached is false when no branch is checked out.
func readCheckout(ctx context.Context, root string) (r vm.RepoStatus, attached bool) {
	line := func(args ...string) string {
		out, err := scanGitOutput(ctx, root, args...)
		if err != nil {
			return ""
		}
		return strings.TrimSpace(string(out))
	}
	if r.Branch = line("symbolic-ref", "--short", "-q", "HEAD"); r.Branch != "" {
		attached = true
	} else if head := line("rev-parse", "--short", "HEAD"); head != "" {
		r.Branch = "detached " + head
	} else {
		return r, false
	}
	if out, err := scanGitOutput(ctx, root, "status", "--porcelain"); err == nil {
		dirty := 0
		for l := range strings.Lines(string(out)) {
			if strings.TrimSpace(l) != "" {
				dirty++
			}
		}
		r.Dirty = &dirty
	}
	// A new repository has no commit to compare with.
	if out, err := scanGitOutput(ctx, root, "diff", "--numstat", "--no-ext-diff", "--no-textconv", "HEAD", "--"); err == nil {
		added, removed := 0, 0
		for l := range strings.Lines(string(out)) {
			if f := strings.SplitN(l, "\t", 3); len(f) == 3 {
				a, _ := strconv.Atoi(f[0]) // "-" for a binary file, which has no lines
				d, _ := strconv.Atoi(f[1])
				added, removed = added+a, removed+d
			}
		}
		r.Added, r.Removed = &added, &removed
	}
	return r, attached
}

// openPullRequest is the number of the open pull request of the checked-out
// branch, as the owner's own gh gives it; 0 when gh is missing, not signed in,
// offline or knows none. A repository without a remote has none to ask about.
func openPullRequest(ctx context.Context, root string) int {
	path, err := lookPath("gh")
	if err != nil || !filepath.IsAbs(path) {
		return 0
	}
	ctx, cancel := context.WithTimeout(ctx, pullRequestLimit)
	defer cancel()
	if remotes, err := scanGitOutput(ctx, root, "remote"); err != nil || strings.TrimSpace(string(remotes)) == "" {
		return 0
	}
	cmd := exec.CommandContext(ctx, path, "pr", "view", "--json", "number,state")
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "GH_PROMPT_DISABLED=1", "GH_NO_UPDATE_NOTIFIER=1", "GIT_TERMINAL_PROMPT=0", "NO_COLOR=1")
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil {
		return 0
	}
	var pr struct {
		Number int    `json:"number"`
		State  string `json:"state"`
	}
	if json.Unmarshal(out, &pr) != nil || pr.State != "OPEN" {
		return 0
	}
	return max(0, pr.Number)
}
