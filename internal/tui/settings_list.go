package tui

import (
	"context"
	"fmt"
	"strings"

	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/store"
)

// /marshal settings in the terminal: a list with one row for each setting, its
// name, value and one sentence. Where a value comes from, what Marshal would
// choose and why stand under the list, for the chosen row only. Enter puts the
// command into the message box; the list itself changes nothing.

var settingsList = paletteList{title: "SETTINGS", hint: "Enter writes the command", empty: "no such setting", columns: true}

// listCells is a row in columns, and what is said about it once it is chosen.
type listCells struct {
	name, value, text string
	detail            []string
}

// settingSentences say what a setting is for, in the words of the Web Board. A
// key that is not here shows its own help.
var settingSentences = map[string]string{
	"work-mode":                             "Who moves a goal from stage to stage.",
	"control":                               "How Marshal controls the work of a run.",
	"acceptance-mode":                       "Who signs off a finished task before it counts as done.",
	"review-provider":                       "Which provider reviews the hand-ins of tasks.",
	"final-provider":                        "Which provider family makes the last independent check.",
	"cross-review":                          "Another model reviews each hand-in.",
	"design-review":                         "An independent critique of the draft plan before it is approved.",
	"architecture-conformance":              "Compares each hand-in and merge with the accepted architecture.",
	"rework-limit":                          "How often a task goes back to its worker after review.",
	"global-cap":                            "The most workers running together across providers.",
	"failover-order":                        "The order Marshal tries providers for new work and at a limit.",
	"worker-stall-minutes":                  "Minutes of silence before a worker counts as stalled; 0 turns it off.",
	"manual-build-minutes":                  "The time one Manual build may take before its worker is stopped.",
	"infra-retry-limit":                     "How often a task is tried again after an infrastructure failure; 0 is unlimited.",
	"infra-failover-streak":                 "Failures in a row before a provider rests; 0 turns it off.",
	"infra-cooldown-seconds":                "Seconds a provider rests after a failure streak; 0 turns it off.",
	"verification-timeout-seconds":          "How long repository verification may run; 0 is unlimited.",
	"fresh-session-retry-limit":             "How often Marshal starts a task again by itself; 0 asks you each time.",
	"worker-test-command":                   "The test command that Manual workers may run.",
	"worker-allow-commands":                 "Commands that Claude and agy workers may run.",
	"worker-read-dirs":                      "Folders that Claude and agy workers may read.",
	settingscatalog.CrashReportsKey:         "Whether Marshal may send a report after a crash.",
	settingscatalog.CodexHomeKey:            "Which Codex account new Codex work uses.",
	"claude-chat-services":                  "Brings your claude.ai services and own tool servers into the Marshal chat.",
	settingscatalog.ClaudeAdapterKey:        "Claude Code conversations over its ACP adapter, or over Marshal's own connection.",
	settingscatalog.CodexAdapterKey:         "Codex conversations over its ACP adapter, or over Marshal's own connection.",
	settingscatalog.ClaudeAdapterUpdatesKey: "Follow the ACP registry, or stay on the version tested with this Marshal.",
	settingscatalog.CodexAdapterUpdatesKey:  "Follow the ACP registry, or stay on the version tested with this Marshal.",
	"update-check":                          "Looks for a new version of Marshal at the start.",
	"web-auto-open":                         "Opens the Web Board in your browser at the start.",
	"thermal-enabled":                       "Starts fewer workers while the machine is hot.",
	"thermal-trigger":                       "The temperature that counts as hot.",
	"thermal-release":                       "The temperature at which the machine counts as cool again.",
	"thermal-window":                        "How long the temperature is watched before it counts.",
	"display-theme":                         "The colours of the terminal.",
	"display-animation":                     "Movement in the terminal.",
	"notifications":                         "Tells you when something waits for you or has finished.",
	"memory-channel":                        "How project memory reaches the Marshal chat.",
	"session-import":                        "Reads your earlier conversations with providers.",
	"telemetry":                             "Usage counts sent to Marshal's cloud; marshal telemetry enable|disable.",
	"current-theme":                         "The colours in use since this start.",
	"current-animation":                     "Movement in use since this start.",
	"current-provider":                      "The provider of the open conversation.",
	"current-model":                         "The model of the open conversation.",
	"current-effort":                        "The thinking level of the open conversation.",
}

// settingSentence is one sentence about a row.
func settingSentence(r settingscatalog.Row) string {
	if text := settingSentences[r.Key]; text != "" {
		return text
	}
	if p, ok := strings.CutSuffix(r.Key, "-enabled"); ok && r.Scope == "project" {
		return "Whether Marshal gives new work to " + marshalDisplayName(p) + "."
	}
	if p, ok := strings.CutSuffix(r.Key, "-limit"); ok && r.Scope == "project" {
		return "The most " + marshalDisplayName(p) + " workers at once."
	}
	if first, _, more := strings.Cut(r.Help, ". "); more {
		return first + "."
	}
	return r.Help
}

// settingCommand is what Enter writes for a row, or "" when the value cannot be
// changed with a command here.
func settingCommand(r settingscatalog.Row) string {
	if r.LockedReason != "" {
		return ""
	}
	if r.Key == marshalChoiceRow {
		return "/marshal model "
	}
	if p, ok := strings.CutSuffix(r.Key, workerChoiceRow); ok {
		return "/model " + p + " "
	}
	_, file := projectFileSetting("", r.Key)
	_, user := userSettingUsage(r.Key)
	if _, err := settingscatalog.Find(r.Key); err != nil && !file && !user {
		return ""
	}
	return "/marshal settings " + r.Key + " "
}

// settingRows are the rows of the list: the everyday ones first, then the
// advanced ones, then what the build fixes, then the last changes.
func settingRows(rows []settingscatalog.Row, changes []store.SettingChange) []PaletteAction {
	var groups [3][]PaletteAction
	for _, r := range foldChoiceRows(rows) {
		group, note := 0, ""
		switch {
		case r.Scope == "build":
			group, note = 2, "This build fixes it."
		case r.Advanced:
			group, note = 1, "Advanced: the default suits most projects."
		}
		groups[group] = append(groups[group], settingRow(r, note))
	}
	out := append(append(groups[0], groups[1]...), groups[2]...)
	if len(changes) > 0 {
		c := listCells{name: "recent changes", value: count(len(changes), "change", "changes"), text: "Who changed what, the newest first."}
		for _, change := range changes[:min(len(changes), 4)] {
			c.detail = append(c.detail, fmt.Sprintf("%s  %s: %s → %s, by %s", change.At.Local().Format("2 Jan 15:04"), change.Key, settingValue(change.Old, ""), settingValue(change.New, ""), change.Actor))
		}
		out = append(out, PaletteAction{ID: "settings.changes", Title: c.name, Disabled: true, cells: &c})
	}
	return out
}

func settingValue(value, units string) string {
	if value == "" {
		return "not set"
	}
	return strings.TrimSpace(value + " " + units)
}

func settingRow(r settingscatalog.Row, note string) PaletteAction {
	source, reasons, _ := strings.Cut(r.Source, " · ")
	value := settingValue(r.Effective, r.Units)
	c := listCells{name: r.Key, value: value, text: settingSentence(r)}
	switch {
	case r.Key == marshalChoiceRow:
		c.name, c.text = "marshal model", "The model and thinking level of the Marshal's own conversation."
	case strings.HasSuffix(r.Key, workerChoiceRow):
		p := strings.TrimSuffix(r.Key, workerChoiceRow)
		c.name, c.text = p+" workers", "The model and thinking level new "+marshalDisplayName(p)+" tasks start with."
	}
	if model, effort, ok := strings.Cut(strings.TrimPrefix(value, "model "), " · effort "); ok {
		c.value = model + " · " + effort
	}
	c.detail = append(c.detail, c.name+": "+value, c.text)
	from := "From: " + source + ". Applies: " + r.Applies + "."
	if r.Value != r.Effective && r.Value != "" {
		from += " Saved value: " + r.Value + "."
	}
	c.detail = append(c.detail, from)
	if r.LockedReason != "" {
		c.detail = append(c.detail, "Locked: "+r.LockedReason+".")
	} else if r.OwnerOnly {
		c.detail = append(c.detail, "Only you can change it.")
	}
	if note != "" {
		c.detail = append(c.detail, note)
	}
	if reasons != "" {
		c.detail = append(c.detail, reasons)
	}
	if len(pinnedKeys(pinRow(rowPinKey(r.Key)))) > 0 && r.LockedReason == "" && !strings.Contains(reasons, "pinned:") {
		c.detail = append(c.detail, "Marshal may choose it. To keep this value: /marshal settings "+rowPinKey(r.Key)+" pin")
	}
	command := settingCommand(r)
	return adapterSettingRow(r, PaletteAction{ID: "settings/" + r.Key, Title: c.name, Description: r.Key + " " + c.value + " " + c.text, Command: command,
		Disabled: command == "", cells: &c,
		Run: func(w *Workspace, _ context.Context) { w.writeCommand(command) }})
}

// rowPinKey is a setting that stands for the row: one of the two for a model and
// its effort.
func rowPinKey(row string) string {
	if row == marshalChoiceRow {
		return settingscatalog.MarshalModelKey
	}
	if p, ok := strings.CutSuffix(row, workerChoiceRow); ok {
		return p + "-worker-model"
	}
	return row
}

// writeCommand puts the start of a command where the owner types, for them to
// finish. A message they have begun is never replaced.
func (w *Workspace) writeCommand(command string) {
	if w.nativeChatShown() && w.nativeChatFocused() {
		if text, _, _ := w.composerDraft(); text != "" {
			w.setOutput("Your message box has text in it. To change the setting: "+command+"<value>", false)
			return
		}
		w.chat.mu.Lock()
		w.chat.view.SetDraft(command, len([]rune(command)))
		w.chat.mu.Unlock()
		w.requestRepaint()
		return
	}
	w.composer.SetText(command)
	w.composer.SetCursor(len([]rune(command)))
	w.requestRepaint()
}

// detailRows is the room under the list. It does not depend on the chosen row,
// so the list stays in its place while the owner moves through it.
func (cp *CommandPalette) detailRows(height int) int {
	return min(7, max(1, (height-10)/3))
}

// columnRow draws a row in columns, room cells wide.
func (cp *CommandPalette) columnRow(a PaletteAction, selected bool, room int) string {
	room = max(1, room-1)
	nameW := min(28, max(12, room*3/10))
	valueW := min(30, max(10, room/4))
	text := cp.padCell(cp.cleanText(a.cells.name), nameW) + "  " + cp.padCell(cp.cleanText(a.cells.value), valueW) + "  "
	text = cp.padCell(text+cp.cleanText(a.cells.text), max(1, room-2))
	switch {
	case selected:
		text = cp.theme.Colorize(cp.theme.Reverse, cp.selMarker()+text)
	case a.Disabled:
		text = "  " + cp.theme.Colorize(cp.theme.Muted, text)
	default:
		text = "  " + text
	}
	return cp.padCell(text, room+1)
}

// columnDetail is what belongs to the chosen row, rows lines of at most width
// cells.
func (cp *CommandPalette) columnDetail(width, rows int) []string {
	var out []string
	if cp.selected >= 0 && cp.selected < len(cp.filtered) && cp.filtered[cp.selected].cells != nil {
		for _, line := range cp.filtered[cp.selected].cells.detail {
			out = append(out, wrapWords(cp.cleanText(cleanBoard(line)), max(1, width))...)
		}
	}
	if len(out) > rows {
		out = out[:rows]
		out[rows-1] = Truncate(out[rows-1], max(1, width-2)) + cp.cleanText(" …")
	}
	for len(out) < rows {
		out = append(out, "")
	}
	return out
}
