package tui

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/tmux"
)

// marshalSlashSeq is what Enter sends the Board pane, instead of the chat,
// while the chat's input holds a /marshal line: a private CSI sequence no
// terminal sends, which the Board reads as KeyMarshalSlash.
var marshalSlashSeq = []string{"1b", "5b", "39", "30", "30", "32", "7e"} // ESC [ 9 0 0 2 ~

// The chat's Enter is decided inside tmux, at the moment of the key, never by
// the Board's polling: a normal Enter stays a tmux-native send-keys and does
// not pass through the Board. On every Enter in the chat pane a check reads
// the pane's own input line right then (waiting a moment for characters typed
// an instant before to be drawn), so speed of typing cannot matter, and a
// pasted line is checked the same way. Local commands and owner task orders
// go to the Board. A check that fails or cannot run sends plain Enter.
// The owner's text never reaches a command string: the check reads it from
// the pane inside a script that is fixed text.
const (
	// chatPaneOption marks the chat pane, so the shared key table's Enter acts
	// only there.
	chatPaneOption = "@marshal_chat_pane"
	// chatCheckOption holds the check command the Enter binding runs.
	chatCheckOption = "@marshal_enter_check"
	// chatSlashOption and chatSlashSeenOption are options earlier builds set;
	// they are unset at release.
	chatSlashOption     = "@marshal_slash"
	chatSlashSeenOption = "@marshal_slash_seen"
)

// chatEnterCheck is the check command: /bin/sh runs a fixed script on the pane
// id the key was typed in (a positional argument). The script has no single
// quote, backslash or "#", so it survives tmux's format expansion and any
// default shell (fish included); the no-break space Claude Code draws after
// its prompt marker is spelt out as its bytes.
func chatEnterCheck() string {
	bin := "tmux"
	if b, err := tmux.FindBinary(); err == nil && b != "" && !strings.ContainsAny(b, "'\"#%$`\\ \n") {
		bin = b
	}
	const nbsp = " "
	space := "( |" + nbsp + ")*"
	// The last prompt row among the bottom lines (border characters, then a
	// prompt marker) must start with /marshal: a transcript line quoting the
	// command does not count.
	prompt := "^( |" + nbsp + "|│|┃|║|[|])*(>|›|❯)"
	revokeCheck := ""
	if editionExtreme {
		revokeCheck = `if printf %s "$l" | LC_ALL=C grep -Eiq "` + prompt + space + credentialRevokePattern + space + `$"; then sleep 0.05; exit 0; fi; `
	}
	// The Board parses the full sentence after this preliminary match.
	orderCheck := `if printf %s "$l" | LC_ALL=C grep -Eiq "` + prompt + space + `(.*[ ,])?(` + chatOrderVerbs + `)[[:blank:]]"; then sleep 0.05; exit 0; fi; `
	script := `n=0; while [ "$n" -lt 4 ]; do ` +
		`l=$(LC_ALL=C ` + bin + ` capture-pane -p -t "$1" 2>/dev/null | LC_ALL=C grep -Ev "^[[:space:]]*$" | tail -n 8 | LC_ALL=C grep -E "` + prompt + `" | tail -n 1); ` +
		`if printf %s "$l" | LC_ALL=C grep -Eq "` + prompt + space + `/marshal( |` + nbsp + `|$)"; then sleep 0.05; exit 0; fi; ` +
		revokeCheck + orderCheck +
		// An empty or partially drawn command merits another short look.
		`if printf %s "$l" | LC_ALL=C grep -Eiq "` + prompt + space + `(/|/m|/ma|/mar|/mars|/marsh|/marsha|/marshal|m|me|mer|merg|merge|i|in|int|inte|integ|integr|integra|integrat|integrate)?$"; then n=$((n+1)); sleep 0.05; continue; fi; ` +
		`exit 1; done; exit 1`
	return "/bin/sh -c '" + script + "' sh '#{pane_id}'"
}

// bindChatEnter binds Enter in table for the chat pane. In the chat pane the
// check decides, at the key; in any other pane of the shared table Enter is the
// plain one.
func bindChatEnter(ctx context.Context, chat, table, board string) error {
	for option, value := range map[string]string{chatPaneOption: "1", chatCheckOption: chatEnterCheck()} {
		if _, err := tmux.RunCommand(ctx, "set-option", "-p", "-t", chat, option, value); err != nil {
			return err
		}
	}
	toBoard := "send-keys -t " + board + " -H " + strings.Join(marshalSlashSeq, " ")
	// Check input synchronously before running a shell that could delay an
	// early Enter until after the pane opens for the trust answer.
	inputOn := "#{!=:#{pane_input_off},1}"
	check := "'#{&&:#{" + chatPaneOption + "}," + inputOn + "}'"
	run := "if-shell \"#{E:" + chatCheckOption + "}\" \"" + toBoard + "\" \"send-keys Enter\""
	forward := "'if-shell -F \"" + inputOn + "\" \"send-keys Enter\"'"
	if err := tmux.BindWindowKey(ctx, chat, table, "Enter", "if-shell", "-F", check, "'"+run+"'", forward); err != nil {
		return err
	}
	chatEnterPanes.mu.Lock()
	chatEnterPanes.set[chat] = true
	chatEnterPanes.mu.Unlock()
	return nil
}

// chatEnterPanes are the panes bindChatEnter set options on, so the release
// finds them after the chat's window record is gone.
var chatEnterPanes = struct {
	mu  sync.Mutex
	set map[string]bool
}{set: map[string]bool{}}

// releaseChatKeys ends the chat's Enter diversion: the pane's options are
// unset and Enter, Escape and "/" are unbound in each given table, so no key
// is left that waits for a Board that is gone.
func releaseChatKeys(ctx context.Context, pane string, tables ...string) {
	if pane != "" {
		for _, option := range []string{chatPaneOption, chatCheckOption, chatSlashOption, chatSlashSeenOption, chatPopupOption} {
			_, _ = tmux.RunCommand(ctx, "set-option", "-pu", "-t", pane, option)
		}
		chatEnterPanes.mu.Lock()
		delete(chatEnterPanes.set, pane)
		chatEnterPanes.mu.Unlock()
	}
	for _, table := range tables {
		if table == "" {
			continue
		}
		for _, key := range []string{"Enter", "Escape", "/"} {
			_ = tmux.UnbindKey(ctx, table, key)
		}
	}
}

// releaseChat releases the diversion of every chat pane it was set on, in the
// shared workspace table and the dock's own, when the chat closes or quits.
func (w *Workspace) releaseChat() {
	chatEnterPanes.mu.Lock()
	panes := make([]string, 0, len(chatEnterPanes.set))
	for pane := range chatEnterPanes.set {
		panes = append(panes, pane)
	}
	chatEnterPanes.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	root := w.providerRoot()
	tables := []string{workspaceKeyTable(root), dockKeyTable(root)}
	for _, pane := range panes {
		releaseChatKeys(ctx, pane, tables...)
	}
	if len(panes) == 0 {
		releaseChatKeys(ctx, "", tables...)
	}
}

// armChatSlash records whether the chat's input holds a /marshal line, for
// the Board's hint only. tmux decides every Enter itself.
func (w *Workspace) armChatSlash(pane string, on bool) {
	w.dock.chatSlash.Store(on)
}

// submitChatSlash handles Enter in the chat for a local command:
// it reads the input fresh, runs the line as the Board's own command (the
// path a line typed on the Board takes) and clears the input, so the chat's
// CLI never sees it. Anything else typed gets its Enter as usual.
func (w *Workspace) submitChatSlash(ctx context.Context) {
	w.tmuxMu.Lock()
	var pane, provider string
	if a := w.tmuxActiveWins["marshal-chat"]; a != nil {
		pane, provider = a.paneID, a.provider
	}
	w.tmuxMu.Unlock()
	if pane == "" {
		return
	}
	tctx, cancel := context.WithTimeout(ctx, dockWait)
	defer cancel()
	frame, err := tmux.RunCommand(tctx, "capture-pane", "-p", "-t", pane)
	content, ok := "", false
	if err == nil {
		content, ok = chatComposer(string(frame))
	}
	submitted := strings.TrimSpace(content)
	line := submitted
	var refusal string
	merge, order := false, false
	if revoke := credentialRevokeCommand(content); revoke != "" {
		line = revoke
	} else if !ok || !typedMarshalCommand(content) {
		if ok && len(parseChatOrder(content)) > 0 {
			manual, modeErr := w.manualMode(ctx)
			order = manual || modeErr != nil
		} else if sentence, parsed := parseManualSentence(content); ok && parsed && sentence.op == "manual/merge" {
			line, refusal, merge = w.terminalSentenceCommand(ctx, sentence)
		}
		if !merge && !order {
			_, _ = tmux.RunCommand(tctx, "send-keys", "-t", pane, "Enter")
			return
		}
	}
	// Clear the input with backspaces, then look again: a wrapped row or a
	// trailing space can leave something behind, which would be put in front
	// of the owner's next order.
	d := composerDialectFor(provider)
	cleared := false
	for try := 0; try < 4 && !cleared; try++ {
		args := []string{"send-keys", "-t", pane}
		for i := 0; i < len([]rune(content))+2; i++ {
			args = append(args, "BSpace")
		}
		_, _ = tmux.RunCommand(tctx, args...)
		frame, err = tmux.RunCommand(tctx, "capture-pane", "-p", "-t", pane)
		if err != nil {
			break
		}
		if composerClear(d, string(frame)) {
			cleared = true
			break
		}
		if c, ok := chatComposer(string(frame)); ok {
			content = c
		}
	}
	w.armChatSlash(pane, false)
	if !cleared {
		if order {
			w.RecordActivity("The order is still in the chat input. Clear it and enter your order again.")
			return
		}
		if merge {
			w.RecordActivity("The merge sentence is still in the chat input. Clear it and enter your merge again.")
			return
		}
		if strings.HasPrefix(line, "/permission credential revoke ") {
			w.RecordActivity("The revoke sentence is still in the chat input: clear it before you write the Marshal.")
		} else {
			w.RecordActivity("The /marshal line is still in the chat input: clear it before you write the Marshal.")
		}
	}
	if order {
		chatCtx := context.WithValue(ctx, commandSourceKey{}, commandSourceChat)
		if handled, err := w.startChatOrder(chatCtx, submitted); err != nil {
			w.recordCommandResultFrom(commandSourceChat, submitted, "", err)
		} else if !handled {
			w.recordCommandResultFrom(commandSourceChat, submitted, "", errors.New("This order needs Manual work mode."))
		}
		return
	}
	if refusal != "" {
		w.recordCommandResult(submitted, refusal, nil)
		return
	}
	w.runCommand(context.WithValue(ctx, chatTypedKey{}, true), line)
}

// chatTypedKey marks a command context as a line the owner typed in the
// Marshal chat: its answer must not send the owner "to the Board".
type chatTypedKey struct{}

// handleCommand runs cmd; an answer to a line typed in the chat names the
// chat, not the Board, as where the owner types the next command.
func (w *Workspace) handleCommand(ctx context.Context, cmd string) (string, error) {
	resp, err := w.cmd.Handle(ctx, cmd)
	resp = textForSource(sourceOfContext(ctx), resp)
	return resp, err
}
