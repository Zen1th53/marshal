package tui

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/authz"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/tui/board/widgets/chat"
)

// The chat's input offers what the provider of the open conversation offers:
// its commands, models, thinking levels and modes. The host reports them, and
// carries out what the owner chooses. Nothing here is guessed: what the host has
// not reported is "not known yet".

// composerChat is the open conversation as the input line knows it.
type composerChat struct {
	id       string // "" while the host does not keep the conversation
	log      *consoleThreadLog
	facts    *control.SessionFacts
	provider string
}

func (w *Workspace) composerChat() composerChat {
	c := composerChat{log: w.consoleThreadCurrent()}
	w.chat.mu.Lock()
	c.provider = w.chat.provider
	w.chat.mu.Unlock()
	if c.log != nil {
		c.log.mu.Lock()
		if c.log.hosted {
			c.id, c.facts = c.log.session, c.log.facts
		}
		c.log.mu.Unlock()
	}
	if c.facts != nil && c.facts.Provider != "" {
		c.provider = string(c.facts.Provider)
	}
	return c
}

func (c composerChat) name() string {
	if name := marshalDisplayName(c.provider); name != "" {
		return name
	}
	return "The provider"
}

// reported says that the provider's process has told something about itself.
// Before that, "it cannot" would be a guess.
func (c composerChat) reported() bool {
	f := c.facts
	return f != nil && (f.CLIVersion != "" || f.Commands != nil || f.Model.Options != nil || f.Level.Options != nil || f.Mode.Options != nil)
}

// can is whether the provider offers something, nil while that is not known.
func (c composerChat) can(of func(control.Abilities) *bool) *bool {
	if !c.reported() {
		return nil
	}
	return of(c.facts.Can)
}

func canStop(a control.Abilities) *bool     { return a.Stop }
func canPictures(a control.Abilities) *bool { return a.Pictures }

// lacks is the one line about a list that is empty or not known.
func (c composerChat) lacks(what string, list []control.Choice) string {
	if list == nil {
		return "Not known yet: " + c.name() + " has not said which " + what + " it has in this conversation."
	}
	return c.name() + " does not offer a choice of " + what + " here."
}

// marshalAliases are commands of Marshal that its list leaves out, or offers
// only with some programs. Their names are Marshal's all the same.
var marshalAliases = []string{
	"/pause", "/resume", "/cancel", "/tasks", "/notify", "/approvals", "/sessions",
	"/mcp", "/plugin", "/plugins", "/fork", "/review", "/apply", "/search",
}

// marshalOwns reports a command of Marshal, with its slash.
func (w *Workspace) marshalOwns(name string) bool {
	name = strings.ToLower(name)
	if slices.Contains(marshalAliases, name) {
		return true
	}
	w.mu.RLock()
	defer w.mu.RUnlock()
	return slices.Contains(w.commandNames, name)
}

// providerTwin is how a command of the provider is typed when Marshal has one of
// the same name.
func providerTwin(provider, name string) string { return "/" + provider + ":" + name }

// marshalMeanings says what Marshal's commands do.
func marshalMeanings() map[string]string {
	meanings := map[string]string{}
	for _, c := range GlobalRegistry.All() {
		words := strings.Fields(c.TUISurface)
		if len(words) == 0 || !strings.HasPrefix(words[0], "/") {
			continue
		}
		if _, known := meanings[words[0]]; !known || len(words) == 1 {
			meanings[words[0]] = c.Name
		}
	}
	return meanings
}

// commandRows are Marshal's commands and the provider's, those that fit word
// best first. word has no slash.
func (w *Workspace) commandRows(c composerChat, word string) []composerRow {
	type ranked struct {
		composerRow
		rank int
	}
	var rows []ranked
	word = strings.ToLower(word)
	add := func(row composerRow, names ...string) {
		best := -1
		for _, name := range names {
			if rank := matchRank(strings.ToLower(name), word); rank >= 0 && (best < 0 || rank < best) {
				best = rank
			}
		}
		if best >= 0 {
			rows = append(rows, ranked{row, best})
		}
	}
	w.mu.RLock()
	own := slices.Clone(w.commandNames)
	w.mu.RUnlock()
	meanings := marshalMeanings()
	for _, name := range own {
		add(composerRow{text: name, detail: meanings[name], owner: "Marshal", insert: name}, name[1:])
	}
	if c.facts != nil {
		for _, p := range c.facts.Commands {
			name, names := "/"+string(p.Name), []string{string(p.Name)}
			if w.marshalOwns(name) {
				name = providerTwin(c.provider, string(p.Name))
				names = append(names, name[1:])
			}
			owner := c.name()
			if p.Kind == control.ProviderCommandSkill {
				owner += " skill"
			}
			add(composerRow{text: name, detail: string(p.Description), owner: owner, insert: name}, names...)
		}
	}
	slices.SortStableFunc(rows, func(a, b ranked) int { return cmp.Compare(a.rank, b.rank) })
	out := make([]composerRow, len(rows))
	for i, r := range rows {
		out[i] = r.composerRow
	}
	return out
}

// boardProviderCommands are the provider's commands that begin with word, and
// what each does, for the line that the Board's own editor holds in the Console.
func (w *Workspace) boardProviderCommands(word string) map[string]string {
	if !strings.HasPrefix(word, "/") {
		return nil
	}
	c, ok := w.consoleConversation()
	if !ok || c.facts == nil {
		return nil
	}
	found := map[string]string{}
	for _, p := range c.facts.Commands {
		name := "/" + string(p.Name)
		if w.marshalOwns(name) {
			if name = providerTwin(c.provider, string(p.Name)); !strings.Contains(word, ":") {
				continue // Marshal's own command of that name is in the list
			}
		}
		if strings.HasPrefix(strings.ToLower(name), strings.ToLower(word)) {
			found[name] = w.composerSafe(chattransport.OneLine(c.name()+": "+string(p.Description), 80))
		}
	}
	return found
}

// completionDescriptions says what each command of the Board's list does.
func (w *Workspace) completionDescriptions() map[string]string {
	text, caret := w.composer.Text(), w.composer.CursorPos()
	if len(w.completionActions) > 0 {
		// A heading stands at the first action of its group.
		groups := map[string]string{}
		for i, a := range w.completionActions {
			if i == 0 || w.completionActions[i-1].group != a.group {
				groups[a.Title] = a.group.name()
			}
		}
		return groups
	}
	all := w.completer.descriptionsFor(text, caret)
	maps.Copy(all, w.boardProviderCommands(text))
	return all
}

// consoleConversation is the conversation on the Console's screen, when the host
// keeps it.
func (w *Workspace) consoleConversation() (composerChat, bool) {
	if c := w.mountedConsole(); c == nil || c != w.consoleMount || !w.onBoardHome() || !w.nativeChatShown() {
		return composerChat{}, false
	}
	c := w.composerChat()
	return c, c.id != ""
}

// runProviderLine gives a line typed in the Board's editor to the provider when
// it is one of the commands the provider has named. Every other line is
// Marshal's to answer.
func (w *Workspace) runProviderLine(ctx context.Context, line string) bool {
	line = strings.TrimSpace(line)
	if !strings.HasPrefix(line, "/") || strings.ContainsAny(line, "\r\n") {
		return false
	}
	c, ok := w.consoleConversation()
	if !ok {
		return false
	}
	op, listed, ok := w.providerCommand(c, line)
	if !ok || !listed {
		return false
	}
	w.enterConversationBox()
	w.composerSaid(line)
	w.sendProviderCommand(ctx, c, line, op, true)
	return true
}

// composerCommands are the names that can be typed in this conversation.
func (w *Workspace) composerCommands(c composerChat) []string {
	w.mu.RLock()
	names := slices.Concat(w.commandNames, marshalAliases)
	w.mu.RUnlock()
	if c.facts != nil {
		for _, p := range c.facts.Commands {
			name := "/" + string(p.Name)
			if w.marshalOwns(name) {
				name = providerTwin(c.provider, string(p.Name))
			}
			names = append(names, name)
		}
	}
	return names
}

// nearestCommand is the command of names that a mistyped one was meant to be, ""
// when none is near. Its rule is the one of /marshal's own words, but in a short
// name only one letter may be wrong: with two, any short name is near.
func nearestCommand(typed string, names []string) string {
	typed = strings.ToLower(strings.TrimPrefix(typed, "/"))
	if typed == "" {
		return ""
	}
	names = slices.Clone(names)
	slices.Sort(names) // a name given twice would count as two
	names = slices.Compact(names)
	// Of two that are equally near, the one as long as the typed word comes
	// first: letters are swapped more often than left out.
	away := func(name string) int { return max(len(name)-1-len(typed), len(typed)-len(name)+1) }
	slices.SortStableFunc(names, func(a, b string) int { return cmp.Compare(away(a), away(b)) })
	bare := make([]string, len(names))
	for i, name := range names {
		bare[i] = strings.ToLower(strings.TrimPrefix(name, "/"))
	}
	near := commandTypoSuggestion(typed, bare, true)
	if near == "" || len(typed) < 4 && !strings.HasPrefix(near, typed) && marshalEditDistance(typed, near) > 1 {
		return ""
	}
	return names[slices.Index(bare, near)]
}

// matchRank is how well name fits what was typed: the whole name, its beginning,
// a part of it, or its letters in this order. -1 is not at all.
func matchRank(name, typed string) int {
	switch {
	case name == typed:
		return 0
	case strings.HasPrefix(name, typed):
		return 1
	case strings.Contains(name, typed):
		return 2
	case len(typed) < 2:
		return -1
	}
	rest := []rune(typed)
	for _, r := range name {
		if len(rest) > 0 && r == rest[0] {
			rest = rest[1:]
		}
	}
	if len(rest) > 0 {
		return -1
	}
	return 3
}

// providerCommand reads a typed line as a command for the provider. A bare name
// that Marshal has is Marshal's. listed is false for a name neither of them is
// known to have; the host then knows why.
func (w *Workspace) providerCommand(c composerChat, line string) (op control.RunProviderCommand, listed, ok bool) {
	word, arguments, _ := strings.Cut(line, " ")
	name := strings.TrimPrefix(word, "/")
	if c.id == "" || name == "" || name == word || strings.Contains(name, "/") {
		return op, false, false
	}
	has := func(name string) bool {
		return c.facts != nil && slices.ContainsFunc(c.facts.Commands, func(p control.ProviderCommand) bool { return string(p.Name) == name })
	}
	switch twin, of := strings.CutPrefix(name, c.provider+":"); {
	case w.marshalOwns(word):
		return op, false, false
	case has(name):
	case of:
		name = twin
	}
	op = control.RunProviderCommand{Command: control.Ref(name), Arguments: strings.TrimSpace(arguments)}
	return op, has(name), op.Validate() == nil
}

// sendProviderCommand gives the command to the host as a message of the owner.
func (w *Workspace) sendProviderCommand(ctx context.Context, c composerChat, line string, op control.RunProviderCommand, listed bool) {
	w.chat.mu.Lock()
	tr := w.chat.tr
	v := &w.chat.view
	if strings.TrimSpace(v.Text()) == line {
		v.Clear() // another draft in it stays
	}
	v.ScrollEnd()
	if listed {
		v.Append(chat.Entry{Role: chat.You, At: time.Now(), Text: line})
		v.SetThinking(true)
	}
	w.chat.mu.Unlock()
	w.startBackground(ctx, func(ctx context.Context) {
		reply, err := w.composerDo(ctx, c.id, op)
		switch {
		case err == nil && reply.Message != nil && reply.Message.State == "refused":
			err = fmt.Errorf("%w: %s did not take it", model.ErrConflict, c.name())
		case err == nil:
			return
		}
		if listed {
			w.nativeChatSendFailed(tr)
		}
		text := composerRefusal(err)
		if !listed && errors.Is(err, model.ErrInvalid) {
			text = fmt.Sprintf("Neither Marshal nor %s has a command /%s here. ", c.name(), op.Command)
			if near := nearestCommand(string(op.Command), w.composerCommands(c)); near != "" {
				text += "Did you mean " + near + "? Nothing was sent."
			} else {
				text += fmt.Sprintf("If it is one of %s's own, it works only in %s's own terminal.", c.name(), c.name())
			}
		} else if !listed && composerRefused(err) {
			text = fmt.Sprintf("/%s is not a command of Marshal, and it was not given to %s: %s", op.Command, c.name(), text)
		} else if composerRefused(err) {
			text = "Not sent: " + text
		} else {
			text = "It is not known whether " + line + " arrived: " + text + " Look at the conversation before you send it again."
		}
		if composerRefused(err) {
			w.giveBackDraft(line, nil)
		}
		w.chatNote(chat.Error, w.composerSafe(text))
	})
}

// giveBackDraft returns what was not sent to the input, unless the owner has
// written something else by now.
func (w *Workspace) giveBackDraft(text string, pictures []composerPicture) {
	w.chat.mu.Lock()
	if v := &w.chat.view; v.Text() == "" {
		v.SetDraft(text, len([]rune(text)))
	}
	w.chat.mu.Unlock()
	if len(pictures) > 0 {
		s := &w.chatLine
		s.mu.Lock()
		s.pictures = append(slices.Clone(pictures), s.pictures...)
		s.mu.Unlock()
	}
	w.requestRepaint()
}

func (w *Workspace) composerSafe(text string) string {
	return redactChatText(cleanBoard(text), w.consoleThreadSecrets())
}

// Host calls.

const (
	composerWait  = 90 * time.Second // a choice can wait for the agent
	composerPause = 250 * time.Millisecond
	composerTries = 3
)

// composerDo asks the host for one operation. A lost answer is asked for again
// under the same ID, which the host carries out once.
func (w *Workspace) composerDo(ctx context.Context, conversation string, op control.SessionOperation) (control.SessionReply, error) {
	var client control.SessionClient
	if w.executionHost != nil {
		client = w.executionHost
	} else if c, ok := w.executionClient.(control.SessionClient); ok {
		client = c
	}
	if client == nil || w.runtime == nil {
		return control.SessionReply{}, fmt.Errorf("%w: this window has no Marshal host", model.ErrUnavailable)
	}
	ctx, cancel := context.WithTimeout(w.hostOwnerContext(ctx), composerWait)
	defer cancel()
	command := control.SessionCommand{ProjectID: w.runtime.ProjectIdentity(), Session: conversation, Operation: op}
	if !command.Repeatable() {
		command.RequestID = chattransport.NewTurn("").ID
	}
	for lost := 0; ; {
		reply, err := client.SessionOperation(ctx, command)
		switch {
		case err == nil && reply.State != control.Accepted:
			return reply, nil
		case composerRefused(err):
			return reply, err
		case err != nil:
			if lost++; lost == composerTries {
				return reply, err
			}
		}
		select {
		case <-ctx.Done():
			return control.SessionReply{}, errors.New("the Marshal host gave no answer in time")
		case <-time.After(composerPause):
		}
	}
}

var composerRefusals = []error{model.ErrInvalid, model.ErrConflict, model.ErrNotFound, model.ErrUnavailable, authz.ErrDenied}

// composerRefused reports a definite no: nothing was done.
func composerRefused(err error) bool {
	return err != nil && slices.ContainsFunc(composerRefusals, func(no error) bool { return errors.Is(err, no) })
}

// composerRefusal is the host's reason without the kind of the error before it.
func composerRefusal(err error) string {
	text := err.Error()
	for _, no := range composerRefusals {
		text = strings.TrimPrefix(text, no.Error()+": ")
	}
	return strings.TrimSuffix(text, ".") + "."
}
