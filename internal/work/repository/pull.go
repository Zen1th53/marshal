package repository

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// longest is how long GitHub's program may take.
const longest = 15 * time.Second

// PullRequest is the number of the open pull request of the open branch, or 0. It asks
// gh, the program of GitHub with the user's own sign-in, and only reads. told is false
// when gh was cut off by ctx; without gh, a sign-in or a network the answer is 0.
func PullRequest(ctx context.Context, folder string) (number int, told bool) {
	path, err := exec.LookPath("gh")
	if err != nil || !filepath.IsAbs(path) {
		return 0, true
	}
	limited, cancel := context.WithTimeout(ctx, longest)
	defer cancel()
	cmd := exec.CommandContext(limited, path, "pr", "view", "--json", "number,state")
	cmd.Dir = folder
	cmd.Env = append(os.Environ(), "GH_PROMPT_DISABLED=1", "GH_NO_UPDATE_NOTIFIER=1", "GIT_TERMINAL_PROMPT=0", "NO_COLOR=1")
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil {
		return 0, ctx.Err() == nil
	}
	return open(out), true
}

// open reads gh's answer. A pull request that is closed or merged does not count.
func open(answer []byte) int {
	var pr struct {
		Number int    `json:"number"`
		State  string `json:"state"`
	}
	if json.Unmarshal(answer, &pr) != nil || pr.State != "OPEN" {
		return 0
	}
	return max(0, pr.Number)
}
