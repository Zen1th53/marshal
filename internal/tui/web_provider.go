package tui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/api"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/authz"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/webboard"
)

// webProviderControl lends the Web Board the provider's functions of the
// conversation that the host keeps.
func (w *Workspace) webProviderControl() webboard.ProviderControl {
	branch := w.webBranch()
	return webboard.ProviderControl{
		Do: w.conversationOperation, Send: w.sendWithPictures, Switch: w.webSwitchEngine,
		Here: func(ctx context.Context) webboard.ProviderPlace {
			w.mu.Lock()
			names := slices.Clone(w.commandNames)
			w.mu.Unlock()
			for i, name := range names {
				names[i] = strings.TrimPrefix(name, "/")
			}
			return webboard.ProviderPlace{Folder: w.providerRoot(), Branch: branch(ctx), Commands: webMarshalCommands, Names: names}
		},
	}
}

// webMarshalCommands are the lines that webSlashChat and webSentence run from the Web Board. A
// step of a task is offered by the page itself, as the button of that task.
var webMarshalCommands = []webboard.MarshalCommand{
	{Line: "/goal", Hint: "<sentence>", Meaning: "Say what this project should reach"},
	{Line: "/sessions", Meaning: "List the conversations of this project"},
	{Line: "/marshal build", Hint: "<task>", Meaning: "Build a task", Manual: true},
	{Line: "/marshal review", Hint: "<task>", Meaning: "Review a task", Manual: true},
	{Line: "/marshal merge", Hint: "<task>", Meaning: "Add a reviewed task to the project", Manual: true},
	{Line: "/marshal check", Meaning: "Run the final check of the merged work", Manual: true},
	{Line: "/marshal close", Meaning: "Deliver the merged work and close the run", Manual: true},
	{Line: "/marshal retry", Hint: "<task> [fresh-session]", Meaning: "Try a task again"},
	{Line: "/marshal cancel", Hint: "<task>", Meaning: "Cancel a task"},
	{Line: "/marshal drop", Hint: "<task>", Meaning: "Take a task out of the plan"},
	{Line: "/marshal stop", Hint: "<task or chat order>", Meaning: "Stop one task or one chat order"},
}

// webBranch reads the branch at most every few seconds, whatever number of pages
// asks for it.
func (w *Workspace) webBranch() func(context.Context) string {
	const keep = 5 * time.Second
	var mu sync.Mutex
	var branch string
	var read time.Time
	return func(ctx context.Context) string {
		mu.Lock()
		defer mu.Unlock()
		if time.Since(read) < keep {
			return branch
		}
		ctx, cancel := context.WithTimeout(ctx, keep)
		defer cancel()
		out, err := scanGitOutput(ctx, w.providerRoot(), "rev-parse", "--abbrev-ref", "HEAD")
		branch, read = strings.TrimSpace(string(out)), time.Now()
		if err != nil {
			branch = ""
		} else if branch == "HEAD" {
			branch = "detached"
		}
		return branch
	}
}

// sendWithPictures gives a message of the owner to the host together with
// pictures that the host already keeps. The message has the ID of the request,
// so a request that is repeated never sends it twice.
func (w *Workspace) sendWithPictures(ctx context.Context, conversation, request, text string, pictures []control.Ref) error {
	client := control.Client(w.executionClient)
	if w.executionHost != nil {
		client = w.executionHost
	}
	if client == nil || w.runtime == nil {
		return fmt.Errorf("%w: this Board has no Marshal host", model.ErrUnavailable)
	}
	ids := make([]string, len(pictures))
	for i, id := range pictures {
		ids[i] = string(id)
	}
	receipt, err := client.Submit(w.hostOwnerContext(ctx), control.Command{
		RequestID: request, IdempotencyKey: request, ProjectID: w.runtime.ProjectIdentity(), TargetID: conversation,
		Operation: control.ChatSend{Session: conversation, TurnID: request, Text: text, Attachments: strings.Join(ids, ",")},
	})
	switch {
	case errors.Is(err, api.ErrRuntimeNotRunning):
		return errors.New("Marshal's host did not answer")
	case errors.Is(err, authz.ErrDenied):
		return fmt.Errorf("%w: only the owner of this project can send it", model.ErrPolicyDenied)
	case err != nil:
		return err
	case receipt.State == control.Failed:
		return fmt.Errorf("%w: the Marshal did not take this message", model.ErrConflict)
	}
	return nil
}
