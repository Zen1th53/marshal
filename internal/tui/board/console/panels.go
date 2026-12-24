package console

import "strings"

// PanelControls is supplied afresh after higher-priority key handlers. Keys
// means Console KEYS with no competing editor, decision or legacy view.
// Advanced is the effective shared preference, including after a failed save.
// A nil callback or absent feed removes that capability.
type PanelControls struct {
	Keys, Advanced          bool
	Logs, Tasks, Host       bool
	SetAdvanced             func(bool)
	OpenArchitectureWeb     func()
	Chat, Reviews, Settings func()
	OpenTask                func(id string)
	// Capture returns a one-shot restoration of the underlying focus and selection.
	Capture func() func()
}

type panelAction int

const (
	noAction panelAction = iota
	toggleAdvanced
	showLogs
	showTasks
	showHost
	openWeb
	showChat
	showReviews
	showLimits // limits and host
	showRuns
	showSettings
)

// PanelItem is a contribution to the existing help or Functions list.
// Keep the item itself for hit testing, never a filtered row number.
type PanelItem struct {
	Key, Label string
	action     panelAction
}

func (i PanelItem) Focusable() bool { return i.action != noAction }

// Covers reports an item that opens a page in the Console's own frame.
func (i PanelItem) Covers() bool {
	switch i.action {
	case showLogs, showTasks, showHost, showRuns, showLimits:
		return true
	}
	return false
}

// Line is also the plain text for a screen reader. Disabled text has no
// shortcut, action or focus treatment even if the caller requests selection.
func (i PanelItem) Line(v StatusView, width int, selected bool) string {
	if !i.Focusable() {
		return v.paintStatus(v.field("  "+i.Label, width), statusMuted, false)
	}
	mark, tone := "  ", statusNormal
	if selected {
		mark, tone = v.glyph("› ", "> "), statusBold
	}
	return v.paintStatus(v.field(mark, min(2, width)), statusAccent, false) + v.paintStatus(v.field(strings.TrimSpace(i.Key+"  "+i.Label), width-2), tone, false)
}

// Items returns the Console additions only. Pass palette=false for Keys.
// Filter before navigating so a match on unavailable text cannot fall
// through to the previously selected command.
func (c PanelControls) Items(palette bool, query string) []PanelItem {
	var rows []PanelItem
	add := func(ok bool, key, label string, a panelAction) {
		if ok && strings.Contains(strings.ToLower(label+" "+key), strings.ToLower(strings.TrimSpace(query))) {
			rows = append(rows, PanelItem{key, label, a})
		}
	}
	add(c.SetAdvanced != nil, "A", "Advanced on or off", toggleAdvanced)
	add(c.Tasks, "l", "Limits and host", showLimits)
	add(c.Tasks, "r", "Runs", showRuns)
	add(c.Tasks && !c.Advanced, "t", "Tasks", showTasks)
	if !c.Advanced {
		return rows
	}
	add(palette && c.Chat != nil, "", "Chat", showChat)
	add(c.OpenArchitectureWeb != nil, "o", "Architecture in the Web", openWeb)
	add(c.Logs, "L", "Logs", showLogs)
	add(c.Tasks, "t", "Tasks and lanes", showTasks)
	add(palette && c.Reviews != nil, "", "Reviews", showReviews)
	add(c.Host, "h", "Host", showHost)
	add(palette && c.Settings != nil, "", "Settings", showSettings)
	add(true, "", "Security  soon (unavailable)", noAction)
	return rows
}

// NextPanelItem returns -1 when the filtered list has no focus target.
func NextPanelItem(rows []PanelItem, from int, backwards bool) int {
	step := 1
	if backwards {
		step = -1
	}
	if from < 0 || from >= len(rows) {
		from = -1
		if backwards {
			from = 0
		}
	}
	for range rows {
		from = (from + step + len(rows)) % len(rows)
		if rows[from].Focusable() {
			return from
		}
	}
	return -1
}

// Panels belongs to one Console session. No timers, polling or I/O.
// Call Sync on snapshot changes and Close on leaving the Console.
type Panels struct {
	active  panelAction
	restore func()
	logs    panelLogs
	tasks   []panelTask
	task    int
	expand  bool // the selected run is open
	host    []panelSample
	limits  []panelLimit
	scroll  int // the first line of Limits and host
	most    int
	auto    bool
	goal    string
	stages  []panelStage
	notice  string
	places  []PanelPlace
}

// PanelPlace is a part of the panel painted last that stands for a key, counted
// from the panel's first cell. Click takes it.
type PanelPlace struct {
	Row, X0, X1 int
	Key         string // what the click sends once the row is chosen
	row         string // the row it opens, "" for a word of the last line
}

// Name tells the places of a panel apart.
func (p PanelPlace) Name() string { return p.Key + ":" + p.row }

// Places are the clickable parts of the panel painted last.
func (p *Panels) Places() []PanelPlace { return p.places }

// Point moves the selection to the row of a place, so that its key acts on it.
// It refuses a row that has left the panel since the paint.
func (p *Panels) Point(place PanelPlace) bool {
	if place.row == "" {
		return p.Open()
	}
	switch p.active {
	case showLogs:
		for i, e := range p.logs.shown {
			if e.ID == place.row {
				if i != p.logs.cursor {
					p.logs.cursor, p.logs.expanded = i, false
				}
				return true
			}
		}
	case showTasks, showRuns:
		for i, t := range p.tasks {
			if t.key() == place.row {
				if i != p.task {
					p.task, p.expand = i, false
				}
				return true
			}
		}
	}
	return false
}

// Selected is the chosen row of Runs or Tasks and whether it is opened.
func (p *Panels) Selected() (row string, open bool) {
	if len(p.tasks) == 0 {
		return "", false
	}
	return p.tasks[p.task].key(), p.expand
}

// key names a task among the rows of the panel.
func (t panelTask) key() string { return t.id + "/" + t.name }

func (p *Panels) Open() bool { return p.active != noAction }

func (p *Panels) available(c PanelControls) bool {
	switch p.active {
	case showLogs:
		return c.Advanced && c.Logs
	case showTasks, showRuns, showLimits:
		return c.Tasks
	case showHost:
		return c.Advanced && c.Host
	}
	return false
}

func (p *Panels) Close() {
	restore := p.restore
	*p = Panels{}
	if restore != nil {
		restore()
	}
}

// Choose handles both Enter and pointer activation. Recheck current
// capabilities and the filter in case the menu changed since paint.
func (p *Panels) Choose(c PanelControls, query string, item PanelItem) bool {
	if !c.Keys || !item.Focusable() {
		return false
	}
	for _, current := range c.Items(true, query) {
		if item == current {
			return p.activate(c, item.action)
		}
	}
	return false
}

func (p *Panels) activate(c PanelControls, a panelAction) bool {
	switch a {
	case toggleAdvanced:
		p.Close()
		c.SetAdvanced(!c.Advanced)
	case showLogs, showTasks, showHost, showRuns, showLimits:
		if p.active == a {
			p.Close()
			break
		}
		if !p.Open() && c.Capture != nil {
			p.restore = c.Capture()
		}
		p.active, p.task, p.expand, p.scroll = a, 0, false, 0
	case openWeb:
		p.Close()
		c.OpenArchitectureWeb()
	case showChat, showReviews, showSettings:
		p.Close()
		switch a {
		case showChat:
			c.Chat()
		case showReviews:
			c.Reviews()
		case showSettings:
			c.Settings()
		}
	default:
		return false
	}
	return true
}

// Key takes normalized KEYS input. The optional hint belongs only in the
// local hint line. Unhandled input continues through the old key map.
func (p *Panels) Key(c PanelControls, key string) (handled bool, hint string) {
	if !c.Keys || key == "" {
		return false, ""
	}
	if p.Open() && !p.available(c) {
		p.Close()
	}
	if !c.Advanced && (key == "L" && c.Logs || key == "h" && c.Host) && c.SetAdvanced != nil {
		return true, "press A for advanced"
	}
	for _, row := range c.Items(false, "") {
		if key == row.Key {
			return p.activate(c, row.action), ""
		}
	}
	if !p.Open() {
		return false, ""
	}
	if p.active == showLogs && p.logs.key(key) {
		return true, ""
	}
	if key == "esc" {
		p.Close()
		return true, ""
	}
	switch key {
	case "j", "down", "k", "up":
		delta := 1
		if key == "k" || key == "up" {
			delta = -1
		}
		switch {
		case p.active == showLimits:
			p.scroll = max(0, min(p.most, p.scroll+delta))
		case (p.active == showTasks || p.active == showRuns) && len(p.tasks) > 0:
			next := max(0, min(len(p.tasks)-1, p.task+delta))
			p.expand = p.expand && next == p.task
			p.task = next
		}
	case "enter":
		if p.active == showRuns {
			p.expand = !p.expand && len(p.tasks) > 0
		}
		if p.active == showTasks && len(p.tasks) > 0 && c.OpenTask != nil {
			id := p.tasks[p.task].id
			if id != "" {
				p.Close()
				c.OpenTask(id)
			}
		}
	default:
		return false, ""
	}
	return true, ""
}
