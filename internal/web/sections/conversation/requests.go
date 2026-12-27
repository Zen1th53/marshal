package conversation

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/Zen1th53/marshal/internal/web/sections/conversation/attached"
	"github.com/Zen1th53/marshal/internal/web/sections/conversation/pair"
)

const (
	turnsShown  = 30  // turns in one frame; the page asks for the earlier ones
	keptAnswers = 128 // answers a page may ask for again
	keptFiles   = 256
)

// request is what the page asks of the conversation. A request that is asked
// again under the same number is not carried out a second time.
type request struct {
	Conversation string   `json:"conversation"`
	Request      string   `json:"request"`
	Action       string   `json:"action"`
	Target       string   `json:"target"`
	Text         string   `json:"text"`
	Turn         string   `json:"turn"`
	Value        string   `json:"value"`
	Provider     string   `json:"provider"`
	Files        []string `json:"files"`
	Message      string   `json:"message"`
	Revision     int      `json:"revision"`
	Next         string   `json:"next"`
	Seat         string   `json:"seat"` // "second" for the second of two models
}

// reply is the answer. Only what the action asked for is set.
type reply struct {
	Status   string           `json:"status"`
	Text     string           `json:"text"`
	Current  string           `json:"current,omitempty"`
	File     string           `json:"file,omitempty"`
	Place    map[string]any   `json:"place,omitempty"`
	Sessions []map[string]any `json:"sessions,omitempty"`
	Turns    []map[string]any `json:"turns,omitempty"`
	More     bool             `json:"more,omitempty"`
	Files    []string         `json:"files,omitempty"`
	Waits    bool             `json:"waits,omitempty"` // the message waits for its turn
	Notes    []string         `json:"notes,omitempty"`
	Others   bool             `json:"others,omitempty"` // talks from outside Marshal can be looked for
	Message  string           `json:"message,omitempty"`
	Revision int              `json:"revision,omitempty"`
	Opened   string           `json:"opened,omitempty"` // the conversation that the page shows now
}

type settled struct {
	digest [32]byte
	done   chan struct{}
	reply  reply
}

func done() reply               { return reply{Status: "done"} }
func refused(text string) reply { return reply{Status: "refused", Text: text} }

func outcome(why string) reply {
	if why != "" {
		return refused(why)
	}
	return done()
}

// Say sends a message of the page's own message box.
func (c *Chat) Say(card, text string) (why string) {
	c.mu.Lock()
	if card != c.card() {
		c.mu.Unlock()
		return "The conversation changed. Check it before sending."
	}
	t := c.open
	c.mu.Unlock()
	why, _ = c.send(t, text, nil)
	return why
}

// Decide answers the question on the page.
func (c *Chat) Decide(card, value, words string) (why string) { return c.answer(card, value, words) }

// Talk answers one request of the page. ctx ends when the page waits for the answer no more.
func (c *Chat) Talk(ctx context.Context, part string, body []byte) any {
	var q request
	if json.Unmarshal(body, &q) != nil {
		return refused("The request could not be read.")
	}
	// The list only reads. One whose page went away is cut off, and that is no answer to
	// keep for when it is asked for again.
	if q.Request == "" || part+" "+q.Action == "conversation sessions" {
		return c.carryOut(ctx, part, q)
	}
	if len(q.Request) > 256 {
		return refused("The request could not be read.")
	}
	data, _ := json.Marshal(q)
	digest := sha256.Sum256(append(data, part...))
	c.mu.Lock()
	known := c.answers[q.Request]
	if known == nil {
		if c.expired[sha256.Sum256([]byte(q.Request))] {
			c.mu.Unlock()
			return refused("The result of that earlier request is no longer available. Check the conversation.")
		}
		mine := &settled{done: make(chan struct{}), digest: digest}
		c.answers[q.Request] = mine
		c.mu.Unlock()
		mine.reply = c.carryOut(ctx, part, q)
		c.mu.Lock()
		close(mine.done)
		c.order = append(c.order, q.Request)
		if len(c.order) > keptAnswers {
			// Keep only the identifier after dropping a potentially large reply.
			c.expired[sha256.Sum256([]byte(c.order[0]))] = true
			delete(c.answers, c.order[0])
			c.order = c.order[1:]
		}
		c.mu.Unlock()
		return mine.reply
	}
	c.mu.Unlock()
	if known.digest != digest {
		return refused("This request was already used for something else.")
	}
	select {
	case <-known.done:
		return known.reply
	case <-ctx.Done():
		return refused("The request was interrupted. Check the conversation.")
	}
}

func (c *Chat) carryOut(ctx context.Context, part string, q request) reply {
	if part == "conversation" {
		switch q.Action {
		case "new", "resume", "copy", "delete", "rename", "pin", "arrived", "send-again":
			if !c.switching.TryLock() {
				return refused("Another conversation change is in progress. Try again in a moment.")
			}
			defer c.switching.Unlock()
		}
	}
	c.mu.Lock()
	t := c.open
	c.mu.Unlock()
	if q.Conversation != "" && q.Conversation != t.page && q.Action != "sessions" {
		return refused("Another conversation is open now.")
	}
	// The list is about all conversations, everything else about the open one.
	switch part + " " + q.Action {
	case "conversation sessions":
		return c.list(ctx, q.Text)
	case "conversation resume":
		return outcome(c.resume(q.Target))
	case "conversation new":
		c.mu.Lock()
		// A copy from before the first message has no turns, and is one all the same.
		used := len(c.open.turns) > 0 || c.open.kept != ""
		c.mu.Unlock()
		if used {
			c.show(c.fresh())
			c.askLast()
		}
		c.changed()
		return done()
	case "conversation noticed":
		// One that came since the page was drawn has not been read yet.
		c.mu.Lock()
		read, err := strconv.Atoi(q.Value)
		if err != nil || read < 0 || read > len(c.notices) || q.Revision != c.dismissed {
			c.mu.Unlock()
			return refused("The notices have changed.")
		}
		c.dismissed += read
		c.notices = slices.Clone(c.notices[read:])
		c.mu.Unlock()
		c.changed()
		return done()
	case "conversation close-told":
		c.closeTold(q.Value)
		return done()
	case "conversation rename":
		if strings.TrimSpace(q.Text) == "" {
			return refused("A conversation needs a name.")
		}
		return failure(c.needs.Rename(c.keptID(q.Target), strings.TrimSpace(q.Text)))
	case "conversation pin":
		if c.needs.Pin == nil {
			return refused("This is not offered here.")
		}
		return failure(c.needs.Pin(c.keptID(q.Target), q.Value == "on"))
	case "conversation elsewhere":
		return c.elsewhere()
	case "conversation copy":
		return c.copy(q.Target, q.Turn)
	case "conversation delete":
		return c.remove(c.keptID(q.Target))
	}
	if q.Conversation != t.page {
		return refused("Another conversation is open now.")
	}
	switch part + " " + q.Action {
	case "conversation earlier":
		return c.earlier(t, q.Turn)
	case "provider here":
		c.look()
		c.askProject()
		c.mu.Lock()
		defer c.mu.Unlock()
		return reply{Status: "done", Place: map[string]any{"folder": c.project.Folder, "branch": c.project.Branch}}
	case "provider unpoint":
		return outcome(c.About(q.Conversation, "", ""))
	case "provider send":
		if len(q.Files) > 8 {
			return refused("A message takes at most eight files.")
		}
		files := make([]upload, 0, len(q.Files))
		seen := map[string]bool{}
		c.mu.Lock()
		for _, id := range q.Files {
			f, ok := c.attached[id]
			if !ok || f.chat != t.page || seen[id] {
				c.mu.Unlock()
				return refused("An attachment is missing, repeated or belongs to another conversation. Check the files before sending again.")
			}
			seen[id] = true
			files = append(files, f)
		}
		c.mu.Unlock()
		attached := make([]File, 0, len(files))
		for _, f := range files {
			if !f.intact() {
				return refused("An attached file has changed or cannot be read. Attach it again.")
			}
			attached = append(attached, f.File)
		}
		why, waits := c.send(t, q.Text, attached)
		if why == "" && len(files) > 0 {
			// The message keeps the paths, including while it waits in the queue.
			c.mu.Lock()
			for _, id := range q.Files {
				delete(c.attached, id)
			}
			c.mu.Unlock()
		}
		out := outcome(why)
		out.Waits = waits
		return out
	case "provider files":
		return c.find(q.Text)
	case "conversation text", "conversation edit", "conversation move", "conversation remove", "conversation send-now", "conversation continue",
		"conversation arrived", "conversation send-again", "conversation bring-back":
		return c.queue(t, q)
	case "provider second", "provider swap", "provider alone", "provider who", "provider act-on":
		return c.two(t, q)
	case "provider resend":
		return outcome(c.resend(t, q.Turn))
	case "provider stop":
		if who, one := pair.Of(q.Value); one && who != Both {
			return outcome(c.stopOne(t, who, q.Turn))
		}
		return outcome(c.stop(t, q.Turn))
	case "provider model":
		if q.Seat == string(OnlySecond) {
			return c.pickSecond(t, q.Provider, q.Value)
		}
		return c.pickModel(t, q.Provider, q.Value)
	case "provider mode":
		return c.pickMode(t, q.Provider, q.Value)
	case "provider level":
		if q.Seat == string(OnlySecond) {
			return c.levelSecond(t, q.Value)
		}
		return c.pickEffort(t, q.Value)
	}
	return refused("This is not offered here.")
}

// askProject reads what is known of the project once more. It asks outside, so it
// is called without mu.
func (c *Chat) askProject() {
	if project, err := c.needs.Project(); err == nil {
		c.mu.Lock()
		changed := c.project != project
		c.project = project
		c.mu.Unlock()
		if changed {
			c.changed()
		}
	}
}

func failure(err error) reply {
	if err != nil {
		return refused(err.Error())
	}
	return done()
}

// keptID turns the page's own number of an open conversation into the kept one.
func (c *Chat) keptID(id string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if id == c.open.page {
		return c.open.kept
	}
	return id
}

func (c *Chat) list(ctx context.Context, find string) reply {
	var rows []map[string]any
	c.mu.Lock()
	page, kept := c.open.page, c.open.kept
	c.mu.Unlock()
	row := func(id, title, note string, readOnly bool) map[string]any {
		if id == kept {
			id = page
		}
		r := map[string]any{"id": id, "title": title, "note": note, "readOnly": readOnly}
		rows = append(rows, r)
		return r
	}
	if find = strings.TrimSpace(find); find != "" {
		ctx, stop := context.WithCancel(ctx)
		defer stop()
		defer context.AfterFunc(c.ctx, stop)()
		found, err := c.needs.Search(ctx, find)
		if err != nil {
			return refused(err.Error())
		}
		seen := map[string]bool{}
		for _, f := range found {
			if !seen[f.Conversation] {
				seen[f.Conversation] = true
				row(f.Conversation, f.Title, f.Note, f.ReadOnly)["excerpt"] = f.Excerpt
			}
		}
		return reply{Status: "done", Sessions: rows}
	}
	all, err := c.needs.Conversations()
	if err != nil {
		return refused(err.Error())
	}
	if c.needs.Pin != nil {
		slices.SortStableFunc(all, func(a, b Summary) int {
			switch {
			case a.Pinned == b.Pinned:
				return 0
			case a.Pinned:
				return -1
			}
			return 1
		})
	}
	for _, s := range all {
		r := row(s.ID, s.Title, s.Note, s.ReadOnly)
		if !s.Last.IsZero() {
			r["updatedAt"] = s.Last.Format(time.RFC3339)
		}
		if c.needs.Pin != nil && !s.ReadOnly {
			r["pin"], r["pinned"] = true, s.Pinned
		}
		r["copy"] = c.needs.Copy != nil && !s.ReadOnly
	}
	return reply{Status: "done", Sessions: rows, Others: c.needs.Elsewhere != nil}
}

func (c *Chat) remove(id string) reply {
	if err := c.needs.Delete(id); err != nil {
		return refused(err.Error())
	}
	c.mu.Lock()
	gone := c.open.kept == id
	c.beside = slices.DeleteFunc(c.beside, func(b *beside) bool { return b.talk.kept == id })
	c.mu.Unlock()
	if gone {
		c.show(c.fresh())
	}
	c.askLast()
	c.changed()
	return done()
}

func (c *Chat) show(t *talk) {
	c.mu.Lock()
	c.open = t
	c.mu.Unlock()
}

// earlier returns the turns before the oldest one the page shows.
func (c *Chat) earlier(t *talk, oldest string) reply {
	c.mu.Lock()
	defer c.mu.Unlock()
	for i, r := range t.turns {
		if r.id != oldest {
			continue
		}
		from := max(0, i-turnsShown)
		return reply{Status: "done", Turns: c.drawTurns(t.turns[from:i]), More: from > 0}
	}
	return refused("These messages are not here any more.")
}

// pick changes the lead. What the root keeps of it counts in every window; without
// Needs.Two it is kept with the next message only.
func (c *Chat) pick(t *talk, id string, f func() (why string)) reply {
	c.mu.Lock()
	two := c.needs.Two != nil && (t.second != nil || len(t.turns) > 0 || t.kept != "")
	if !two {
		if why := f(); why != "" {
			c.mu.Unlock()
			return refused(why)
		}
		t.picked = true
	}
	c.mu.Unlock()
	if two {
		if out := c.changeTwo(t, f); out.Status != "done" {
			return out
		}
	} else {
		c.changed()
	}
	return reply{Status: "done", Current: id}
}

func (c *Chat) pickModel(t *talk, engine, id string) reply {
	out := c.pick(t, id, func() string { return c.setModel(t, engine, id) })
	if out.Status == "done" {
		c.mu.Lock()
		c.lastPick = Voice{Engine: t.engine, Model: t.model}
		c.mu.Unlock()
	}
	return out
}

// setModel says why it did not. It needs mu.
func (c *Chat) setModel(t *talk, engine, id string) string {
	if engine == "" {
		engine = c.engineOf(t).ID
	}
	m, offered := c.offered(engine, id)
	if !offered {
		return "This model is not offered now."
	}
	if _, s := c.voices(t); s != nil && s.Engine == engine && s.Model == id {
		return "It is the second model of this conversation already. Swap the two instead."
	}
	c.named(t, c.engineOf(t).ID)
	// An engine that comes back starts as in a new conversation, unless it is known
	// by name which mode it had here.
	if engine != c.engineOf(t).ID && t.modes[engine].id == "" {
		delete(t.modes, engine)
	}
	t.engine, t.model, t.chosen = engine, id, true
	if t.leveled && c.engineNamed(engine).levels(m) && effortOf(m, t.effort) != t.effort {
		t.effort, t.leveled = "", false
	}
	return ""
}

func (c *Chat) offered(engine, id string) (Model, bool) {
	for _, e := range c.engines {
		for _, m := range e.Models {
			if e.ID == engine && m.ID == id {
				return m, true
			}
		}
	}
	return Model{}, false
}

func (c *Chat) pickEffort(t *talk, id string) reply {
	return c.pick(t, id, func() string {
		if efforts := modelOf(c.engineOf(t), t.model).Efforts; id == "" || effortOf(Model{Efforts: efforts}, id) != id {
			return "This thinking level is not offered now."
		}
		t.effort, t.leveled = id, true
		return ""
	})
}

// pickMode chooses the permission mode of the engine whose menu was open: two
// engines can have modes of one ID.
func (c *Chat) pickMode(t *talk, engine, id string) reply {
	c.mu.Lock()
	if e := c.engineOf(t); e.ID != engine || !e.offers(id) {
		c.mu.Unlock()
		return refused("This permission mode is not offered now.")
	}
	t.setMode(engine, mode{id: id, next: true})
	t.picked = true
	c.mu.Unlock()
	c.changed()
	return reply{Status: "done", Current: id}
}

type upload struct {
	File
	chat, request string
	digest        [32]byte
}

func (u upload) intact() bool {
	info, err := os.Lstat(u.Path)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	f, err := os.Open(u.Path)
	if err != nil {
		return false
	}
	defer f.Close()
	sum := sha256.New()
	_, err = io.Copy(sum, f)
	return err == nil && slices.Equal(sum.Sum(nil), u.digest[:])
}

// Attach keeps a private copy with the original file name. A retry must
// identify the same contents and conversation.
func (c *Chat) Attach(chat, request, kind, name string, body []byte) any {
	if chat == "" || request == "" || len(request) > 256 {
		return refused("The file request could not be read.")
	}
	digest := sha256.Sum256(body)
	name = plainName(name, kind)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ctx.Err() != nil {
		return refused("Marshal is closing.")
	}
	if chat != c.open.page {
		return refused("Another conversation is open now.")
	}
	for id, f := range c.attached {
		if f.request == request {
			if f.chat != chat || f.Name != name || f.digest != digest {
				return refused("That upload was for another file or conversation.")
			}
			return reply{Status: "done", File: id}
		}
	}
	if len(c.attached) >= keptFiles {
		for id, f := range c.attached {
			if f.chat != chat {
				delete(c.attached, id)
			}
		}
		if len(c.attached) >= keptFiles {
			return refused("Too many files are waiting in this conversation. Send the waiting files or open another conversation.")
		}
	}
	if c.folder == nil {
		if c.uploads == "" {
			return refused("Project storage is unavailable. The file could not be kept.")
		}
		folder, err := attached.Make(c.uploads)
		if err != nil {
			return refused("The file could not be kept.")
		}
		c.folder = folder
	}
	id := c.number("file")
	path := filepath.Join(c.folder.Path, id, name)
	if os.Mkdir(filepath.Dir(path), 0o700) != nil || os.WriteFile(path, body, 0o600) != nil {
		return refused("The file could not be kept.")
	}
	c.attached[id] = upload{File: File{Path: path, Name: name}, chat: c.open.page, request: request, digest: digest}
	return reply{Status: "done", File: id}
}

// plainName is a name that every file system takes, without a folder in it. A
// pasted picture has none.
func plainName(name, kind string) string {
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || strings.ContainsRune(`<>:"|?*`, r) {
			return '_'
		}
		return r
	}, strings.ToValidUTF8(name[strings.LastIndexAny(name, `/\`)+1:], "_"))
	name = strings.TrimSpace(name)
	ending := filepath.Ext(name)
	if len(ending) > 20 {
		ending = ""
	}
	if start := strings.TrimSuffix(name, ending); len(start) > 100 {
		name = strings.ToValidUTF8(start[:100], "") + ending
	}
	if strings.Trim(name, ".") != "" {
		return name
	}
	picture, is := map[string]string{"image/png": ".png", "image/jpeg": ".jpg", "image/gif": ".gif", "image/webp": ".webp"}[kind]
	if is {
		return "Picture" + picture
	}
	return "File"
}
