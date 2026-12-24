package tui

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"
)

// Actions is the one place that answers "what can I do now": a click on the word
// in the bottom line, Ctrl+K, or "/" in an empty message box opens it. It begins
// with the few actions of this moment. "More" has the rest, and typing searches
// all of them by plain words. The buttons over the message box (action_chips.go)
// are the first of the same actions.

// actionGroup is a heading of Actions. The order is the one on the screen.
type actionGroup int

const (
	groupNow actionGroup = iota
	groupOpen
	groupChange
	groupHelp
)

func (g actionGroup) name() string {
	return [...]string{"Now", "Open", "Change", "Help"}[g]
}

const (
	webPageTitle  = "Open the Web page"
	changeEngine  = "Change engine or model"
	moreActionsID = "console.more"
	moreActions   = "More…"
	// shortActions is how many rows the short list has at most, "More" with them.
	shortActions = 8
)

// consoleActions are the rows before anything is typed: the short list, or with
// more all of them.
func (w *Workspace) consoleActions(c *consoleStatus, all []PaletteAction, more bool) []PaletteAction {
	rows := w.consoleFunctions(c, all)
	if more {
		return rows
	}
	short := momentActions(rows)
	return append(short, PaletteAction{ID: moreActionsID, Title: moreActions, Shortcut: "or type a word", group: groupHelp,
		Run: func(w *Workspace, _ context.Context) { w.openMoreActions() }})
}

// momentActions picks from the Console's actions the few that make sense now.
func momentActions(rows []PaletteAction) []PaletteAction {
	short := nextSteps(rows)
	short = short[:min(len(short), 2)]
	for _, id := range []string{"console.web", "console.sessions", "console.engine", "console.settings", "console.keys"} {
		if i := slices.IndexFunc(rows, func(a PaletteAction) bool { return a.ID == id }); i >= 0 && len(short) < shortActions-1 {
			short = append(short, rows[i])
		}
	}
	slices.SortStableFunc(short, func(x, y PaletteAction) int { return cmp.Compare(x.group, y.group) })
	return short
}

// nextSteps are the actions of the work itself, the likeliest first: go on with
// what stands still, merge what is built, build what waits, end the run, stop.
func nextSteps(rows []PaletteAction) []PaletteAction {
	var steps []PaletteAction
	for _, want := range []string{"run.resume", "manual.merge/", "manual.build/", finalCheckRow, finishRunRow, "manual.review/", "workers.stop"} {
		for _, a := range rows {
			if a.ID != want && !(strings.HasSuffix(want, "/") && strings.HasPrefix(a.ID, want)) {
				continue
			}
			if strings.HasPrefix(want, "manual.build/") && slices.ContainsFunc(steps, func(s PaletteAction) bool { return strings.HasPrefix(s.ID, "manual.merge/") }) {
				continue // it is built already
			}
			steps = append(steps, a)
		}
	}
	return steps
}

// openMoreActions shows all actions of the Console.
func (w *Workspace) openMoreActions() {
	w.palette.Open()
	w.palette.more = true
	w.palette.filter()
}

// actNow runs an action the owner clicked on. A step of one task, named on the
// button, is carried out at once, as a click on its card does. at is when the
// action came on the screen: one that is just painted is asked about instead, so
// that a second click never decides something. What ends work always asks.
func (w *Workspace) actNow(ctx context.Context, event KeyEvent, a PaletteAction, at time.Time) {
	step, _, _ := strings.Cut(a.ID, "/")
	if oneOf(step, "manual.build", "manual.review", "manual.merge") && !event.At.IsZero() && event.At.Sub(at) >= handCardSettles {
		w.runPaletteAction(ctx, a)
		return
	}
	if !w.askPaletteStop(event, a) {
		w.runPaletteAction(ctx, a)
	}
}

// namedAgain reports whether one of own is the same action as a.
func namedAgain(own []PaletteAction, a PaletteAction) bool {
	older := map[string]string{"home.web": "console.web", "web.open": "console.web", "home.quit": "console.quit", "marshal.pick": "console.engine", "help": "console.keys", "palette": moreActionsID}
	return slices.ContainsFunc(own, func(o PaletteAction) bool {
		return o.ID == a.ID || o.ID == older[a.ID] || a.Command != "" && strings.TrimSpace(o.Command) == strings.TrimSpace(a.Command)
	})
}

// otherWords are what people call an action besides its name, by the beginning of
// its ID. They are only searched, never shown.
var otherWords = map[string]string{
	"console.web":         "web browser page site link board sahifa sayt brauzer veb ochish och страница браузер сайт открыть",
	"console.sessions":    "conversations chats history earlier old previous suhbat suhbatlar eski oldingi avvalgi tarix разговор разговоры история старый прошлый",
	"console.new":         "new conversation chat fresh yangi suhbat boshla новый разговор",
	"console.settings":    "settings options preferences configuration telemetry sozlama sozlamalar настройки параметры",
	"console.engine":      "engine model provider claude codex agy gemini opencode thinking effort level switch dvigatel modelni almashtirish ozgartirish kuch fikrlash модель движок сменить",
	"console.mode":        "mode auto manual rejim avto режим",
	"console.keys":        "help keys shortcuts commands how yordam tugmalar qanday помощь клавиши",
	"console.status":      "status line bottom bar pastki qator строка",
	"console.limits":      "limits usage quota left host machine limit qoldi qancha лимит остаток",
	"console.runs":        "runs tasks work history ishlar vazifalar работы задачи",
	"console.card-diff":   "diff changes ozgarishlar farq изменения",
	"console.quit":        "leave quit exit close chiqish yopish выход выйти",
	"console.advanced":    "advanced more details logs kengaytirilgan",
	"task.diff":           "diff changes ozgarishlar farq изменения",
	"run.resume":          "continue resume go davom ettirish продолжить",
	"workers.stop":        "stop halt cancel interrupt toxtatish toxta bekor стоп остановить",
	"manual.build":        "build make start qurish yasash boshla собрать сделать",
	"manual.merge":        "merge accept take join qoshish birlashtirish qabul слить принять",
	"manual.review":       "review look tekshirish korib проверить",
	"manual.return":       "return back change fix qaytarish tuzat вернуть исправить",
	finalCheckRow:         "check verify test tekshirish yakuniy проверка",
	finishRunRow:          "finish deliver close done branch topshirish yetkazish tugatish завершить сдать",
	"architecture.browse": "architecture map design arxitektura xarita архитектура карта",
	"app.doctor":          "setup health doctor check sozlash tekshirish",
	"fkey.update":         "update upgrade version yangilash versiya обновить",
	"report.problem":      "report bug problem error xato muammo ошибка",
	"worker.pane":         "worker output ishchi",
}

var plainApostrophes = strings.NewReplacer("'", "", "’", "", "‘", "", "ʻ", "", "ʼ", "", "`", "")

// otherWord reports whether word, in small letters, is another word for a. An
// ending does no harm: "suhbatlarim" finds "suhbat".
func otherWord(a PaletteAction, word string) bool {
	word = plainApostrophes.Replace(strings.TrimPrefix(word, "/"))
	if len([]rune(word)) < 2 || strings.Contains(word, " ") {
		return false
	}
	id, _, _ := strings.Cut(a.ID, "/")
	return slices.ContainsFunc(strings.Fields(otherWords[id]), func(other string) bool {
		return strings.HasPrefix(other, word) || len([]rune(other)) >= 5 && strings.HasPrefix(word, other)
	})
}

// slashActions are the actions that "/" alone offers: the short list. Nil leaves
// "/" to the commands, as outside the Console.
func (w *Workspace) slashActions() []PaletteAction {
	c := w.consoleListOwner()
	if c == nil || c.actor != "owner" {
		return nil
	}
	return w.consoleActions(c, w.allActions(), false)
}

// slashRows are the rows of the message box after "/" and word: Actions while no
// word is typed, then the commands it fits.
func (w *Workspace) slashRows(c composerChat, word string) []composerRow {
	if word == "" {
		var rows []composerRow
		actions := w.slashActions()
		for i, a := range actions {
			group := ""
			if i == 0 || actions[i-1].group != a.group {
				group = a.group.name()
			}
			rows = append(rows, composerRow{text: upperFirst(a.Title), detail: group, act: a.ID})
		}
		if len(rows) > 0 {
			return rows
		}
	}
	return w.commandRows(c, word)
}

// takeSlashAction runs the chosen action of the message box's list and takes the
// "/" out of the box. It reports false when the row is a command.
func (w *Workspace) takeSlashAction(ctx context.Context) bool {
	s := &w.chatLine
	s.mu.Lock()
	id := ""
	if s.menu == menuCommands && s.selected < len(s.rows) {
		id = s.rows[s.selected].act
	}
	from, to := s.from, s.to
	if id != "" {
		s.closeLocked()
	}
	s.mu.Unlock()
	if id == "" {
		return false
	}
	w.chat.mu.Lock()
	if n := len([]rune(w.chat.view.Text())); from <= to && to <= n {
		w.chat.view.Splice(from, to, "")
	}
	w.chat.mu.Unlock()
	w.runSlashAction(ctx, id)
	return true
}

func (w *Workspace) runSlashAction(ctx context.Context, id string) {
	actions := w.slashActions()
	if i := slices.IndexFunc(actions, func(a PaletteAction) bool { return a.ID == id }); i >= 0 {
		w.actNow(ctx, KeyEvent{Type: KeyEnter, At: time.Now()}, actions[i], time.Now())
	} else {
		w.setOutput("That is not possible now: the work has moved on.", false)
	}
}

// lineActions are the same rows for the Board's own line, by their titles.
func (w *Workspace) lineActions() []string {
	if w.composer.Text() != "/" {
		return nil
	}
	var titles []string
	w.completionActions = w.slashActions()
	for _, a := range w.completionActions {
		titles = append(titles, a.Title)
	}
	return titles
}

// takeLineAction is takeSlashAction for the Board's own line.
func (w *Workspace) takeLineAction(ctx context.Context) bool {
	if w.completionIndex >= len(w.completionActions) {
		return false
	}
	id := w.completionActions[w.completionIndex].ID
	w.closeCompletion()
	w.composer.SetText("")
	w.runSlashAction(ctx, id)
	return true
}

// allActions is everything the palette can search, each with whether it can run
// now.
func (w *Workspace) allActions() []PaletteAction {
	return append(boardPaletteActions(w), w.registryPaletteActions()...)
}
