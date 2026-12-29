//go:build external

package web_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/web"
)

// room is where the parts of the page stand in a drawn window, in pixels.
type room struct {
	Reply    int // the height of the conversation that can be seen
	Question int // the height of the question's card
	Seen     int // how much of that can be seen
	Answers  int // how many of its answers can be pressed where they stand
	Choices  int // about work that waits, without the way to its page
	InReach  int // of these, how many can be pressed where they stand
	Tree     int // the height of the card of the tree
	TreeSeen int
	Column   int    // the height of what scrolls over the message box
	Words    string // of the whole column

	Title string // the heading of the place that was opened
	Clear bool   // nothing lies over it
	Cut   int    // choices of the place that end outside the screen
	Aside int    // how far the words of an accepted break stand from the edge of the title
	Areas int    // the frames of areas on the map
	Over  int    // of these, with a name that is wider

	Under int    // points of the heading over the conversation that the menu button covers, however far the page is scrolled
	Slid  int    // how far that can be scrolled
	Half  int    // lines of the notices that are cut through
	Card  string // the words of what waits and what ended last in Tasks

	Told    string // the line that says what went wrong with a press
	Buttons int    // those of the rows in Tasks
	Covered int    // of these, how many cannot be pressed after the page was scrolled to them
	Lies    int    // how far that line lies over what scrolls, in pixels
	Rolls   int    // how far that can be scrolled; -1 when it is not there

	Lines    int      // the lines on the map
	Smallest float64  // the height of the smallest name of a part on the map, in pixels
	AreaName float64  // and of an area
	Missed   []string // names of areas where a press hits something else
	Beside   string   // the words beside the map
	Split    []string // words there that are broken inside

	Moved int    // how far the message box went during the step
	Lands string // what a click hits then that was aimed at the message box before
}

// Reads the page as a user sees it: a part counts only where it is on the screen and
// nothing else lies over it.
const measureRoom = `(async () => {
  const wait = ms => fetch("/sleep?ms=" + ms).then(r => r.text());
  const one = s => document.querySelector(s);
  const seen = el => {
    if (!el) return 0;
    const box = one("#console-chat").getBoundingClientRect();
    let r = el.getBoundingClientRect(), top = Math.max(r.top, box.top), bottom = Math.min(r.bottom, box.bottom);
    for (let up = el.parentElement; up && up.id !== "console-chat"; up = up.parentElement) {
      if (getComputedStyle(up).display === "contents" || getComputedStyle(up).overflowY === "visible") continue;
      const u = up.getBoundingClientRect(); top = Math.max(top, u.top); bottom = Math.min(bottom, u.bottom);
    }
    let free = 0;
    for (let y = Math.ceil(top); y < bottom; y += 2) { const at = document.elementFromPoint(r.left + r.width / 3, y); if (at && (el.contains(at) || at.contains(el))) free += 2; }
    return Math.round(Math.min(free, Math.max(0, bottom - top)));
  };
  const read = () => {
    const free = b => { const r = b.getBoundingClientRect(), at = document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2); return at && b.contains(at); }, about = [...document.querySelectorAll("#console-waits .cw-work .cw-acts button:not(.quiet)")];
    const card = one("#console-attention .ca-card"), answers = [...document.querySelectorAll("#console-attention .ca-answers button")];
    return {Reply: seen(one("#console-thread .ct-viewport")), Question: Math.round(card?.getBoundingClientRect().height || 0), Seen: seen(card), Tree: Math.round(one("#console-tree .tree-card")?.getBoundingClientRect().height || 0), TreeSeen: seen(one("#console-tree .tree-card")), Column: one("#console-chat").clientHeight,
      Answers: answers.filter(free).length, Choices: about.length, InReach: about.filter(free).length,
      Words: one(".console-column").innerText};
  };
  for (let i = 0; i < 60 && !one("#console-thread .ct-list > li"); i++) await wait(100);
  await wait(800);
  // The reader is at the beginning: the end of a page that stands on its end is 0.
  const page = one("#console-chat"), menu = one(".cn-opener");
  let under = 0;
  for (let y = 0; y <= page.scrollHeight - page.clientHeight; y += 4) {
    page.scrollTop = y;
    const lead = document.createRange();
    lead.selectNodeContents(one("#console-lead"));
    let now = 0;
    for (const r of lead.getClientRects()) for (let x = r.left + 2; x < r.right; x += 4) for (let y = Math.max(1, page.getBoundingClientRect().top, r.top + 4); y < r.bottom - 4; y += 4) if (menu.contains(document.elementFromPoint(x, y))) now++;
    under = Math.max(under, now);
  }
  const slid = page.scrollHeight - page.clientHeight;
  const half = () => {
    let n = 0;
    for (const words of document.querySelectorAll("#console-told .told-words, #console-notice .told-words")) {
      const all = document.createRange(), box = words.closest("#console-told") || words;
      all.selectNodeContents(words);
      const end = Math.min(box.getBoundingClientRect().bottom, page.getBoundingClientRect().bottom);
      for (const r of all.getClientRects()) if (r.height && r.top < end - 2 && r.bottom > end + 2 && getComputedStyle(words.firstElementChild).webkitLineClamp === "none") n++;
    }
    return n;
  };
  page.scrollTop = PLACE === "end" ? 99999 : -99999;
  if (PLACE.startsWith(".")) {
    await wait(500);
    one(PLACE).click();
    await wait(500);
  } else if (PLACE && PLACE !== "end") {
    const [place, pressed] = PLACE.split(">");
    one('[data-section="' + place + '"]').click();
    await wait(1500);
    if (pressed) { [...document.querySelectorAll(".ct-lane button")].find(b => b.textContent === pressed).click(); await wait(1200); }
    const title = [...document.querySelectorAll("h1")].find(h => h.getBoundingClientRect().height > 0), all = document.createRange();
    all.selectNodeContents(title);
    const r = all.getBoundingClientRect(), points = [];
    for (let x = r.left + 2; x < r.right - 2; x += 4) for (let y = r.top + 6; y < r.bottom - 6; y += 6) points.push(document.elementFromPoint(x, y));
    const choices = [...document.querySelectorAll(".pl-choices button")].map(b => b.getBoundingClientRect()).filter(b => b.width);
    const areas = [...document.querySelectorAll(".ca-group")], right = n => n.getBoundingClientRect().right;
    for (const a of document.getAnimations()) if (Number.isFinite(a.effect.getComputedTiming().endTime)) a.finish(); // the place still slides in
    const told = one("#command-failure"), rows = [...document.querySelectorAll(".ct-lane .ct-actions button")].filter(b => b.getBoundingClientRect().height && !b.disabled);
    let scrolls = one(".ct-lane");
    while (scrolls && !(["auto", "scroll"].includes(getComputedStyle(scrolls).overflowY))) scrolls = scrolls.parentElement;
    const lies = told.hidden || !scrolls ? 0 : Math.max(0, Math.round(Math.min(scrolls.getBoundingClientRect().bottom, innerHeight) - told.getBoundingClientRect().top));
    const covered = rows.filter(b => { b.scrollIntoView({block: "nearest", behavior: "instant"}); const r = b.getBoundingClientRect(), at = document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2); return !at || !b.contains(at); }).length;
    const more = await (MORE)();
    await fetch("/measure", {method: "POST", body: JSON.stringify({...more, Rolls: scrolls ? scrolls.scrollHeight - scrolls.clientHeight : -1, Told: told.hidden ? "" : told.textContent, Buttons: rows.length, Covered: covered, Lies: lies, Aside: Math.round(Math.abs((() => { const w = document.querySelector(".tree-breaks:not(:empty)"); if (!w) return 0; const r = document.createRange(); r.selectNodeContents(w); return r.getBoundingClientRect().left - all.getBoundingClientRect().left; })())), Areas: areas.length, Over: areas.filter(g => right(g.querySelector("text")) > right(g.querySelector("rect"))).length, Title: title.textContent, Clear: points.length > 0 && points.every(n => n && (title.contains(n) || n.contains(title))), Cut: choices.filter(b => b.right > innerWidth).length, Card: [...document.querySelectorAll('.ct-lane[aria-label="Ended last"], .ct-lane[aria-label="Waits for you"]')].map(n => n.innerText).join("\n")})});
    one('.ct-lane[aria-label="Ended last"], .ct-lane[aria-label="Waits for you"]')?.scrollIntoView();
    return;
  }
  const input = one("#console-composer textarea"), aim = input.getBoundingClientRect(), x = aim.left + aim.width / 2, y = aim.top + aim.height / 2;
  if (STEP) await fetch("/step");
  await wait(1500);
  const hit = document.elementFromPoint(x, y), went = {Moved: Math.round(Math.abs(input.getBoundingClientRect().top - aim.top)), Lands: one("#console-composer").contains(hit) ? "" : hit?.textContent.slice(0, 40) || "nothing"};
  await fetch("/measure", {method: "POST", body: JSON.stringify({...read(), ...went, Under: under, Slid: slid, Half: half()})});
})();`

// phoneWide is how many pixels wide the phone is that is drawn.
var phoneWide = 390

// wideSize is the size of the wide screen that is drawn, and moreOfRoom what else is done and measured
// in a place, as a function of the page.
var wideSize, moreOfRoom = [2]string{"1440", "900"}, "async () => ({})"

// drawnIn opens the window in the browser that MARSHAL_PICTURE names, a program that is
// called with the file of the picture, the address, width, height and milliseconds. The
// pictures go into MARSHAL_PICTURES.
func drawnIn(t *testing.T, name string, needs web.Needs, kept string, phone bool, step func()) room {
	t.Helper()
	return drawnAt(t, name, needs, kept, "", phone, step)
}

// drawnAt opens a place of the page before it measures, unless place is empty. "tasks>Accept"
// also presses a button there, ".cp-who" presses what that selects, and "end" is the end of the page with the conversation.
func drawnAt(t *testing.T, name string, needs web.Needs, kept, place string, phone bool, step func()) room {
	t.Helper()
	needsBrowser(t)
	w, p := openWith(t, needs)
	if kept != "" {
		p.tell(fields{"action": "resume", "target": kept})
	}
	return drawnPage(t, name, w, place, phone, step)
}

func needsBrowser(t *testing.T) {
	t.Helper()
	if os.Getenv("MARSHAL_PICTURE") == "" {
		t.Skip("MARSHAL_PICTURE names no browser")
	}
}

// drawnPage is drawnAt for a window that is open.
func drawnPage(t *testing.T, name string, w *web.Window, place string, phone bool, step func()) room {
	t.Helper()
	link, err := w.Link()
	if err != nil {
		t.Fatal(err)
	}
	base, token, _ := strings.Cut(link, "/?")
	to, _ := url.Parse(base)
	got := make(chan room, 1)
	proxy := &httputil.ReverseProxy{FlushInterval: -1, Rewrite: func(r *httputil.ProxyRequest) {
		r.SetURL(to)
		r.Out.Host = to.Host
		r.Out.Header.Del("Accept-Encoding")
		if r.Out.Header.Get("Origin") != "" || r.Out.Method == http.MethodPost {
			r.Out.Header.Set("Origin", base)
		}
	}, ModifyResponse: func(r *http.Response) error {
		r.Header.Del("Content-Security-Policy")
		r.Header.Del("X-Frame-Options")
		if strings.HasPrefix(r.Header.Get("Content-Type"), "text/html") {
			page, err := io.ReadAll(r.Body)
			if err != nil {
				return err
			}
			page = bytes.Replace(page, []byte("</head>"), []byte(`<script>localStorage.setItem("marshal-board-theme", "dark")</script><script src="/measure.js" defer></script></head>`), 1)
			r.Body = io.NopCloser(bytes.NewReader(page))
			r.ContentLength = int64(len(page))
			r.Header.Set("Content-Length", strconv.Itoa(len(page)))
		}
		return nil
	}}
	var once sync.Once
	mux := http.NewServeMux()
	mux.Handle("/", proxy)
	mux.HandleFunc("/measure.js", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/javascript")
		_, _ = io.WriteString(w, strings.NewReplacer("STEP", strconv.FormatBool(step != nil), "MORE", moreOfRoom, "PLACE", strconv.Quote(place)).Replace(measureRoom))
	})
	mux.HandleFunc("/sleep", func(_ http.ResponseWriter, q *http.Request) {
		ms, _ := strconv.Atoi(q.FormValue("ms"))
		time.Sleep(time.Duration(ms) * time.Millisecond)
	})
	mux.HandleFunc("/step", func(http.ResponseWriter, *http.Request) { once.Do(step) })
	mux.HandleFunc("/measure", func(_ http.ResponseWriter, q *http.Request) {
		var r room
		_ = json.NewDecoder(q.Body).Decode(&r)
		select {
		case got <- r:
		default:
		}
	})
	mux.HandleFunc("/phone", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, `<body style="margin:0;background:#444"><iframe style="border:0;width:`+strconv.Itoa(phoneWide)+`px;height:844px" src="/?`+token+`"></iframe>`)
	})
	server := httptest.NewServer(mux)
	t.Cleanup(func() { server.CloseClientConnections(); server.Close() })
	address, width, height := server.URL+"/?"+token, wideSize[0], wideSize[1]
	if phone {
		address, width, height = server.URL+"/phone", "500", "944"
	}
	out := filepath.Join(os.Getenv("MARSHAL_PICTURES"), name+".png")
	if os.Getenv("MARSHAL_PICTURES") == "" {
		out = filepath.Join(t.TempDir(), name+".png")
	}
	if err := exec.Command(os.Getenv("MARSHAL_PICTURE"), out, address, width, height, "9000").Run(); err != nil {
		t.Logf("the picture: %v", err)
	}
	select {
	case r := <-got:
		t.Logf("%s: reply %d, question %d of %d, answers %d, column %d", name, r.Reply, r.Seen, r.Question, r.Answers, r.Column)
		return r
	case <-time.After(time.Second):
		t.Fatal("the page was not measured")
		return room{}
	}
}

// TestReplyHasRoom measures the page in a browser: whatever stands around the conversation,
// at least a third of what is over the message box is the reply's, and a question that waits
// can be seen whole with every answer, with some of the reply over it.
func TestReplyHasRoom(t *testing.T) {
	for _, phone := range []bool{false, true} {
		size := map[bool]string{false: "wide", true: "phone"}[phone]
		t.Run("reply/"+size, func(t *testing.T) {
			if r := drawnIn(t, "reply-"+size, talkedWithBoth(), "kept-1", phone, nil); r.Reply < r.Column/3 {
				t.Errorf("the reply has %d of %d pixels", r.Reply, r.Column)
			}
		})
		t.Run("tree/"+size, func(t *testing.T) { // the question about the tree, without another one
			needs, _, _ := workerWanted()
			if r := drawnIn(t, "tree-"+size, needs, "kept-1", phone, nil); r.Reply < r.Column/4 || r.Tree == 0 || r.TreeSeen < r.Tree-4 {
				t.Errorf("the reply has %d of %d pixels, and %d of %d of the question about the tree can be seen", r.Reply, r.Column, r.TreeSeen, r.Tree)
			}
		})
		t.Run("work/"+size, func(t *testing.T) { // only the work that waits for a connection
			needs, _, _ := workerWanted()
			needs.Tree = web.TreeNeeds{}
			if r := drawnIn(t, "work-"+size, needs, "kept-1", phone, nil); r.Reply < r.Column/4 {
				t.Errorf("the reply has %d of %d pixels", r.Reply, r.Column)
			}
		})
		for _, stays := range []bool{false, true} { // work that was sent back, without a break and with one
			name := map[bool]string{false: "repair-", true: "broken-"}[stays] + size
			t.Run(name, func(t *testing.T) {
				needs := talkedWithBoth()
				run := orderedImport
				run.Why = "Marshal sent this work back once: src/basket/index.js, line 1 points sideways to goods. That is not in the work any more. If you ordered it, send the work back and say so."
				if stays {
					const finding = "src/basket/index.js, line 2: basket points sideways to orders. Only the root may use orders. Write what basket needs in basket."
					run.Tree = &web.TreeCheck{Refused: true, First: finding, Findings: []web.TreeFinding{{Text: finding}}}
				}
				events := func() <-chan web.WorkEvent { return nil }
				needs.Work.Runs = func() ([]web.Run, error) { return []web.Run{run}, nil }
				needs.Work.Accept = func(context.Context, string, string, string) (web.Delivery, error) { return web.Delivery{}, nil }
				needs.Work.Decline = func(context.Context, string, string) (web.Delivery, error) { return web.Delivery{}, nil }
				needs.Work.GoOn = func(context.Context, string, string, web.WorkWith) <-chan web.WorkEvent { return events() }
				needs.Work.FixTree = func(context.Context, string, string, string) <-chan web.WorkEvent { return events() }
				r := drawnIn(t, name, needs, "kept-1", phone, nil)
				t.Logf("%d of %d choices about the work in reach", r.InReach, r.Choices)
				if r.Reply < r.Column/4 {
					t.Errorf("the reply has %d of %d pixels", r.Reply, r.Column)
				}
				if r.Choices != 3 || !phone && r.InReach != 3 {
					t.Errorf("%d of %d choices can be pressed where they stand", r.InReach, r.Choices)
				}
			})
		}
		for _, comes := range []string{"stands", "comes"} {
			t.Run("question "+comes+"/"+size, func(t *testing.T) {
				needs, events, question := workerWanted()
				ask := func() { events <- web.Event{Kind: web.Asked, Question: question} }
				step := ask
				if comes == "stands" {
					ask()
					step = nil
				}
				r := drawnIn(t, "question-"+comes+"-"+size, needs, "kept-1", phone, step)
				if r.Question == 0 || r.Seen < r.Question-4 || r.Answers != 3 {
					t.Errorf("%d of %d pixels of the question can be seen, and %d answers", r.Seen, r.Question, r.Answers)
				}
				if r.Reply < r.Column/5 {
					t.Errorf("beside the question the reply has %d of %d pixels", r.Reply, r.Column)
				}
			})
		}
	}
}

// TestPlacesOnAPhone opens every place whose title or choices a small screen has cut: the title
// stands clear of the menu button, and every choice of an engine with many models can be seen.
func TestPlacesOnAPhone(t *testing.T) {
	for _, place := range []string{"tasks", "reviews", "limits", "logs", "host", "architecture"} {
		t.Run(place, func(t *testing.T) {
			needs := talkedWithBoth()
			engines := needs.Conversation.Engines
			needs.Conversation.Engines = func(ctx context.Context) ([]web.Engine, error) {
				all, err := engines(ctx)
				for i := range all {
					for _, more := range []string{"6.3 Astra", "6.2 Astra", "6.2 Sol", "6.1 Terra", "6.1 Sol", "6 Luna"} {
						all[i].Models = append(all[i].Models, web.Model{ID: more, Name: more})
					}
				}
				return all, err
			}
			never := func() <-chan web.WorkEvent { return make(chan web.WorkEvent) }
			needs.Work.Plan = func(context.Context, string, []web.WorkFile, web.WorkWith) <-chan web.WorkEvent { return never() }
			needs.Work.Build = func(context.Context, web.Task, web.WorkWith) <-chan web.WorkEvent { return never() }
			needs.Work.Review = func(context.Context, string, web.WorkWith) <-chan web.WorkEvent { return never() }
			r := drawnAt(t, place+"-phone", needs, "kept-1", place, true, nil)
			t.Logf("%q clear %v, %d choices cut", r.Title, r.Clear, r.Cut)
			if !r.Clear || r.Cut > 0 {
				t.Errorf("something lies over the title %q, or %d choices end outside the screen", r.Title, r.Cut)
			}
		})
	}
}

// TestAreaNamesDrawn measures the names of the areas in a browser, whose letters the page only guesses.
func TestAreaNamesDrawn(t *testing.T) {
	needs := talkedWithBoth()
	names := []string{"Support and delivery (build-release, packaging, platform, telemetry, tests)", "What the user sees and uses (cli, docs, output)"}
	needs.Map = web.MapNeeds{Show: func(web.MapLook) (web.Drawing, error) {
		return web.Drawing{Revision: 1, Digest: "d", Accepted: true, Parts: []web.MapBox{{ID: "a", Name: "Package registries"}, {ID: "b", Name: "Command-line entry"}, {ID: "c", Name: "Metrics export"}, {ID: "d", Name: "Logs"}},
			Lines: []web.MapLine{{ID: "l1", From: "a", To: "b"}, {ID: "l2", From: "b", To: "c"}, {ID: "l3", From: "c", To: "d"}},
			Areas: []web.MapArea{{ID: "x", Name: names[0], Parts: []string{"a", "c"}}, {ID: "y", Name: names[1], Parts: []string{"b", "d"}}}}, nil
	}}
	if r := drawnAt(t, "areas-wide", needs, "kept-1", "architecture", false, nil); r.Areas != 4 || r.Over > 0 {
		t.Errorf("%d of %d names leave their frame", r.Over, r.Areas)
	}
}

// TestAcceptedBreakInLine: the words of an accepted break begin where the title of the page does.
func TestAcceptedBreakInLine(t *testing.T) {
	needs := talkedWithBoth()
	const finding = "src/basket/index.js, line 2: basket points sideways to goods. Only the root may use goods. Write what basket needs in basket."
	run := orderedImport
	run.State, run.Tree = web.RunAccepted, &web.TreeCheck{Refused: true, First: finding}
	needs.Work.Runs = func() ([]web.Run, error) { return []web.Run{run}, nil }
	needs.Map = web.MapNeeds{Show: func(web.MapLook) (web.Drawing, error) {
		return web.Drawing{Revision: 1, Digest: "d", Accepted: true, Parts: []web.MapBox{{ID: "a", Name: "Shop"}}}, nil
	}}
	if r := drawnAt(t, "break-wide", needs, "kept-1", "architecture", false, nil); r.Aside > 2 {
		t.Errorf("they stand %d pixels aside", r.Aside)
	}
}

// questionOnAPhone is a question of an engine under a long notice, while the tree and a map wait as well.
func questionOnAPhone() web.Needs {
	needs, events, _ := workerWanted()
	needs.Conversation.Told = nil
	needs.Conversation.News = func(context.Context) <-chan string {
		all := make(chan string, 1)
		all <- "Marshal will not send this fact again, but it cannot take back what it already sent to a provider. It may have been said in other words too, so engines are not told anything that was said before now. You still see all your conversations."
		return all
	}
	events <- web.Event{Kind: web.Asked, Question: web.Question{ID: "q", Text: "Claude Code wants to change notes/today.md:\n+ hello", Choices: []web.Choice{{ID: "y", Label: "Yes"}, {ID: "n", Label: "No", No: true}}}}
	return needs
}

// TestNothingLiesOverTheHeading: however far the page is scrolled on a phone, the menu button
// covers no letter of the heading, and no line of a notice is cut through.
func TestNothingLiesOverTheHeading(t *testing.T) {
	r := drawnAt(t, "scrolled-phone", questionOnAPhone(), "kept-1", "end", true, nil)
	t.Logf("scrolls by %d, %d points under the button", r.Slid, r.Under)
	if r.Slid < 20 || r.Under > 0 {
		t.Errorf("the menu button covers %d points of the heading, and the page scrolls by %d", r.Under, r.Slid)
	}
	needs, events, question := workerWanted()
	events <- web.Event{Kind: web.Asked, Question: question}
	if r := drawnIn(t, "notice-phone", needs, "kept-1", true, nil); r.Half > 0 {
		t.Errorf("%d lines of the notice are cut through", r.Half)
	}
}

// TestCardsBeforeAnAccept draws what stands in Tasks where the user decides about a connection.
func TestCardsBeforeAnAccept(t *testing.T) {
	for _, phone := range []bool{false, true} {
		size := map[bool]string{false: "wide", true: "phone"}[phone]
		for name, c := range map[string]struct {
			needs func() web.Needs
			place string
			says  string
			never string
		}{
			"connected": {func() web.Needs { var run kept[web.Run]; run.set(giftWrap); return giftWrapConnected(&run) }, "tasks", "fails in web/web.go", "2 files"},
			"again":     {badgeAgain, "tasks", "Connect the branch", "Connection · done"},
			"own":       {ownInTheWay, "tasks>Accept", "Choose what becomes of them", "Nothing was merged because"},
		} {
			t.Run(name+"/"+size, func(t *testing.T) {
				r := drawnAt(t, name+"-"+size, c.needs(), "kept-1", c.place, phone, nil)
				if !strings.Contains(r.Card, c.says) || strings.Contains(r.Card, c.never) {
					t.Errorf("the card says %s", r.Card)
				}
			})
		}
	}
}
