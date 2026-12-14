package tui

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/Zen1th53/marshal/internal/chattransport"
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
	orderPrompt := "(" + prompt + "|^( |" + nbsp + ")*(│|┃))"
	// A verb can itself wrap. Send even a possible first letter to the Board
	// for whole-draft validation; this check never grants order authority.
	orderCheck := `if printf %s "$rows" | LC_ALL=C grep -Eiq "` + orderPrompt + space + `([mibra]|(.*[ ,])?(` + chatOrderVerbs + `)[[:blank:]])"; then sleep 0.05; exit 0; fi; `
	script := `n=0; while [ "$n" -lt 4 ]; do ` +
		`rows=$(LC_ALL=C ` + bin + ` capture-pane -p -t "$1" 2>/dev/null); ` +
		`l=$(printf %s "$rows" | LC_ALL=C grep -Ev "^[[:space:]]*$" | tail -n 8 | LC_ALL=C grep -E "` + prompt + `" | tail -n 1); ` +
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
	run := w.runChat()
	// Keep the logical-line reader for existing slash commands. Plain task
	// orders use the cursor and the physical composer rows below.
	frame, err := run(tctx, "capture-pane", "-p", "-J", "-t", pane)
	content, ok := "", false
	if err == nil {
		content, ok = chatComposer(string(frame))
	}
	submitted := strings.TrimSpace(content)
	line := submitted
	var refusal string
	var runOrder func() (string, error)
	step := false
	if revoke := credentialRevokeCommand(content); revoke != "" {
		line = revoke
	} else if !ok || !typedMarshalCommand(content) {
		// Authorize a task operation from the active input and current key
		// press, never from an old prompt row or a Board-delivered message.
		frame, err = captureChatOrderFrame(tctx, run, pane)
		draft, draftOK := chatOrderDraft(tctx, run, pane, provider, string(frame))
		draftOK = err == nil && draftOK
		if _, own := ownLeftover(composerDialectFor(provider), pane, string(frame)); own {
			draftOK = false
		} else if paste, ok := ownPasteFor(pane); ok && paste.text != "" && compactText(draft) == compactText(paste.text) {
			// Markerless composers cannot be recognized by ownLeftover.
			draftOK = false
		}
		if draftOK {
			content, submitted = draft, strings.TrimSpace(draft)
		}
		if draftOK {
			chatCtx := context.WithValue(ctx, commandSourceKey{}, commandSourceChat)
			var orderErr error
			runOrder, orderErr = w.prepareChatOrder(chatCtx, content)
			if orderErr != nil {
				w.recordCommandResultFrom(commandSourceChat, submitted, "", orderErr)
				return
			}
		}
		if sentence, parsed := parseManualSentence(content); runOrder == nil && draftOK && parsed && sentence.task != "" {
			switch sentence.op {
			case "manual/merge", "manual/review", "manual/build", "manual/build.skip-tests", "manual/build.from-scratch":
				line, refusal, step = w.terminalSentenceCommand(ctx, sentence)
			}
		}
		if !step && runOrder == nil {
			// Reading an uncertain frame may have spent the capture budget.
			// Give forwarding its own budget so the user's key still arrives.
			forwardCtx, done := context.WithTimeout(ctx, dockWait)
			defer done()
			if draftOK && !chatBusyNearPrompt(string(frame)) && !w.chatStartupBlocksDelivery(pane) {
				w.forwardChatOrder(forwardCtx, pane, draft, string(frame))
			} else {
				_, _ = run(forwardCtx, "send-keys", "-t", pane, "Enter")
			}
			return
		}
	}
	order := runOrder != nil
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
		_, _ = run(tctx, args...)
		if order || step {
			frame, err = captureChatOrderFrame(tctx, run, pane)
		} else {
			frame, err = run(tctx, "capture-pane", "-p", "-J", "-t", pane)
		}
		if err != nil {
			break
		}
		if order || step {
			c, known := chatOrderDraft(tctx, run, pane, provider, string(frame))
			if known && d.hint(c) {
				cleared = true
				break
			}
			if !known || !strings.HasPrefix(submitted, strings.TrimSpace(c)) {
				break
			}
			content = c
			continue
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
		if step {
			w.RecordActivity("The task command is still in the chat input. Clear it and enter your command again.")
			return
		}
		if strings.HasPrefix(line, "/permission credential revoke ") {
			w.RecordActivity("The revoke sentence is still in the chat input: clear it before you write the Marshal.")
		} else {
			w.RecordActivity("The /marshal line is still in the chat input: clear it before you write the Marshal.")
		}
	}
	if order {
		reply, err := runOrder()
		w.recordCommandResultFrom(commandSourceChat, submitted, reply, err)
		return
	}
	if refusal != "" {
		w.recordCommandResult(submitted, refusal, nil)
		return
	}
	w.runCommand(context.WithValue(ctx, chatTypedKey{}, true), line)
}

// A provider can handle prose that accompanies an order. Bind the targets
// before forwarding Enter, and clear them when this direct turn ends.
func (w *Workspace) forwardChatOrder(ctx context.Context, pane, draft, before string) {
	run := w.runChat()
	targets := w.chatTurnMergeTargets(draft)
	if len(targets) == 0 {
		// A new owner message can arrive before the previous idle poll.
		w.chat.mu.Lock()
		w.chat.turnMergeTargets = nil
		w.chat.mu.Unlock()
		_, _ = run(ctx, "send-keys", "-t", pane, "Enter")
		return
	}
	id := chattransport.NewTurn("").ID
	revert := w.setChatTurn(id, true, false, "", targets)
	if _, err := run(ctx, "send-keys", "-t", pane, "Enter"); err != nil {
		revert()
		return
	}
	if !w.startBackground(w.workers.context(), func(ctx context.Context) {
		defer w.endMarshalMergeTurn(id)
		ctx, cancel := context.WithTimeout(ctx, sayGiveUp)
		defer cancel()
		at := time.Now()
		started := false
		poll := time.NewTicker(sayPoll)
		defer poll.Stop()
		for w.sayPane() == pane {
			select {
			case <-ctx.Done():
				return
			case <-poll.C:
			}
			frame, idle := w.chatIdleFrame(ctx, pane)
			started = started || chatBusyNearPrompt(frame)
			if idle && (started || time.Since(at) > sayTurnSettle) || chatNetworkError(frame, before, draft) != "" {
				return
			}
		}
	}) {
		w.endMarshalMergeTurn(id)
	}
}

func captureChatOrderFrame(ctx context.Context, run chatRunner, pane string) ([]byte, error) {
	// Preserve written spaces and physical rows, excluding unused grid cells.
	frame, err := run(ctx, "capture-pane", "-p", "-e", "-N", "-T", "-t", pane)
	if err != nil && ctx.Err() == nil {
		// tmux 3.3a already stops at the last used cell and has no -T.
		return run(ctx, "capture-pane", "-p", "-e", "-N", "-t", pane)
	}
	return frame, err
}

// chatOrderDraft reads the composer at the cursor. Codex and Claude use
// prompt markers. OpenCode and Antigravity can draw a bordered input alone.
func chatOrderDraft(ctx context.Context, run chatRunner, pane, provider, frame string) (string, bool) {
	status, err := run(ctx, "display-message", "-p", "-t", pane, "#{pane_id} #{cursor_y} #{pane_in_mode} #{pane_width}")
	fields := strings.Fields(string(status))
	if err != nil || len(fields) != 4 || fields[0] != pane || fields[2] != "0" {
		return "", false
	}
	y, err := strconv.Atoi(fields[1])
	width, widthErr := strconv.Atoi(fields[3])
	rows := strings.Split(StripANSI(frame), "\n")
	if err != nil || y < 0 || y >= len(rows) || widthErr != nil || width <= 0 {
		return "", false
	}
	for _, row := range rows[y+1:] {
		if isPromptLine(strings.TrimLeft(row, " │┃║|")) {
			return "", false
		}
	}
	dialect := composerDialectFor(provider)
	row := strings.TrimLeftFunc(rows[y], unicode.IsSpace)
	if strings.HasPrefix(row, "│") || strings.HasPrefix(row, "┃") {
		border := rows[y][:len(rows[y])-len(row)+len("│")]
		return borderedChatOrderDraft(rows, y, width, border, dialect)
	}
	for i := y; i >= 0; i-- {
		row := strings.TrimSpace(rows[i])
		if isPromptLine(strings.TrimLeft(row, "│┃║| ")) {
			surface := strings.Join(rows[i:], "\n")
			if providerDialogOpen(surface) || chatWaitingFor(surface) != chatWaitNone {
				return "", false
			}
			for _, line := range rows[i+1:] {
				if above, below := clippedRule(line); above || below {
					return "", false
				}
			}
			return markedChatOrderDraft(rows, i, y, width)
		}
		if above, below := clippedRule(row); above || below {
			return "", false
		}
		if chatOrderBoxRule(row) {
			break
		}
	}
	return "", false
}

// A blank row is input until the provider's actual bottom edge is found.
// Codex has one spacer before its status row. Claude closes with a rule
// matching the top edge. Look from the bottom so composer text resembling
// an edge cannot make an earlier prefix authoritative.
func markedChatOrderDraft(rows []string, start, cursor, right int) (string, bool) {
	head := strings.TrimLeft(rows[start], " \u00a0")
	end := len(rows)
	codex := strings.HasPrefix(head, "›")
	if codex {
		// Codex reserves the final pane column outside the text area.
		right--
		// An indented › inside a draft can look like a second prompt.
		// Walk back through potential continuation rows before trusting it.
		column := VisibleLen(rows[start]) - VisibleLen(head)
		for i := start - 1; i >= 0; i-- {
			line := strings.TrimLeft(rows[i], " \u00a0")
			if line == "" {
				continue
			}
			if VisibleLen(rows[i])-VisibleLen(line) >= column {
				continue
			}
			if strings.HasPrefix(line, "›") && isPromptLine(line) {
				return "", false
			}
			break
		}
		for end > start+1 && strings.TrimSpace(rows[end-1]) == "" {
			end--
		}
		// Newer Codex versions can wrap model status over several rows and
		// append shortcuts. Find the model row from the bottom of that footer.
		last := strings.TrimSpace(rows[end-1])
		if strings.Contains(last, "? for shortcuts") || strings.HasSuffix(last, " · f2 to view") ||
			strings.HasSuffix(last, "% left") {
			end--
			for end > cursor+1 && !codexChatOrderFooter(rows[end-1]) {
				end--
			}
		}
		if end <= cursor+1 || !codexChatOrderFooter(rows[end-1]) {
			return "", false
		}
		end--
		if end > start+1 {
			bottom := strings.TrimRight(rows[end-1], " \u00a0")
			switch {
			case bottom == "":
				end--
			case start > 0 && chatOrderBoxRule(bottom) && strings.TrimRight(rows[start-1], " \u00a0") == bottom:
				right = VisibleLen(bottom) - 1
				end--
			default:
				return "", false
			}
		}
	} else {
		if start == 0 || !chatOrderBoxRule(rows[start-1]) {
			return "", false
		}
		top := strings.TrimRight(rows[start-1], " \u00a0")
		right = VisibleLen(top)
		for end > start+1 && strings.TrimRight(rows[end-1], " \u00a0") != top {
			end--
		}
		end--
	}
	if cursor >= end {
		return "", false
	}

	first := cutChatPromptSpace(stripPromptPrefix(head))
	left := VisibleLen(rows[start]) - VisibleLen(first)
	indent := strings.Repeat(" ", left)
	bodies := []string{first}
	for _, line := range rows[start+1 : end] {
		body, aligned := strings.CutPrefix(line, indent)
		if !aligned {
			return "", false
		}
		bodies = append(bodies, body)
	}
	if codex {
		for i, body := range bodies {
			// A painted gutter can be present in the capture. A preceding
			// space that runs into it could be background fill as well.
			if VisibleLen(body) == right-left+1 {
				if text, gutter := strings.CutSuffix(body, " "); gutter {
					if i < len(bodies)-1 && strings.HasSuffix(text, " ") {
						return "", false
					}
					bodies[i] = text
				}
			}
		}
	}
	return joinChatOrderRows(bodies, right-left)
}

func codexChatOrderFooter(row string) bool {
	footer := strings.ToLower(strings.TrimSpace(row))
	return strings.HasPrefix(footer, "gpt-") && strings.Contains(footer, " · ")
}

func chatOrderBoxRule(line string) bool {
	line = strings.TrimSpace(line)
	return line != "" && strings.Trim(line, "─━═") == ""
}

// The same border at the same column identifies the composer rows connected
// to the cursor. Its bottom edge separates the draft from the provider footer.
func borderedChatOrderDraft(rows []string, cursor, right int, border string, dialect composerDialect) (string, bool) {
	start, end := cursor, cursor+1
	for start > 0 && strings.HasPrefix(rows[start-1], border) {
		start--
	}
	for end < len(rows) && strings.HasPrefix(rows[end], border) {
		end++
	}
	if start == 0 || end == len(rows) {
		return "", false
	}
	// A gap above the cursor can hide earlier input if the provider omits
	// its rail on a blank row. The next matching rail is not a new start.
	for i := start - 1; i >= 0; i-- {
		if above, below := clippedRule(rows[i]); above || below || strings.HasPrefix(rows[i], border) {
			return "", false
		}
		if strings.TrimSpace(rows[i]) != "" {
			break
		}
	}
	next := strings.TrimSpace(rows[end])
	if next != "" {
		gutter := border[:len(border)-len("│")]
		bottom := strings.TrimRight(rows[end], " ")
		edge, aligned := strings.CutPrefix(bottom, gutter)
		if !aligned || !(strings.HasPrefix(edge, "╰") || strings.HasPrefix(edge, "└")) || !isBoxRule(next) {
			return "", false
		}
	} else {
		// Without a bottom rule, accept only a border that runs out into
		// empty pane rows. A gap alone cannot delimit a composer.
		for _, row := range rows[end+1:] {
			if strings.TrimSpace(row) != "" {
				return "", false
			}
		}
	}
	for _, row := range rows[end:] {
		if above, below := clippedRule(row); above || below || strings.HasPrefix(row, border) {
			return "", false
		}
	}
	surface := strings.Join(rows[start:], "\n")
	if providerDialogOpen(surface) || chatWaitingFor(surface) != chatWaitNone {
		return "", false
	}

	// The first row establishes whether this box draws a space after its
	// left rail. Remove only the frame, so a space in the draft survives
	// on either side of a wrap.
	first := strings.TrimPrefix(rows[start], border)
	padding := cutChatPromptSpace(first) != first
	rail := border[len(border)-len("│"):]
	rightEdge := strings.HasSuffix(next, "╯") || strings.HasSuffix(next, "┘")
	left := VisibleLen(border)
	rightColumn := VisibleLen(strings.TrimRight(rows[end], " "))
	if next != "" {
		right = rightColumn
	}
	if rightEdge {
		right = rightColumn - 1
	}
	if padding {
		left++
		if rightEdge {
			right--
		}
	}
	indent := ""
	var bodies []string
	for i, raw := range rows[start:end] {
		body := strings.TrimPrefix(raw, border)
		if padding {
			text := cutChatPromptSpace(body)
			if body != "" && text == body {
				return "", false
			}
			body = text
		}
		if rightEdge {
			before, closed := strings.CutSuffix(strings.TrimRight(body, " "), rail)
			if !closed || VisibleLen(strings.TrimRight(raw, " ")) != rightColumn {
				return "", false
			}
			body = before
			if padding {
				var padded bool
				body, padded = strings.CutSuffix(body, " ")
				if !padded {
					return "", false
				}
			}
			// The rail forces capture-pane to fill unused cells with spaces.
			// At a row boundary those spaces are indistinguishable from input.
			if i < end-start-1 && strings.HasSuffix(body, " ") {
				return "", false
			}
		}
		marked := isPromptLine(body)
		if i == 0 && marked {
			text := cutChatPromptSpace(stripPromptPrefix(strings.TrimLeft(body, " \u00a0")))
			indent = strings.Repeat(" ", VisibleLen(body[:len(body)-len(text)]))
			body = text
		} else if marked || i == 0 && dialect.provider != "agy" && dialect.provider != "opencode" {
			return "", false
		} else {
			text, aligned := strings.CutPrefix(body, indent)
			if body != "" && !aligned {
				return "", false
			}
			body = text
		}
		bodies = append(bodies, body)
	}
	return joinChatOrderRows(bodies, right-left-len(indent))
}

// Only full rows can wrap. Concatenate proven wraps without changing their
// spaces. A short row or a blank row makes the order provider input.
func joinChatOrderRows(rows []string, width int) (string, bool) {
	if width <= 0 {
		return "", false
	}
	for i, row := range rows {
		cols := VisibleLen(row)
		if cols > width || i < len(rows)-1 && cols != width ||
			len(rows) > 1 && strings.TrimSpace(row) == "" {
			return "", false
		}
	}
	return strings.Join(rows, ""), true
}

func cutChatPromptSpace(text string) string {
	if rest, found := strings.CutPrefix(text, " "); found {
		return rest
	}
	return strings.TrimPrefix(text, "\u00a0")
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
