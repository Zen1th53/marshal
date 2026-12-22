package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/model"
)

func init() {
	registerSessionOperation(findSessionFiles)
}

var messageFilesByRoot sync.Map // of *MessageFiles

// projectMessageFiles is the project's one finder: it keeps the listing that
// each key the owner types would make again.
func projectMessageFiles(root string) (*MessageFiles, error) {
	if files, ok := messageFilesByRoot.Load(root); ok {
		return files.(*MessageFiles), nil
	}
	files, err := NewMessageFiles(root)
	if err != nil {
		return nil, err
	}
	kept, _ := messageFilesByRoot.LoadOrStore(root, files)
	return kept.(*MessageFiles), nil
}

func findSessionFiles(ctx context.Context, h *ExecutionHost, _ control.SessionCommand, op control.FindFiles) (control.SessionReply, error) {
	files, err := projectMessageFiles(h.runtime.ProjectRoot())
	if err != nil {
		return control.SessionReply{}, fmt.Errorf("%w: %w", model.ErrUnavailable, err)
	}
	limit := op.Limit
	if limit == 0 {
		limit = messageFindDefault
	}
	limit = min(limit, messageFindMax-1)
	found, err := files.Find(ctx, op.Query, limit+1)
	if err != nil {
		if ctx.Err() != nil {
			return control.SessionReply{}, ctx.Err()
		}
		return control.SessionReply{}, fmt.Errorf("%w: %w", model.ErrUnavailable, err)
	}
	matches := &control.FileMatches{Files: []control.ProjectPath{}, More: len(found) > limit}
	for _, name := range found[:min(len(found), limit)] {
		if path := control.ProjectPath(strings.TrimSuffix(name, "/")); path.Valid() {
			matches.Files = append(matches.Files, path)
		}
	}
	return control.SessionReply{Files: matches}, nil
}

// providerCommandText reports a message that is a command of the provider, such
// as "/compact". A path has more than one slash.
func providerCommandText(text string) bool {
	word, _, _ := strings.Cut(strings.TrimSpace(text), " ")
	return len(word) > 1 && word[0] == '/' && !strings.Contains(word[1:], "/")
}

// withFiles adds the text of the files that a message of the owner names. The
// journal keeps the message as the owner wrote it. What cannot be added is named
// to the agent and to the owner, and does not hold the message back.
func (d *hostedDriver) withFiles(ctx context.Context, turn chattransport.Turn, how chattransport.Delivery) (chattransport.Turn, chattransport.Delivery, error) {
	if !turn.Owner {
		return turn, how, nil
	}
	d.mu.Lock()
	d.dropNoteLocked("message-files")
	if how.Steer == "" {
		d.dropNoteLocked("rule-refused")
	}
	d.mu.Unlock()
	if d.files == nil || !strings.Contains(turn.Text, "@") || providerCommandText(turn.Text) {
		return turn, how, nil
	}
	files, refused, err := d.files.Mentioned(ctx, turn.Text)
	if ctx.Err() != nil {
		return turn, how, chattransport.Refuse(ctx.Err())
	}
	var left []string
	for _, r := range refused {
		left = append(left, fmt.Sprintf("%s (%s)", chattransport.OneLine(r.Name, 200), r.Err))
	}
	if err != nil {
		reason := "the files could not be read"
		if errors.Is(err, ErrMessageFileList) {
			reason = ErrMessageFileList.Error()
		}
		left = append(left, reason)
	}
	embeds := d.SessionDriver.Capabilities().EmbeddedFiles
	var add strings.Builder
	for _, f := range files {
		switch {
		case f.NameOnly != "":
			fmt.Fprintf(&add, "\n%s: only its name is here (%s)\n", f.Path, f.NameOnly)
		case embeds:
			how.Attachments = append(how.Attachments, chattransport.Attachment{Name: f.Path, MediaType: "text/plain", Data: []byte(f.Text)})
		default:
			fmt.Fprintf(&add, "\n<file path=%q>\n%s\n</file>\n", f.Path, strings.TrimSuffix(f.Text, "\n"))
		}
	}
	if len(left) > 0 {
		list := strings.Join(left, "; ")
		fmt.Fprintf(&add, "\nNot included: %s\n", list)
		d.mu.Lock()
		d.noteLocked("message-files", "The message went out without the text of: "+list, "", "")
		d.mu.Unlock()
	}
	if add.Len() > 0 {
		turn.Text += "\n\nFiles that this message names, added by Marshal:\n" + add.String()
	}
	return turn, how, nil
}
