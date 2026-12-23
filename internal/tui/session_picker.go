package tui

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/authz"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/tui/board/widgets/chat"
	"github.com/Zen1th53/marshal/internal/webboard"
)

// This file is /sessions: the list of this project's conversations, drawn as a
// list the owner can type in, and what is done with the one they choose. The
// Marshal host has the list and carries everything out, so a terminal attached
// to it shows and does the same.

const sessionsUsage = "Usage: /sessions [new|open <conversation>|earlier|copy|back|pin <id>|unpin <id>|rename <id> <name>]"

// sessionOperation asks the host. A lost answer is asked for again with the same
// request, which the host carries out once.
func (w *Workspace) sessionOperation(ctx context.Context, session string, op control.SessionOperation) (control.SessionReply, error) {
	client, ok := w.executionClient.(control.SessionClient)
	if !ok || w.runtime == nil {
		return control.SessionReply{}, errNoChatHost
	}
	if w.executionHost != nil {
		local, err := w.runtime.OpenLocalControl(ctx)
		if err != nil {
			return control.SessionReply{}, err
		}
		ctx = local.Context(ctx)
	}
	command := control.SessionCommand{RequestID: uuid.NewString(), ProjectID: w.runtime.ProjectIdentity(), Session: session, Operation: op}
	lost := 0
	for {
		reply, err := client.SessionOperation(ctx, command)
		if err == nil && reply.State != control.Accepted {
			return reply, nil
		}
		if err != nil {
			if lost++; lost > clientChatRetry || ctx.Err() != nil || hostAnswered(err) {
				return control.SessionReply{}, &chatRefusal{chattransport.OneLine(RedactContent(err.Error(), nil), 300)}
			}
		}
		select {
		case <-ctx.Done():
			return control.SessionReply{}, ctx.Err()
		case <-time.After(clientChatPause):
		}
	}
}

// hostAnswered tells a refusal of the host from a lost answer.
func hostAnswered(err error) bool {
	for _, kind := range []error{model.ErrInvalid, model.ErrConflict, model.ErrNotFound, model.ErrUnavailable, model.ErrPolicyDenied, model.ErrApprovalRequired, authz.ErrDenied} {
		if errors.Is(err, kind) {
			return true
		}
	}
	return false
}

func (h *CommandHandler) handleSessions(ctx context.Context, args []string) (string, error) {
	w := h.ws
	switch {
	case len(args) == 0, len(args) == 2 && (args[0] == "open" || args[0] == "pin" || args[0] == "unpin"):
	case len(args) >= 3 && args[0] == "rename":
	case len(args) == 1 && (args[0] == "new" || args[0] == "earlier" || args[0] == "copy" || args[0] == "back"):
	default:
		return sessionsUsage, nil
	}
	if _, ok := w.executionClient.(control.SessionClient); !ok {
		if len(args) != 0 {
			return "", errNoChatHost
		}
		return h.handleSessionInventory(ctx, "")
	}
	if len(args) == 0 {
		return w.listConversations(ctx)
	}
	switch args[0] {
	case "new":
		out, err := w.handleViewChat(ctx, []string{"new"})
		if err == nil {
			w.focusOpened(ctx)
		}
		return out, err
	case "pin", "unpin", "rename":
		var op control.LabelSession
		if args[0] == "rename" {
			name := strings.Join(args[2:], " ")
			if redactChatText(name, w.consoleThreadSecrets()) != name {
				return "", errors.New("choose a name without private information")
			}
			op.OwnName = &name
		} else {
			pin := args[0] == "pin"
			op.Pinned = &pin
		}
		if _, err := w.sessionOperation(ctx, args[1], op); err != nil {
			return "", err
		}
		return w.listConversations(ctx)
	case "earlier":
		return w.openKeptChat(ctx)
	case "open":
		return w.changeConversation(ctx, args[1], control.ResumeSession{}, "The conversation is open.")
	}
	open := loadChatBinding(w.providerRoot()).Conversation
	switch {
	case open == "":
		return "", errors.New("no conversation is open; choose one with /sessions first")
	case args[0] == "copy":
		return w.copyConversation(ctx, open)
	}
	return w.listMessages(ctx, open)
}

// changeConversation carries out an operation after which a conversation is
// open, and returns when this window draws it.
func (w *Workspace) changeConversation(ctx context.Context, session string, op control.SessionOperation, done string) (string, error) {
	if w.attachedWindow() {
		defer w.holdSaidForChoice()()
	}
	before := loadChatBinding(w.providerRoot()).Conversation
	reply, err := w.sessionOperation(ctx, session, op)
	if err != nil {
		return "", err
	}
	if reply.Session != nil && reply.Session.Own && w.drawsLists(ctx) {
		_, err := w.showHandSession(ctx, *reply.Session, nil)
		return "Your own conversation with " + providerDisplayName(string(reply.Session.Provider)) + " is open. F11 returns to Marshal.", err
	}
	if w.attachedWindow() && reply.Session != nil {
		if err := w.waitForConversation(ctx, string(reply.Session.Session)); err != nil {
			w.leftWaiting(ctx, before)
			return "", err
		}
	}
	w.focusOpened(ctx)
	return w.withLeftWaiting(ctx, done, before), nil
}

// focusOpened lets the owner type into the conversation they have just opened
// here, unless they have begun something else.
func (w *Workspace) focusOpened(ctx context.Context) {
	if w.drawsLists(ctx) {
		w.postUI(ctx, func() {
			if !w.composing() && !w.palette.IsOpen() && w.nativeChatActive() {
				w.focusNativeChat(true)
			}
		})
	}
	w.requestRepaint()
}

func (w *Workspace) copyConversation(ctx context.Context, session string) (string, error) {
	return w.changeConversation(ctx, session, control.CopySession{}, "This is a copy of the conversation. The first one is still in /sessions.")
}

// drawsLists reports that a list can be put on the owner's screen. An order from
// the Web Board gets its answer as text there.
func (w *Workspace) drawsLists(ctx context.Context) bool {
	return w.palette != nil && w.uiEvents != nil && w.boardVisible() && commandSourceOf(ctx) != commandSourceWeb
}

func (w *Workspace) listConversations(ctx context.Context) (string, error) {
	reply, err := w.sessionOperation(ctx, "", control.ListSessions{})
	if err != nil {
		return "", fmt.Errorf("the conversations of this project cannot be read: %w", err)
	}
	if reply.Sessions == nil {
		return "", errors.New("the Marshal host sent no list of conversations")
	}
	rows := w.conversationRows(reply.Sessions)
	if !w.drawsLists(ctx) {
		return conversationText(reply.Sessions), nil
	}
	return w.offerList(ctx, paletteList{title: "CONVERSATIONS", hint: "Enter choose", empty: "no such conversation"}, rows)
}

// offerList draws rows to choose from, unless the owner has begun something else.
func (w *Workspace) offerList(ctx context.Context, list paletteList, rows []PaletteAction) (string, error) {
	shown := make(chan bool, 1)
	if !w.postUI(ctx, func() {
		free := !w.composing() && !w.completionOpen && !w.palette.IsOpen() && !w.marshalPickerOpen() && !w.pickerOpen() &&
			!w.boardConfirmArmed() && !w.inboxView.Confirming()
		if free {
			w.closeBoardAnswer()
			w.palette.OpenList(list, rows)
			w.syncMouseMode()
		}
		w.requestRepaint()
		shown <- free
	}) {
		return "", ctx.Err()
	}
	select {
	case ok := <-shown:
		if !ok {
			return "The list was not opened, because something else is open. Type the command again.", nil
		}
		return "Choose with ↑↓ and Enter, or type to search. Esc closes the list.", nil
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func (w *Workspace) conversationRows(list *control.SessionList) []PaletteAction {
	command := func(line string) func(*Workspace, context.Context) {
		return func(w *Workspace, ctx context.Context) { w.runCommand(ctx, line) }
	}
	rows := []PaletteAction{{ID: "sessions.new", Category: "new", Title: "Start a new conversation", Run: command("/sessions new")}}
	drawn := loadChatBinding(w.providerRoot()).Conversation
	refused := ""
	for _, s := range list.Sessions {
		if drawn == "" || string(s.Session) != drawn || s.Open == nil || !*s.Open {
			continue
		}
		copies, back := s.Copy != nil && *s.Copy, s.Rewind != nil && *s.Rewind
		if copies {
			rows = append(rows, PaletteAction{ID: "sessions.copy", Category: "copy", Title: "Copy the open conversation", Run: command("/sessions copy"),
				Reason: "The copy has the same history; the first one stays as it is."})
		}
		if back {
			rows = append(rows, PaletteAction{ID: "sessions.back", Category: "back", Title: "Go back to an earlier message", Run: command("/sessions back"),
				Reason: "Only the conversation goes back. Files stay as they are."})
		}
		name := providerDisplayName(string(s.Provider))
		switch {
		case !copies && !back:
			refused = name + " offers no copying or going back"
		case !copies:
			refused = name + " offers no copying here"
		case !back:
			refused = name + " offers no going back here"
		}
	}
	for _, s := range list.Sessions {
		row := PaletteAction{ID: "sessions.open/" + string(s.Session), Category: string(s.Provider), Title: conversationTitle(s), Shortcut: conversationTime(s.UpdatedAt, time.Now())}
		open := s.Open != nil && *s.Open
		switch why := string(s.Recovery.Reason); s.Recovery.State {
		case "lost":
			row.Shortcut, row.Reason = "interrupted", "Marshal ended while it was open. Enter continues it."
		case "cut-off", "refused", "unreadable":
			row.Shortcut, row.Reason = "not continued", "It was not continued. Enter tries again."
			if why != "" {
				row.Reason = "Not continued: " + chattransport.OneLine(why, 160)
			}
		}
		if open {
			row.Shortcut = "open now"
		}
		if open && string(s.Session) == drawn {
			row.Run = func(w *Workspace, ctx context.Context) { w.openChatFromBoard(ctx) }
		} else {
			row.Run = command("/sessions open " + string(s.Session))
		}
		rows = append(rows, row)
		id := string(s.Session)
		verb, action := "Pin", "pin"
		if s.Pinned {
			verb, action = "Unpin", "unpin"
		}
		rows = append(rows, PaletteAction{ID: "sessions.pin/" + id, Category: "manage", Title: verb + " · " + row.Title, Run: command("/sessions " + action + " " + id)},
			PaletteAction{ID: "sessions.rename/" + id, Category: "manage", Title: "Rename · " + row.Title, Run: func(w *Workspace, _ context.Context) {
				if w.composer.Text() != "" {
					w.setOutput("Finish your draft before renaming a conversation.", true)
					return
				}
				w.focusNativeChat(false)
				w.openSay()
				w.composer.SetText("/sessions rename " + id + " ")
				w.setOutput("Type the new name and press Enter.", false)
			}})
	}
	if list.More {
		rows = append(rows, PaletteAction{ID: "sessions.more", Category: "more", Title: "Older conversations are not shown", Disabled: true, Reason: "The list has the newest ones."})
	}
	for i, note := range list.Notes {
		text := chattransport.OneLine(string(note), 500)
		rows = append(rows, PaletteAction{ID: fmt.Sprintf("sessions.note/%d", i), Category: "note", Title: text, Disabled: true, Reason: text})
	}
	if refused != "" {
		rows = append(rows, PaletteAction{ID: "sessions.refused", Category: "note", Title: refused, Disabled: true, Reason: refused})
	}
	return rows
}

func conversationTitle(s control.SessionEntry) string {
	title := chattransport.OneLine(string(s.OwnName), 200)
	if title == "" {
		title = chattransport.OneLine(string(s.Title), 200)
	}
	if title == "" {
		title = "Without a title"
	}
	if s.Pinned {
		return "Pinned · " + title
	}
	return title
}

func conversationTime(at, now time.Time) string {
	if at.IsZero() {
		return ""
	}
	at, now = at.Local(), now.Local()
	switch {
	case at.Format(time.DateOnly) == now.Format(time.DateOnly):
		return at.Format("15:04")
	case at.Year() == now.Year():
		return at.Format("2 Jan 15:04")
	}
	return at.Format("2 Jan 2006")
}

func conversationText(list *control.SessionList) string {
	var b strings.Builder
	if len(list.Sessions) == 0 {
		b.WriteString("This project has no conversation yet.\n")
	} else {
		fmt.Fprintf(&b, "Conversations of this project (%d):\n", len(list.Sessions))
	}
	for _, s := range list.Sessions {
		state := conversationTime(s.UpdatedAt, time.Now())
		if s.Open != nil && *s.Open {
			state = "open now"
		} else if s.Recovery.State != "" {
			state += ", not continued"
		}
		fmt.Fprintf(&b, "  %s · %s · %s\n    /sessions open %s\n", conversationTitle(s), providerDisplayName(string(s.Provider)), state, s.Session)
	}
	if list.More {
		b.WriteString("  Older conversations are not shown.\n")
	}
	for _, note := range list.Notes {
		fmt.Fprintf(&b, "  %s\n", chattransport.OneLine(string(note), 500))
	}
	return b.String()
}

// rewindPages is how many pages of a conversation pastMessages reads.
const rewindPages = 20

// pastMessages are the owner's messages of a conversation, the newest first.
func pastMessages(ask func(control.SessionOperation) (control.SessionReply, error)) ([]webboard.PastMessage, error) {
	var records []control.JournalRecord
	before := uint64(math.MaxInt64)
	for range rewindPages {
		reply, err := ask(control.ReadJournal{Before: before, Limit: control.MaxSessionPage})
		if err != nil {
			return nil, err
		}
		if reply.Journal == nil {
			return nil, errors.New("the Marshal host sent no conversation")
		}
		page := reply.Journal.Records
		records = append(slices.Clone(page), records...)
		if len(page) == 0 || page[0].Seq <= 1 || page[0].Seq >= before || reply.Journal.CutHere {
			break
		}
		before = page[0].Seq
	}
	var past []webboard.PastMessage
	seen := map[control.Ref]bool{}
	for _, r := range records {
		text := nativeChatVisibleText(string(r.Text))
		if r.State == "" || r.Own || seen[r.Turn] || strings.TrimSpace(text) == "" {
			continue
		}
		seen[r.Turn] = true
		past = append(past, webboard.PastMessage{Turn: r.Turn, Text: chattransport.OneLine(text, 200), At: r.At})
	}
	slices.Reverse(past)
	return past, nil
}

// listMessages offers the owner's messages of a conversation, the newest first.
func (w *Workspace) listMessages(ctx context.Context, session string) (string, error) {
	past, err := pastMessages(func(op control.SessionOperation) (control.SessionReply, error) {
		return w.sessionOperation(ctx, session, op)
	})
	if err != nil {
		return "", err
	}
	var rows []PaletteAction
	for _, m := range past {
		turn := m.Turn
		rows = append(rows, PaletteAction{ID: "sessions.back/" + string(turn), Category: "before", Title: m.Text, Shortcut: conversationTime(m.At, time.Now()),
			Reason: "Goes on from before this message. Files stay as they are.",
			Run: func(w *Workspace, ctx context.Context) {
				w.runCommandFunc(ctx, "/sessions back", func(ctx context.Context) (string, error) {
					return w.changeConversation(ctx, session, control.RewindSession{Turn: turn},
						"The conversation is back before that message. Files were not changed; the longer one is still in /sessions.")
				})
			}})
	}
	if len(rows) == 0 {
		return "", errors.New("this conversation has no message to go back to")
	}
	if !w.drawsLists(ctx) {
		return "", errors.New("choose the message in Marshal's terminal, with /sessions back")
	}
	return w.offerList(ctx, paletteList{title: "GO BACK TO BEFORE", hint: "Enter go back", empty: "no such message"}, rows)
}

// claudeDeleted reports that Claude keeps this project's conversations here and
// this one is not among them. Claude itself says so only after its start. When
// there is no folder, or it cannot be read, nothing is known.
func claudeDeleted(root, session string) bool {
	dir, err := nativeChatHistoryDir(root)
	if err != nil || !nativeSessionID.MatchString(session) {
		return false
	}
	if _, err := os.ReadDir(dir); err != nil {
		return false
	}
	_, err = os.Stat(filepath.Join(dir, session+".jsonl"))
	return errors.Is(err, os.ErrNotExist)
}

// journalChatHistory is the end of a conversation as Marshal's journal has it,
// for a chat whose provider keeps no text that Marshal can read.
func (w *Workspace) journalChatHistory(ctx context.Context, conversation string, limit int) []chat.Entry {
	reply, err := w.sessionOperation(ctx, conversation, control.ReadJournal{Before: math.MaxInt64, Limit: control.MaxSessionPage})
	if err != nil || reply.Journal == nil {
		return nil
	}
	entries, _ := journalChatEntries(reply.Journal.Records)
	return entries[max(0, len(entries)-limit):]
}

// openEarlierChatLocked makes an earlier conversation the Marshal's. Everything
// that can refuse is looked at first, and when the provider does not continue
// it, the conversation that was open comes back. A new one is never begun
// instead. The caller holds chatBinding.launchMu.
func (w *Workspace) openEarlierChatLocked(ctx context.Context, root, id string) (app.HostConversation, error) {
	none := app.HostConversation{}
	chosen, kept := w.keptConversation(root, id)
	if kept {
		pane := loadChatBinding(root).Earlier.Pane
		if err := oldWindowOpen(root, pane, " Close it, type /view chat closed, then /sessions earlier again."); err != nil {
			return none, fmt.Errorf("%w: %w", model.ErrUnavailable, err)
		}
	} else {
		var err error
		if chosen, err = w.executionHost.EarlierConversation(ctx, id); err != nil {
			return none, err
		}
	}
	provider := canonicalNeutralProvider(chosen.Provider)
	current, note := w.chooseMarshalProvider(ctx)
	switch {
	case current == "":
		return none, fmt.Errorf("%w: %s", model.ErrUnavailable, note)
	case provider != canonicalNeutralProvider(current):
		return none, fmt.Errorf("%w: this conversation is with %s and the Marshal is %s now; change it with /marshal model, then open the conversation again",
			model.ErrConflict, providerDisplayName(chosen.Provider), providerDisplayName(current))
	case chosen.ProviderSession == "":
		return none, fmt.Errorf("%w: %s never named this conversation, so there is nothing to continue", model.ErrUnavailable, providerDisplayName(chosen.Provider))
	}
	if provider == "claude" && claudeDeleted(root, chosen.ProviderSession) {
		return none, fmt.Errorf("%w: Claude no longer has this conversation; it may have been deleted", model.ErrNotFound)
	}
	view := w.hostedView()
	if view != nil && view.Conversation().State().Turn != "" {
		return none, fmt.Errorf("%w: the Marshal is still working on a message; wait for its answer or stop it first", model.ErrConflict)
	}
	m := w.marshalSession()
	var err error
	m.mu.Lock()
	if m.marshalStepLocked() {
		err = m.busyErrorLocked("chat")
	}
	m.mu.Unlock()
	if err != nil {
		return none, fmt.Errorf("%w: %w", model.ErrConflict, err)
	}
	if err := oldChatStillOpen(root); err != nil {
		return none, fmt.Errorf("%w: %w", model.ErrUnavailable, err)
	}

	before := loadChatBinding(root)
	next := before
	next.Provider, next.Conversation, next.SessionID, next.Chosen = provider, chosen.ID, chosen.ProviderSession, chosen.ProviderSession
	next.HistoryPath, next.HistoryBaseline = "", nil
	if err := saveChatBinding(root, next); err != nil {
		return none, err
	}
	w.leaveSaidConversation()
	w.stopNativeChat()
	err = w.startHostedChatLocked(byOwner(ctx))
	opened := w.hostedView()
	if err == nil && opened == nil {
		err = fmt.Errorf("%w: the conversation has ended", model.ErrUnavailable)
	}
	if err == nil {
		now := opened.Conversation().State().Conversation
		if now.ProviderSession == chosen.ProviderSession && (chosen.ID == "" || now.ID == chosen.ID) {
			return now, nil
		}
		w.stopNativeChat()
		err = fmt.Errorf("%w: another conversation opened in its place", model.ErrUnavailable)
	}
	// Back to what was open.
	if before.Sessions == nil {
		before.Sessions = map[string]chatProviderSession{}
	}
	if _, had := before.Sessions[provider]; !had {
		before.Sessions[provider] = chatProviderSession{} // replaces the choice
	}
	if undo := saveChatBinding(root, before); undo != nil {
		return none, errors.Join(err, undo)
	}
	if view != nil {
		if again := w.startHostedChatLocked(ctx); again != nil {
			w.reportMarshalStartFailure(again)
		}
	}
	return none, fmt.Errorf("%w: this conversation could not be opened: %w", model.ErrUnavailable, err)
}
