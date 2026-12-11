package tui

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/tui/board/layout"
	"github.com/Zen1th53/marshal/internal/viewdata"
	"github.com/Zen1th53/marshal/internal/webboard"
)

// memoryRefreshEvery is how often the open Memory view reads the store
// again. A closed view reads nothing.
var memoryRefreshEvery = 10 * time.Second

// memoryOverviewLimits bounds the queue and the recalls one read returns.
var memoryOverviewLimits = viewdata.MemoryOverviewLimits{Queue: 20, Recalls: 8}

// memorySource is everything the Memory view reads and decides through.
type memorySource interface {
	// MemoryOverview reads the counts, queue, recalls and tools.
	MemoryOverview(context.Context) (viewdata.MemoryOverview, error)
	// MemoryRecord reads one record for its evidence.
	MemoryRecord(context.Context, string) (model.MemoryRecordV2, error)
	// ReviewMemory keeps a candidate as durable or rejects it and returns
	// the review path's answer.
	ReviewMemory(ctx context.Context, id string, keep bool) (string, error)
	// ConfirmMemory confirms a durable agent record as owner memory at the
	// revision and digest the view read, and returns the owner-facing answer.
	ConfirmMemory(ctx context.Context, it viewdata.MemoryReviewQueueItem) (string, error)
}

// workspaceMemory reads the workspace's store and decides through the
// operator memory review: the path /memory allow and /memory deny take.
type workspaceMemory struct{ w *Workspace }

// memoryProjectID is the project the runtime keeps memory under; a
// store-only workspace falls back to its own project.
func (m workspaceMemory) projectID() string {
	m.w.mu.RLock()
	defer m.w.mu.RUnlock()
	if m.w.runtime != nil {
		return m.w.runtime.ProjectID()
	}
	return m.w.projectID
}

func (m workspaceMemory) MemoryOverview(ctx context.Context) (viewdata.MemoryOverview, error) {
	return m.w.queryReads().MemoryOverview(ctx, control.MemoryOverview{ProjectID: m.projectID(), Limits: memoryOverviewLimits})
}

func (m workspaceMemory) MemoryRecord(ctx context.Context, id string) (model.MemoryRecordV2, error) {
	return m.w.queryReads().MemoryRecord(ctx, control.MemoryRecord{ProjectID: m.projectID(), ID: id})
}

func (m workspaceMemory) ReviewMemory(ctx context.Context, id string, keep bool) (string, error) {
	verb := "deny"
	if keep {
		verb = "allow"
	}
	text, err := m.w.cmd.handleMemoryReview(ctx, []string{verb, id})
	if err != nil {
		return "", err
	}
	if strings.HasPrefix(text, "Usage:") {
		return "", fmt.Errorf("%s is no longer waiting review", id)
	}
	return text, nil
}

func (m workspaceMemory) ConfirmMemory(ctx context.Context, it viewdata.MemoryReviewQueueItem) (string, error) {
	owner, local, ok := ownerMemoryAuthority(m.w)
	if !ok {
		return "", errors.New("local owner authority is unavailable")
	}
	key := make([]byte, 16)
	if _, err := rand.Read(key); err != nil {
		return "", err
	}
	text, err := runOwnerMemoryOp(local(ctx), owner, "tui-memory", "memory/confirm", hex.EncodeToString(key), webboard.SettingPayload{Key: it.ID, MemoryRevision: it.Revision, MemoryDigest: it.ContentDigest})
	if err != nil {
		return "", errors.New(ownerMemoryRefusal(err))
	}
	return text, nil
}

// memoryViewState is the Memory view's data and selection. The follower
// writes the snapshot; the input loop the rest.
type memoryViewState struct {
	mu       sync.Mutex
	snap     memorySnapshot
	selected string
	pending  rune
	busy     string
	// evidence is the open evidence overlay; nil when closed.
	evidence []string
	// confirm is the whole record an owner confirm shows; nil when closed.
	confirm *memoryConfirmView
	// scroll is how far the view is scrolled down; max the furthest it
	// could go at the last paint. follow brings the selected candidate
	// into view at the next paint.
	scroll, max int
	follow      bool
}

// clampLocked keeps the selection on a record the two lists still have.
func (s *memoryViewState) clampLocked() {
	q := memoryItems(s.snap.Overview)
	if slices.ContainsFunc(q, func(it viewdata.MemoryReviewQueueItem) bool { return it.ID == s.selected }) {
		return
	}
	s.selected, s.pending, s.evidence, s.confirm = "", 0, nil, nil
	if len(q) > 0 {
		s.selected = q[0].ID
	}
}

func (s *memoryViewState) paint() memoryPaint {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clampLocked()
	return memoryPaint{Snap: s.snap, Selected: s.selected, Pending: s.pending, Busy: s.busy}
}

// memorySrc is the view's source: a test's fake, else the workspace store.
// Nil when there is no store to read.
func (w *Workspace) memorySrc() memorySource {
	if w.memSource != nil {
		return w.memSource
	}
	if w.store == nil {
		return nil
	}
	return workspaceMemory{w}
}

// wakeMemory tells the Memory follower the view opened, closed or changed.
func (w *Workspace) wakeMemory() {
	if w.memWake == nil {
		return
	}
	select {
	case w.memWake <- struct{}{}:
	default:
	}
}

// openMemoryView paints the Memory view in the Board's body and asks the
// follower for a fresh read.
func (w *Workspace) openMemoryView() {
	w.hostView.Store(false)
	if w.planView.Load() {
		w.closePlanView()
	}
	if w.archView.Load() {
		w.closeArchView()
	}
	if w.provView.Load() {
		w.closeProviderView()
	}
	if w.verView.Load() {
		w.closeVerifyView()
	}
	if w.secView.Load() {
		w.closeSecurityView()
	}
	w.mem.mu.Lock()
	w.mem.scroll, w.mem.pending, w.mem.evidence, w.mem.confirm, w.mem.follow = 0, 0, nil, nil, true
	w.mem.mu.Unlock()
	w.memView.Store(true)
	w.wakeMemory()
}

func (w *Workspace) closeMemoryView() {
	w.memView.Store(false)
	w.mem.mu.Lock()
	w.mem.pending, w.mem.evidence, w.mem.confirm = 0, nil, nil
	w.mem.mu.Unlock()
	w.wakeMemory()
}

// followMemory reads the overview when the Memory view opens, every
// memoryRefreshEvery while it stays open and after each decision. It
// sleeps on memWake while the view is closed, so a closed view costs no
// reads and no wakeups.
func (w *Workspace) followMemory(ctx context.Context) {
	for {
		if !w.memView.Load() {
			select {
			case <-ctx.Done():
				return
			case <-w.memWake:
			}
			continue
		}
		// Hidden behind the classic screen, the open view waits without
		// reading.
		if w.boardVisible() {
			w.refreshMemory(ctx)
		}
		t := time.NewTimer(memoryRefreshEvery)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-w.memWake:
			t.Stop()
		case <-t.C:
		}
	}
}

// refreshMemory reads the overview once. A failed read keeps the last
// overview and says why.
func (w *Workspace) refreshMemory(ctx context.Context) {
	src := w.memorySrc()
	if src == nil {
		return
	}
	o, err := src.MemoryOverview(ctx)
	if ctx.Err() != nil {
		return
	}
	w.mem.mu.Lock()
	w.mem.snap.At = time.Now()
	w.mem.snap.StorePath = memoryStorePath()
	logErr := err != nil && err.Error() != w.mem.snap.Err
	if err != nil {
		w.mem.snap.Err = err.Error()
	} else {
		w.mem.snap.Overview, w.mem.snap.Loaded, w.mem.snap.Err = o, true, ""
	}
	w.mem.clampLocked()
	w.mem.mu.Unlock()
	if logErr {
		w.logTUIError("Memory view", err)
	}
	if w.memView.Load() && w.boardVisible() {
		w.requestRepaint()
	}
}

// handleMemoryKey is the Memory view's keys. j and k pick a candidate or
// a record awaiting confirmation, a and r start a decision on a candidate
// and a starts an owner confirm on an awaiting record, each of which Enter
// confirms and Esc cancels; i shows the record's evidence, PgDn and PgUp
// scroll. While a confirm shows a record, j, k, PgDn and PgUp scroll it. 1, 3 and Esc return to
// the Board; h and 2 go to the Host view, 4 to the Providers view. Other keys go on to the
// composer and the global keys, never to the hidden Board's inbox.
func (w *Workspace) handleMemoryKey(event KeyEvent) bool {
	m := &w.mem
	m.mu.Lock()
	m.clampLocked()
	q := memoryItems(m.snap.Overview)
	confirmItem, confirming := memoryConfirmItem(m.snap.Overview, m.selected)
	sel, pending, evidence := m.selected, m.pending, m.evidence != nil || m.confirm != nil
	confirmOpen := m.confirm != nil
	// Enter confirms only the record the last paint showed whole, at the
	// revision and digest it showed.
	var shown *viewdata.MemoryReviewQueueItem
	if c := m.confirm; c != nil && c.shown && c.item.ID == sel {
		it := c.item
		shown = &it
	}
	m.mu.Unlock()
	move := func(delta int) {
		m.mu.Lock()
		m.selected = step(q, func(it viewdata.MemoryReviewQueueItem) string { return it.ID }, m.selected, delta)
		m.pending, m.evidence, m.confirm, m.follow = 0, nil, nil, true
		if len(q) == 0 {
			m.scroll = min(m.max, max(0, m.scroll+delta))
		}
		m.mu.Unlock()
	}
	scroll := func(delta int) {
		m.mu.Lock()
		was := m.scroll
		m.scroll = min(m.max, max(0, m.scroll+delta))
		still := m.scroll == was
		m.mu.Unlock()
		if still {
			// Nothing further to scroll: say so, so the key is not dead.
			if delta > 0 {
				w.memoryAnswer("Memory: at the end of the view; nothing further down", false)
			} else {
				w.memoryAnswer("Memory: at the top of the view; nothing further up", false)
			}
		}
	}
	empty := func(key string) {
		w.memoryAnswer(fmt.Sprintf("Memory: %s has nothing to act on · nothing is waiting review or your confirmation", key), false)
	}
	is := func(r rune) bool { return event.Type == KeyRune && event.Rune == r }
	switch {
	case event.Type == KeyEsc && (pending != 0 || evidence):
		m.mu.Lock()
		m.pending, m.evidence, m.confirm = 0, nil, nil
		m.mu.Unlock()
	case event.Type == KeyEsc, is('1'), is('3'):
		w.closeMemoryView()
	case is('h'), is('2'):
		if w.hostWatch.Load() == nil {
			return false
		}
		w.closeMemoryView()
		w.boardUI.hostScroll = 0
		w.hostView.Store(true)
	case is('4'):
		if w.providerSrc() == nil {
			return false
		}
		w.closeMemoryView()
		w.openProviderView()
	case is('7'), is('b'), is('8'):
		if !w.switchBodyView(event) {
			return false
		}
	case confirmOpen && (event.Type == KeyUp || is('k') || event.Type == KeyDown || is('j') || event.Type == KeyPgUp || event.Type == KeyPgDn):
		// The confirm overlay scrolls the record; the selection stays.
		m.mu.Lock()
		if c := m.confirm; c != nil {
			switch {
			case event.Type == KeyUp || is('k'):
				c.scrollBy(-1)
			case event.Type == KeyDown || is('j'):
				c.scrollBy(1)
			case event.Type == KeyPgUp:
				c.scrollBy(-max(1, c.page))
			default:
				c.scrollBy(max(1, c.page))
			}
		}
		m.mu.Unlock()
	case (event.Type == KeyUp || is('k')) && len(q) == 0:
		scroll(-1)
	case (event.Type == KeyDown || is('j')) && len(q) == 0:
		scroll(1)
	case event.Type == KeyUp, is('k'):
		move(-1)
	case event.Type == KeyDown, is('j'):
		move(1)
	case event.Type == KeyPgDn:
		scroll(10)
	case event.Type == KeyPgUp:
		scroll(-10)
	case (is('a') || is('r') || is('i')) && sel == "":
		empty(string(event.Rune))
	case is('a') && confirming:
		w.openMemoryConfirm(confirmItem)
	case is('r') && confirming:
		w.memoryAnswer("Durable memory. To tombstone it, run marshal memory tombstone "+sel+" --reason=TEXT in your terminal.", false)
	case is('a'), is('r'):
		if sel != "" {
			m.mu.Lock()
			if m.busy == "" {
				m.pending, m.evidence, m.confirm = event.Rune, nil, nil
			}
			m.mu.Unlock()
		}
	case is('i'):
		if sel != "" {
			if evidence {
				m.mu.Lock()
				m.pending, m.evidence, m.confirm = 0, nil, nil
				m.mu.Unlock()
			} else {
				w.openMemoryEvidence(sel)
			}
		}
	case event.Type == KeyEnter:
		switch {
		case pending == 'c' && confirming && shown != nil:
			w.confirmMemory(*shown)
		case pending == 'c' && confirming:
			w.memoryAnswer("Memory: Enter confirms "+sel+" after you read it to the end with j or PgDn. You can also review and confirm it with marshal memory confirm "+sel+".", false)
		case pending == 'a' || pending == 'r':
			w.decideMemory(sel, pending == 'a')
		}
	default:
		return false
	}
	return true
}

// decideMemory records the owner's decision on a candidate through the
// review path, off the input loop, then reads the overview again.
func (w *Workspace) decideMemory(id string, keep bool) {
	src := w.memorySrc()
	if src == nil || id == "" {
		return
	}
	w.mem.mu.Lock()
	if w.mem.busy != "" {
		w.mem.mu.Unlock()
		return
	}
	w.mem.busy, w.mem.pending = id, 0
	w.mem.mu.Unlock()
	started := w.startBackground(context.Background(), func(ctx context.Context) {
		text, err := src.ReviewMemory(ctx, id, keep)
		w.mem.mu.Lock()
		w.mem.busy = ""
		w.mem.mu.Unlock()
		switch {
		case err != nil:
			w.memoryAnswer("Memory review failed: "+err.Error(), true)
		case keep:
			w.memoryAnswer(firstNonEmpty(strings.TrimSpace(text), "Kept "+id+" as durable memory."), false)
		default:
			w.memoryAnswer(firstNonEmpty(strings.TrimSpace(text), "Rejected "+id+"."), false)
		}
		w.wakeMemory()
	})
	if !started {
		w.mem.mu.Lock()
		w.mem.busy = ""
		w.mem.mu.Unlock()
	}
}

// confirmMemory confirms a durable agent record as owner memory, off the
// input loop, then reads the overview again.
func (w *Workspace) confirmMemory(it viewdata.MemoryReviewQueueItem) {
	src := w.memorySrc()
	if src == nil || it.ID == "" {
		return
	}
	w.mem.mu.Lock()
	if w.mem.busy != "" {
		w.mem.mu.Unlock()
		return
	}
	w.mem.busy, w.mem.pending, w.mem.confirm = it.ID, 0, nil
	w.mem.mu.Unlock()
	started := w.startBackground(context.Background(), func(ctx context.Context) {
		text, err := src.ConfirmMemory(ctx, it)
		w.mem.mu.Lock()
		w.mem.busy = ""
		w.mem.mu.Unlock()
		if err != nil {
			w.memoryAnswer("Memory confirm failed: "+err.Error(), true)
		} else {
			w.memoryAnswer(firstNonEmpty(strings.TrimSpace(text), "Confirmed "+it.ID+" as owner memory."), false)
		}
		w.wakeMemory()
	})
	if !started {
		w.mem.mu.Lock()
		w.mem.busy = ""
		w.mem.mu.Unlock()
	}
}

// memoryAnswer shows a decision's answer in the footer until the next key.
func (w *Workspace) memoryAnswer(text string, isError bool) {
	w.mu.Lock()
	w.state.LastOutput = text
	w.state.LastOutputIsError = isError
	w.answer, w.answerIsError = text, isError
	w.mu.Unlock()
	// A new answer even when its text repeats the last one, so the Board
	// shows it again rather than treating it as already read.
	w.outputSeq.Add(1)
	w.requestRepaint()
}

// clearAnswerIf removes the footer answer when it still says text: a line
// that told what the chat waited for must not outlive the wait.
func (w *Workspace) clearAnswerIf(text string) {
	w.mu.Lock()
	if w.answer != text {
		w.mu.Unlock()
		return
	}
	w.state.LastOutput, w.state.LastOutputIsError = "", false
	w.answer, w.answerIsError = "", false
	w.mu.Unlock()
	w.outputSeq.Add(1)
	w.requestRepaint()
}

// memoryConfirmView is the whole record an owner confirm shows before Enter
// may confirm it. item carries the revision and digest of the record read,
// which is what the confirm binds to.
type memoryConfirmView struct {
	item   viewdata.MemoryReviewQueueItem
	header []string
	body   []string
	// offset is the first wrapped body row on screen and page how many body
	// rows the last paint showed, the step of PgDn and PgUp.
	offset, page int
	// seen is how many wrapped body rows, counted from the first, paints at
	// width seenWidth have drawn. Scrolling never skips a row, so seen only
	// grows while the owner reads down.
	seen, seenWidth int
	// shown is set once every row of the record has been on screen at the
	// current width; Enter confirms only then.
	shown bool
}

// scrollBy moves the body by delta rows; the paint clamps it.
func (c *memoryConfirmView) scrollBy(delta int) {
	c.offset = max(0, c.offset+delta)
}

// nonASCII reports text an ASCII terminal cannot draw as it is.
func (c *memoryConfirmView) nonASCII() bool {
	for _, s := range append(slices.Clone(c.header), c.body...) {
		if strings.ContainsFunc(s, func(r rune) bool { return r > 127 }) {
			return true
		}
	}
	return false
}

// openMemoryConfirm reads the awaiting record and opens it whole for the
// owner to read. A record that changed since the view read it is refused.
func (w *Workspace) openMemoryConfirm(it viewdata.MemoryReviewQueueItem) {
	src := w.memorySrc()
	if src == nil {
		return
	}
	w.mem.mu.Lock()
	busy := w.mem.busy != ""
	w.mem.mu.Unlock()
	if busy {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	rec, err := src.MemoryRecord(ctx, it.ID)
	if err != nil {
		if !errors.Is(err, model.ErrNotFound) {
			w.logTUIError("memory confirm", err)
		}
		w.memoryAnswer("Memory: couldn't read "+it.ID+" to show it whole; nothing was confirmed.", true)
		return
	}
	if rec.ID != it.ID || rec.Revision != it.Revision || rec.ContentDigest != it.ContentDigest {
		w.memoryAnswer("Memory: "+it.ID+" changed since the view read it; nothing was confirmed. Press a again after the view refreshes.", true)
		w.wakeMemory()
		return
	}
	w.mu.RLock()
	secrets := slices.Clone(w.state.KnownSecrets)
	w.mu.RUnlock()
	view := memoryConfirmContent(it, rec, secrets)
	w.mem.mu.Lock()
	if w.mem.selected == it.ID && w.mem.busy == "" {
		w.mem.pending, w.mem.evidence, w.mem.confirm = 'c', nil, view
	}
	w.mem.mu.Unlock()
}

// memoryConfirmContent is the record's text for the confirm overlay, cleaned
// like the evidence overlay.
func memoryConfirmContent(it viewdata.MemoryReviewQueueItem, rec model.MemoryRecordV2, secrets []string) *memoryConfirmView {
	clean := func(s string) string { return cleanBoard(RedactContent(s, secrets)) }
	view := &memoryConfirmView{item: it, header: []string{
		"title    " + clean(rec.Title),
		"category " + string(model.MemoryCategoryOf(rec)) + ", revision " + fmt.Sprint(rec.Revision) + ", " + memorySavedBy(rec.Authority, model.AuthorityAgent),
	}}
	if c := model.MemoryCategoryOf(rec); !app.MemoryCategoryBindsWorkers(c) {
		// Said before Enter, not only after: a confirmed note binds no worker.
		view.header = append(view.header, "! a confirmed "+string(c)+" is not sent to workers in the brief as binding owner memory. To bind workers, run marshal memory confirm "+clean(it.ID)+" and use --category to choose decision, requirement or preference.")
	}
	for _, l := range strings.Split(strings.TrimRight(RedactContent(rec.Body, secrets), "\n"), "\n") {
		view.body = append(view.body, strings.TrimRight(cleanBoard(l), " "))
	}
	return view
}

// memoryConfirmWarning is said before an owner confirm, as the Web Board's
// Memory tab says it.
const memoryConfirmWarning = "Confirming makes this owner memory that the project contract can require. A change to confirmed memory makes the accepted project contract out of date; the Marshal resubmits it and you accept it again before work continues."

// memoryConfirmLines lays the confirm overlay out at width w within h rows
// and records what it drew. Every rune of the title and body is drawn,
// wrapped, never cut; a body taller than the overlay scrolls with j, k,
// PgDn and PgUp. Enter may confirm only once every body row has been on
// screen (c.shown). readable is false when the terminal would draw some of
// the text as '?': then nothing can be confirmed here.
func memoryConfirmLines(c *memoryConfirmView, w, h int, readable bool) []string {
	id := cleanBoard(c.item.ID)
	title := wrapMemoryReviewLine("CONFIRM "+id+" AS OWNER MEMORY", w)
	elsewhere := func(why string) []string {
		c.shown = false
		out := append(title, "")
		for _, line := range wrapMemoryReviewLine(why+". To review and confirm it, run marshal memory confirm "+id+" in your terminal.", max(1, w-2)) {
			out = append(out, "  "+line)
		}
		return append(out, "", "esc closes")
	}
	if !readable {
		return elsewhere("This terminal cannot draw all of the record's text")
	}
	inner := max(1, w-4)
	top := append(slices.Clone(title), "")
	for _, l := range c.header {
		for _, seg := range wrapMemoryReviewLine(l, inner) {
			top = append(top, "  "+seg)
		}
	}
	top = append(top, "")
	for _, seg := range wrapMemoryReviewLine("! "+memoryConfirmWarning, inner) {
		top = append(top, "  "+seg)
	}
	var rows []string
	for _, l := range c.body {
		for _, seg := range wrapMemoryReviewLine(l, inner) {
			rows = append(rows, "    "+seg)
		}
	}
	confirmFooter := wrapMemoryReviewLine("Enter confirms this whole text as owner memory · j k scroll · esc cancels", w)
	readFooter := wrapMemoryReviewLine("read to the end (j, PgDn) before Enter can confirm · esc cancels", w)
	page := h - len(top) - 3 - max(len(confirmFooter), len(readFooter)) // the body label and two blank rows
	if page < 1 {
		return elsewhere("The record does not fit at this terminal size")
	}
	if c.seenWidth != w {
		// A new width wraps the text again: read it from the top.
		c.offset, c.seen, c.seenWidth = 0, 0, w
	}
	c.page = page
	c.offset = min(c.offset, max(0, len(rows)-page))
	end := min(len(rows), c.offset+page)
	if c.offset <= c.seen {
		c.seen = max(c.seen, end)
	}
	c.shown = c.seen >= len(rows)
	label := "  body"
	if len(rows) > page {
		label = fmt.Sprintf("  body, rows %d-%d of %d", c.offset+1, end, len(rows))
	}
	out := append(top, "", label)
	out = append(out, rows[c.offset:end]...)
	footer := confirmFooter
	if !c.shown {
		footer = readFooter
	}
	return append(append(out, ""), footer...)
}

// openMemoryEvidence opens the evidence overlay for a candidate: its
// evidence references when it has any, and its fields either way.
func (w *Workspace) openMemoryEvidence(id string) {
	src := w.memorySrc()
	if src == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	rec, err := src.MemoryRecord(ctx, id)
	if err != nil && !errors.Is(err, model.ErrNotFound) {
		w.logTUIError("memory evidence", err)
	}
	w.mu.RLock()
	secrets := slices.Clone(w.state.KnownSecrets)
	w.mu.RUnlock()
	lines := memoryEvidenceLines(id, rec, err, secrets)
	w.mem.mu.Lock()
	if w.mem.selected == id {
		w.mem.evidence = lines
	}
	w.mem.mu.Unlock()
}

// memoryEvidenceLines is the evidence overlay's text. Record text is
// untrusted: it is redacted and stripped of control characters.
func memoryEvidenceLines(id string, rec model.MemoryRecordV2, err error, secrets []string) []string {
	clean := func(s string) string { return cleanBoard(RedactContent(s, secrets)) }
	out := []string{"EVIDENCE " + clean(id), ""}
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return append(out, "  the record is gone from the store", "", "esc closes")
		}
		return append(out, "  Couldn't load the evidence.", "", "esc closes")
	}
	kv := func(k, v string) {
		if strings.TrimSpace(v) != "" {
			out = append(out, "  "+PadCell(k, 12)+" "+v)
		}
	}
	kv("title", clean(rec.Title))
	kv("kind", strings.Join([]string{string(rec.Kind), string(rec.Lifecycle), "revision " + fmt.Sprint(rec.Revision)}, " · "))
	kv("confidence", joinNonEmpty(" · ", string(rec.Confidence), memorySavedBy(rec.Authority, model.AuthorityAgent)))
	kv("scope", joinNonEmpty(":", clean(rec.Scope), clean(rec.ScopeID)))
	kv("source", joinNonEmpty(" · ", clean(rec.Source.Kind), clean(rec.Source.Reference), clean(rec.Source.AgentID)))
	kv("session", joinNonEmpty(" · ", clean(firstNonEmpty(rec.SessionID, rec.Source.SessionID)), clean(firstNonEmpty(rec.RunID, rec.Source.RunID))))
	if !rec.ObservedAt.IsZero() {
		kv("observed", rec.ObservedAt.UTC().Format("2006-01-02 15:04 UTC"))
	}
	kv("commit", clean(joinNonEmpty(" · ", rec.HeadCommit, rec.BranchName)))
	if len(rec.EvidenceIDs) > 0 {
		kv("evidence", count(len(rec.EvidenceIDs), "ref", "refs"))
		for _, e := range rec.EvidenceIDs[:min(8, len(rec.EvidenceIDs))] {
			out = append(out, "    "+clean(e))
		}
		if len(rec.EvidenceIDs) > 8 {
			out = append(out, fmt.Sprintf("    … %d more", len(rec.EvidenceIDs)-8))
		}
	} else {
		kv("evidence", "none recorded · the fields above are all there is")
	}
	if body := strings.TrimSpace(RedactContent(rec.Body, secrets)); body != "" {
		out = append(out, "", "  body · untrusted until reviewed")
		lines := strings.Split(body, "\n")
		for _, l := range lines[:min(8, len(lines))] {
			out = append(out, "    "+cleanBoard(l))
		}
		if len(lines) > 8 {
			out = append(out, fmt.Sprintf("    … %d more lines", len(lines)-8))
		}
	}
	if rec.Lifecycle == model.MemoryDurable || rec.Lifecycle == model.MemoryVerified {
		return append(out, "", "esc or i closes · a confirm as owner memory")
	}
	return append(out, "", "esc or i closes · a keep · r reject")
}

// paintMemory paints the Memory view through the workspace's state and
// keeps the scroll the paint settled on.
func (w *Workspace) paintMemory(l layout.Layout, th *Theme, v boardVisual) []string {
	paint := w.mem.paint()
	paint.Snap.MCP = w.mcpFailure()
	w.mem.mu.Lock()
	scroll, follow := w.mem.scroll, w.mem.follow
	evidence := slices.Clone(w.mem.evidence)
	paint.Pending = w.mem.pending
	if confirm := w.mem.confirm; confirm != nil {
		r := l.Overlay(0)
		// An ASCII terminal would draw some of the text as '?'.
		evidence = memoryConfirmLines(confirm, r.W, r.H, v.unicode() || !confirm.nonASCII())
	}
	w.mem.mu.Unlock()
	lines, scroll, maxScroll := paintMemory(l, th, v, paint, scroll, follow, evidence)
	w.mem.mu.Lock()
	w.mem.scroll, w.mem.max, w.mem.follow = scroll, maxScroll, false
	w.mem.mu.Unlock()
	return lines
}

// paintMemory paints the Memory view in the Board's body with the Board's
// header and footer around it, and the evidence overlay when it is open.
// It returns the frame, the scroll it painted at and the furthest scroll.
func paintMemory(l layout.Layout, th *Theme, v boardVisual, m memoryPaint, scroll int, follow bool, evidence []string) ([]string, int, int) {
	hl := l
	hl.Rules = nil
	hl.Panes = nil
	for _, p := range l.Panes {
		if boardBar(p.ID) {
			hl.Panes = append(hl.Panes, p)
		}
	}
	hl.Panes = append(hl.Panes, layout.Pane{ID: memoryPane, Rect: viewGutter(l.Body), Density: layout.Full})
	maxScroll := 0
	lines := paintBoard(hl, th, func(p layout.Pane) []string {
		if p.ID == memoryPane {
			var out []string
			out, scroll, maxScroll = v.memoryRender(m, p.Rect.W, p.Rect.H, scroll, follow)
			return out
		}
		return v.render(p)
	})
	if evidence != nil {
		if !v.unicode() {
			evidence = hostASCII(evidence, l.Overlay(0).W)
		}
		if m.Pending == 'c' {
			lines = overlayBoardClear(lines, l, th, 0, evidence)
		} else {
			lines = overlayBoard(lines, l, th, 0, evidence)
		}
	}
	return lines, scroll, maxScroll
}
