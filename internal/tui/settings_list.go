package tui

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/cloud"
	"github.com/Zen1th53/marshal/internal/projectid"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/store"
)

// /marshal settings in the terminal: a list with one row for each setting, its
// name, value and one sentence. Where a value comes from, what Marshal would
// choose and why stand under the list, for the chosen row only. Enter opens its values.

var settingsList = paletteList{title: "SETTINGS", hint: "Click or Enter for values", empty: "no such setting", columns: true}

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
	"global-cap":                            "The most workers running together across providers. 0 uses the default limit.",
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
	"telemetry":                             "Usage counts sent to Marshal's cloud.",
	"current-theme":                         "The colours in use since this start.",
	"current-animation":                     "Movement in use since this start.",
	"current-provider":                      "The provider of the open conversation.",
	"current-model":                         "The model of the open conversation.",
	"current-effort":                        "The thinking level of the open conversation.",
	settingscatalog.ClaudeAdapterKey:        "Claude Code conversations over its ACP adapter, or over Marshal's own connection.",
	settingscatalog.CodexAdapterKey:         "Codex conversations over its ACP adapter, or over Marshal's own connection.",
	settingscatalog.ClaudeAdapterUpdatesKey: "Follow the ACP registry, or stay on the version tested with this Marshal.",
	settingscatalog.CodexAdapterUpdatesKey:  "Follow the ACP registry, or stay on the version tested with this Marshal.",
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
		return "The most " + marshalDisplayName(p) + " workers at once. 0 uses the default limit."
	}
	if first, _, more := strings.Cut(r.Help, ". "); more {
		return first + "."
	}
	return r.Help
}

// settingCommand identifies editable settings and their command equivalents.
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
		out = append(out, PaletteAction{ID: "settings.changes", Title: c.name, Disabled: true, Reason: "Only shown here: the last changes stand under the list.", cells: &c})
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
		c.name, c.text = "marshal model", "Model and effort apply at the next start of the Marshal chat."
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
		c.detail = append(c.detail, "Locked: "+strings.TrimSuffix(r.LockedReason, ".")+".")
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
		c.detail = append(c.detail, "Marshal may choose it. Choose Keep current value to pin it.")
	}
	command := settingCommand(r)
	row := PaletteAction{ID: "settings/" + r.Key, Title: c.name, Description: r.Key + " " + c.value + " " + c.text, Command: command,
		Disabled: command == "", cells: &c,
		Run: func(w *Workspace, ctx context.Context) { w.settingValues(ctx, r, c.name, true) }}
	if r.Key == telemetryRow {
		row.Disabled, row.Run = false, func(w *Workspace, _ context.Context) { w.openTelemetryValues(r) }
	}
	if row.Disabled {
		row.Reason = "Only shown here: it cannot be changed in this list."
		if r.LockedReason != "" {
			row.Reason = "Locked: " + strings.TrimSuffix(r.LockedReason, ".") + "."
		}
	}
	return adapterSettingRow(r, row)
}

const telemetryRow = "telemetry"

// setTelemetry is marshal telemetry enable|disable; tests replace it.
var setTelemetry = func(ctx context.Context, root string, on bool) error {
	dir, err := cloud.MachineStateDir(filepath.Join(root, projectid.StateDirName))
	if err != nil {
		return err
	}
	_, _, err = cloud.SetTelemetry(ctx, dir, on, BuildVersion)
	return err
}

// openTelemetryValues offers the two answers of the usage counts. The choice is
// saved off the input loop, because the cloud may be told of it.
func (w *Workspace) openTelemetryValues(r settingscatalog.Row) {
	choose := func(on bool, word string) PaletteAction {
		a := PaletteAction{ID: "value/telemetry/" + word, Title: word}
		if r.Effective == fmt.Sprint(on) {
			a.Shortcut = "current"
		}
		a.Run = func(w *Workspace, ctx context.Context) {
			save := func(ctx context.Context) {
				err := setTelemetry(ctx, w.providerRoot(), on)
				w.v2m.mu.Lock()
				w.v2m.at = time.Time{} // the Board reads the choice again
				w.v2m.mu.Unlock()
				w.postUI(ctx, func() {
					if err != nil {
						w.memoryAnswer("Could not save the usage counts choice: "+RedactContent(err.Error(), nil), true)
						return
					}
					w.setOutput("Usage counts are "+word+".", false)
					w.settingsAgain(ctx, r.Key, "Usage counts are "+word+".")
				})
			}
			if w.uiEvents == nil || !w.startBackground(w.workers.context(), save) {
				save(ctx)
			}
		}
		return a
	}
	w.palette.OpenList(paletteList{title: "telemetry · " + r.Applies, hint: "Click or Enter to save", empty: "no matching value"},
		[]PaletteAction{choose(true, "on"), choose(false, "off")})
	w.requestRepaint()
}

// settingsAgain shows the list of the settings again after a choice made from it,
// at the same row, with what the choice came to.
func (w *Workspace) settingsAgain(ctx context.Context, key, said string) {
	if w.runtime == nil || w.runtime.Marshal() == nil || w.palette.IsOpen() || w.composing() || w.commandExitRequested() {
		return
	}
	service := w.runtime.Marshal()
	view, err := readSettingsView(ctx, service.Store, service.ProjectID, w.providerRoot())
	if err != nil {
		return // the answer in the last line stands
	}
	w.addSessionSettings(&view)
	w.describeMarshalOwnRows(ctx, &view, false)
	list := settingsList
	list.said = strings.Join(strings.Fields(said), " ")
	w.palette.OpenList(list, settingRows(view.Rows, view.Changes))
	if at := slices.IndexFunc(w.palette.filtered, func(a PaletteAction) bool { return a.ID == "settings/"+key }); at >= 0 {
		w.palette.selected = at
	}
	w.syncMouseMode()
	w.requestRepaint()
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
