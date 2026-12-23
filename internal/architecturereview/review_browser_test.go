package architecturereview

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestReviewPageRendersInHeadlessChromium serves the real page and confirms a
// browser renders the diagram, makes a part focusable, and paints the chosen
// builder badge. It needs a Chromium binary; CI has none, so it skips unless
// MARSHAL_BROWSER_CHECK names one. The picker needs a click, so this only
// checks the rendered diagram and badge.
func TestReviewPageRendersInHeadlessChromium(t *testing.T) {
	path := os.Getenv("MARSHAL_BROWSER_CHECK")
	if path == "" {
		t.Skip("set MARSHAL_BROWSER_CHECK to a Chromium path to run the headless render check")
	}
	builders := func(context.Context) []BuilderOption {
		return []BuilderOption{
			{ID: "claude", Glyph: "✳", Available: true, Limit: "5h 62% left · resets 14:05"},
			{ID: "codex", Glyph: "⬡", Available: false, Reason: "not installed"},
			{ID: "agy", Glyph: "◆", Available: true},
			{ID: "opencode", Glyph: "●", Available: true},
		}
	}
	r := builderReview(t, filepath.Join(t.TempDir(), "state"), builders, nil)
	if err := applyFixture(t, r, builderRequest(t, r, "capture", "claude")); err != nil {
		t.Fatal(err)
	}
	token := "fixture-token-with-more-than-sixteen-characters"
	srv := httptest.NewServer(r.Handler(token))
	defer srv.Close()

	cmd := exec.Command(path, "--headless=new", "--disable-gpu", "--virtual-time-budget=4000", "--dump-dom", srv.URL+"/?token="+token)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("chromium dump failed: %v\n%s", err, out)
	}
	dom := string(out)
	for _, want := range []string{`data-id="capture"`, `tabindex="0"`, "✳ claude", "rev 1 · proposed"} {
		if !strings.Contains(dom, want) {
			t.Errorf("dumped DOM does not contain %q\n%s", want, dom)
		}
	}
}

// The token is required for access. The layout query is optional.
func TestRoomyReviewInHeadlessChromium(t *testing.T) {
	browser := os.Getenv("MARSHAL_BROWSER_CHECK")
	if browser == "" {
		t.Skip("set MARSHAL_BROWSER_CHECK to run the browser check")
	}
	for _, tc := range []struct {
		name, query string
		fail        bool
	}{
		{name: "default"},
		{name: "renderer failure", query: "&layout=roomy", fail: true},
		{name: "explicit roomy", query: "&layout=roomy"},
		{name: "explicit classic", query: "&layout=classic"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := builderReview(t, filepath.Join(t.TempDir(), "state"), nil, nil)
			token := "fixture-token-with-more-than-sixteen-characters"
			handler := r.Handler(token)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
				if tc.fail && q.URL.Path == "/api/roomy" {
					http.Error(w, "renderer unavailable", http.StatusServiceUnavailable)
					return
				}
				if q.URL.Path != "/" {
					handler.ServeHTTP(w, q)
					return
				}
				recorder := httptest.NewRecorder()
				handler.ServeHTTP(recorder, q)
				for k, values := range recorder.Header() {
					for _, value := range values {
						w.Header().Add(k, value)
					}
				}
				io.WriteString(w, recorder.Body.String()+`<script>
const realFetch=fetch;
globalThis.fetch=async (...args)=>{
 if(args[0]==='/api/roomy'){
  document.body.dataset.roomyRequested='true';
  document.body.dataset.waitedForRoomy=String($('diagram').hasAttribute('hidden')&&!$('diagram').childElementCount);
 }
 return realFetch(...args);
};
const probe=setInterval(()=>{
 const n=$('roomy-node-capture'),svg=$('roomy-svg'),host=$('roomy-canvas'),diagram=$('diagram');
 if(!n&&!diagram.querySelector('[data-id="capture"]'))return;
 clearInterval(probe);
 const result=document.body.dataset;
 result.classicVisible=String(getComputedStyle(diagram).display!=='none');
 result.roomyVisible=String(!host.hidden&&!!svg);
 result.messageVisible=String(getComputedStyle($('message')).display!=='none'&&$('message').classList.contains('error'));
 if(!n)return;
 n.dispatchEvent(new MouseEvent('click',{bubbles:true}));
 result.roomySelected=String(!$('editor').hidden&&target.id==='capture');
 $('close').click();
 const edge=$('roomy-edge-counts');
 edge.dispatchEvent(new KeyboardEvent('keydown',{key:' ',bubbles:true,cancelable:true}));
 result.roomyKeyboard=String(target.kind==='connection'&&target.id==='counts'&&edge.tabIndex===0);
 $('help-open').click();
 result.roomyLegend=String(!!$('legend-current').textContent&&getComputedStyle($('change-legend')).display!=='none');
 result.roomyNatural=String(Math.abs(svg.getBoundingClientRect().width-Number(svg.getAttribute('width')))<1);
 result.roomyScroll=String(host.scrollHeight>host.clientHeight&&host.scrollWidth>host.clientWidth);
},50);
</script>`)
			}))
			defer srv.Close()
			cmd := exec.Command(browser, "--headless=new", "--disable-gpu", "--disable-background-networking", "--window-size=320,300", "--virtual-time-budget=4000", "--dump-dom", srv.URL+"/?token="+token+tc.query)
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("browser failed: %v\n%s", err, out)
			}
			dom := string(out)
			want := []string{`data-classic-visible="true"`, `data-roomy-visible="false"`}
			switch {
			case tc.fail:
				want = append(want, `data-roomy-requested="true"`, `data-waited-for-roomy="true"`, `data-message-visible="true"`, `id="message" role="status" class="error">Could not load the roomy layout. Showing the classic layout.</div>`)
			case tc.query != "&layout=roomy":
				want = append(want, `data-message-visible="false"`)
				if strings.Contains(dom, `data-roomy-requested="true"`) {
					t.Error("classic requested the roomy drawing")
				}
			default:
				want = []string{`id="roomy-svg"`, `id="roomy-node-capture"`, `data-waited-for-roomy="true"`, `data-classic-visible="false"`, `data-roomy-visible="true"`, `data-message-visible="false"`, `data-roomy-selected="true"`, `data-roomy-keyboard="true"`, `data-roomy-legend="true"`, `data-roomy-natural="true"`, `data-roomy-scroll="true"`}
			}
			for _, value := range want {
				if !strings.Contains(dom, value) {
					t.Errorf("browser drawing missing %q", value)
				}
			}
		})
	}
}

func TestReviewFitsReadableMapInBrowser(t *testing.T) {
	browser := os.Getenv("MARSHAL_BROWSER_CHECK")
	if browser == "" {
		t.Skip("set MARSHAL_BROWSER_CHECK to run the browser check")
	}
	proposal := json.RawMessage(`{"title":"Signing library","purpose":"Sign tokens","summary":"Review draft","components":[
	{"id":"tooling","name":"Build and QA tooling","responsibility":"Build packages","technology":"Python","files":[],"evidence":[]},
	{"id":"tests","name":"Test suite","responsibility":"Exercise public interfaces","technology":"Python","files":[],"evidence":[]},
	{"id":"docs","name":"Documentation site","responsibility":"Describe the API","technology":"Sphinx","files":[],"evidence":[]},
	{"id":"library","name":"Signing library package","responsibility":"Sign and verify","technology":"Python","files":[],"evidence":[]},
	{"id":"stdlib","name":"Python standard library (external)","responsibility":"Provide cryptography","technology":"Python","files":[],"evidence":[]},
	{"id":"errors","name":"Public error types","responsibility":"Report input issues","technology":"Python","files":[],"evidence":[]}],"connections":[
	{"id":"run","source":"tooling","target":"tests","label":"Test command","protocol":"Process"},
	{"id":"supported","source":"tooling","target":"docs","label":"Documented versions","protocol":"Files"},
	{"id":"api","source":"tests","target":"library","label":"Test cases","protocol":"Call"},
	{"id":"samples","source":"docs","target":"library","label":"Examples","protocol":"Call"},
	{"id":"hash","source":"library","target":"stdlib","label":"Signing","protocol":"Call"}],"constraints":[],"assumptions":[],"workers":[]}`)
	layouts, err := GenericLayouts(proposal)
	if err != nil {
		t.Fatal(err)
	}
	var boardOrigin string
	r, err := New(Config{
		Context: t.Context(), Project: "fixture", ArchitectureID: "fixture",
		StateDir: filepath.Join(t.TempDir(), "state"), Proposal: proposal, Layouts: layouts,
		FrameAncestors: func() []string { return []string{boardOrigin} },
	})
	if err != nil {
		t.Fatal(err)
	}
	const token = "fixture-token-with-more-than-sixteen-characters"
	handler := r.Handler(token)
	review := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if q.URL.Path != "/" {
			handler.ServeHTTP(w, q)
			return
		}
		handler.ServeHTTP(w, q)
		io.WriteString(w, `<script>
function probeMap() {
 const nodes=[...$('diagram').querySelectorAll('.node rect.box')];
 if(nodes.length!==6||useRoomy())return false;
 const pane=$('canvas').getBoundingClientRect();
 const fitted=nodes.every(node=>{
  const box=node.getBoundingClientRect();
  // On a phone a readable map may be taller than the drawing, which ends above
  // the zoom strip: it is then reached by panning, so only its width must fit.
  const tall=pane.width<=700&&cam?.s>=0.75-0.001;
  return box.left>=pane.left&&box.top>=pane.top&&box.right<=pane.right&&(tall||box.bottom<=pane.bottom);
 });
 const sizes=[...$('diagram').querySelectorAll('.node .name')].map(label=>parseFloat(getComputedStyle(label).fontSize)*label.getScreenCTM().a);
 result.geometry=[pane.width,pane.height,fitted,cam?.s,$('diagram').getAttribute('viewBox'),...sizes].join(',');
 return fitted&&sizes.every(size=>size>=12-0.01);
}
const result={};
let phase=0;
const interval=setInterval(()=>{
 if(phase===0&&state&&!state.pending&&($('diagram').querySelector('.node')||$('roomy-svg'))){
  result.readableInitial=probeMap();
  result.light=getComputedStyle($('canvas')).backgroundColor==='rgb(246, 247, 249)';
  $('layout-mode').click();
  phase=1;
 }else if(phase===1&&$('roomy-svg')){
  result.roomyLight=getComputedStyle($('roomy-svg').querySelector(':scope > rect')).fill==='rgb(246, 247, 249)';
  parent.postMessage({switchToDark:true},'*');
  phase=2;
 }else if(phase===2&&document.documentElement.dataset.theme==='dark'){
  result.dark=getComputedStyle($('canvas')).backgroundColor==='rgb(13, 16, 22)';
  $('fit').click();
  phase=3;
 }else if(phase===3){
  result.readableFit=probeMap();
  parent.postMessage({result},'*');
  clearInterval(interval);
 }
},100);
</script>`)
	}))
	defer review.Close()
	board := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		width, height := 1036, 760
		if q.URL.Path == "/mobile" {
			width, height = 340, 690
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, `<!doctype html><body><script>
const review=document.createElement('iframe'),origin=%q;
review.width=%d;review.height=%d;
review.sandbox='allow-scripts allow-same-origin';
review.onload=()=>review.contentWindow.postMessage({type:'marshal-board-theme',theme:'light'},origin);
addEventListener('message',event=>{
 if(event.source!==review.contentWindow||event.origin!==origin)return;
 if(event.data.switchToDark)review.contentWindow.postMessage({type:'marshal-board-theme',theme:'dark'},origin);
 for(const [key,value] of Object.entries(event.data.result||{}))document.body.dataset[key]=value;
});
review.src=origin+'/?token=%s';
document.body.append(review);
</script>`, review.URL, width, height, token)
	}))
	defer board.Close()
	boardOrigin = board.URL
	for _, screen := range []string{"desktop", "mobile"} {
		t.Run(screen, func(t *testing.T) {
			cmd := exec.Command(browser, "--headless=new", "--disable-gpu", "--disable-background-networking", "--user-data-dir="+t.TempDir(), "--force-prefers-reduced-motion", "--window-size=1440,900", "--virtual-time-budget=5000", "--dump-dom", board.URL+"/"+screen)
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("browser failed: %v\n%.500s", err, out)
			}
			for _, want := range []string{`data-readable-initial="true"`, `data-readable-fit="true"`, `data-light="true"`, `data-roomy-light="true"`, `data-dark="true"`} {
				if !strings.Contains(string(out), want) {
					_, body, _ := strings.Cut(string(out), "<body")
					t.Errorf("review missing %s. Body starts with %.450s", want, body)
				}
			}
		})
	}
}

// The native button must be focusable and have an accessible name once the
// proposal is ready for acceptance.
func TestAcceptArchitectureIsFocusableInChromium(t *testing.T) {
	browser := os.Getenv("MARSHAL_BROWSER_CHECK")
	if browser == "" {
		t.Skip("set MARSHAL_BROWSER_CHECK to run the browser check")
	}
	r := builderReview(t, filepath.Join(t.TempDir(), "state"), nil, nil)
	token := "fixture-token-with-more-than-sixteen-characters"
	handler := r.Handler(token)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path != "/" {
			handler.ServeHTTP(w, req)
			return
		}
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, req)
		for k, values := range recorder.Header() {
			w.Header()[k] = values
		}
		io.WriteString(w, recorder.Body.String()+`<script>
const check = setInterval(() => {
 const button = document.querySelector('button#approve');
 if (!state || !button || button.disabled) return;
 clearInterval(check);
 button.focus();
 document.body.dataset.acceptFocusable = String(
  document.activeElement === button && button.tabIndex === 0 &&
  button.textContent.trim() === 'Accept architecture'
 );
}, 50);
</script>`)
	}))
	defer srv.Close()
	cmd := exec.Command(browser, "--headless=new", "--disable-gpu", "--virtual-time-budget=4000", "--dump-dom", srv.URL+"/?token="+token)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("browser failed: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), `data-accept-focusable="true"`) {
		t.Fatal("Accept architecture did not become an enabled, named, focusable button")
	}
}

func TestSmallReviewLayoutInHeadlessChromium(t *testing.T) {
	browser := os.Getenv("MARSHAL_BROWSER_CHECK")
	if browser == "" {
		t.Skip("set MARSHAL_BROWSER_CHECK to run the browser check")
	}
	// The 390 px phone width is an iframe inside a wider window (headless
	// Chrome will not open a window under 500 px), so the review must be
	// allowed to be framed by the fixture page's own origin.
	view, err := GenericLayouts(proposalFixture())
	if err != nil {
		t.Fatal(err)
	}
	var self string
	r, err := New(Config{Context: t.Context(), Project: "fixture", ArchitectureID: "architecture-fixture", StateDir: filepath.Join(t.TempDir(), "state"), Proposal: proposalFixture(), Layouts: view,
		FrameAncestors: func() []string { return []string{self} }})
	if err != nil {
		t.Fatal(err)
	}
	const token = "fixture-token-with-more-than-sixteen-characters"
	handler := r.Handler(token)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if q.URL.Path == "/layout-fixture" {
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprintf(w, `<!doctype html><iframe id="review" src="/?token=%s" width="390" height="820"></iframe>
<script>addEventListener('message',event=>{
 if(event.source===document.querySelector('iframe').contentWindow&&event.origin===location.origin&&event.data.layout){
  Object.assign(document.body.dataset,event.data.layout);
 }
});</script>`, token)
			return
		}
		handler.ServeHTTP(w, q)
		if q.URL.Path != "/" {
			return
		}
		io.WriteString(w, `<script>
const probe=setInterval(()=>{
 const box=$('diagram').querySelector('.node rect.box');
 if(!box||!cam)return;
 clearInterval(probe);
 const rect=el=>el.getBoundingClientRect(), pane=rect($('canvas'));
 const rows=[...$('diagram').querySelectorAll('.node rect.box')].map(rect);
 const spread=Math.max(...rows.map(r=>r.bottom))-Math.min(...rows.map(r=>r.top));
 const result={mobileWidth:String(innerWidth===390)};
 result.sheetsClosed=String($('help-panel').hidden&&$('more-panel').hidden);
 result.compact=String(pane.height<=Math.max(360,spread+160)&&cam.s<=1.25);
 openElement('component','capture');
 const title=$('target-title');
 title.textContent='Packet capture and normalization for the host traffic interface';
 const heading=document.querySelector('#editor h3:not([hidden])');
 result.titleClear=String(rect(title).bottom<=rect($('editor-body')).top&&
   (!heading||rect(title).bottom<=rect(heading).top||rect(heading).bottom<=rect($('editor-body')).top));
 parent.postMessage({layout:result},location.origin);
},50);
</script>`)
	}))
	defer srv.Close()
	self = srv.URL
	cmd := exec.Command(browser, "--headless=new", "--disable-gpu", "--disable-background-networking",
		"--window-size=500,900", "--virtual-time-budget=3500", "--dump-dom", srv.URL+"/layout-fixture")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("browser failed: %v", err)
	}
	for _, key := range []string{"mobile-width", "sheets-closed", "compact", "title-clear"} {
		if !strings.Contains(string(out), "data-"+key+`="true"`) {
			t.Errorf("%s failed", key)
		}
	}
}

// A nine-part project fills the width at 1440x900 with a balanced grid, the
// request form stays inside the visible panel, and at 390 wide the zoom bar
// never covers the map. Set MARSHAL_SHOT_DIR to also save screenshots.
func TestReviewFormAndLayoutInChromium(t *testing.T) {
	browser := os.Getenv("MARSHAL_BROWSER_CHECK")
	if browser == "" {
		t.Skip("set MARSHAL_BROWSER_CHECK to run the browser check")
	}
	names := []string{"api", "urlsafe", "timed", "ser", "signer", "enc", "exc", "docs", "tooling"}
	comps := []string{}
	for _, id := range names {
		comps = append(comps, fmt.Sprintf(`{"id":%q,"name":"Part %s long name","responsibility":"Does %s","technology":"Python","files":[],"evidence":[]}`, id, id, id))
	}
	conns := []string{}
	for i := 0; i+1 < len(names); i++ {
		conns = append(conns, fmt.Sprintf(`{"id":"c%d","source":%q,"target":%q,"label":"uses","protocol":"Call"}`, i, names[i], names[i+1]))
	}
	conns = append(conns, `{"id":"skip","source":"api","target":"enc","label":"imports","protocol":"Call"}`, `{"id":"skip2","source":"tooling","target":"api","label":"builds","protocol":"Call"}`)
	proposal := json.RawMessage(`{"title":"Signing","purpose":"Sign","summary":"Draft","components":[` + strings.Join(comps, ",") + `],"connections":[` + strings.Join(conns, ",") + `],"constraints":[],"assumptions":[],"workers":[]}`)
	layouts, err := GenericLayouts(proposal)
	if err != nil {
		t.Fatal(err)
	}
	var self string
	r, err := New(Config{Context: t.Context(), Project: "fixture", ArchitectureID: "fixture", StateDir: filepath.Join(t.TempDir(), "state"), Proposal: proposal, Layouts: layouts,
		FrameAncestors: func() []string { return []string{self} }})
	if err != nil {
		t.Fatal(err)
	}
	const token = "fixture-token-with-more-than-sixteen-characters"
	handler := r.Handler(token)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if q.URL.Path == "/frame" {
			fmt.Fprintf(w, `<!doctype html><body style="margin:0"><iframe width="390" height="844" style="border:0" src="/?token=%s&layout=classic&closed=%s"></iframe>`, token, q.URL.Query().Get("closed"))
			return
		}
		handler.ServeHTTP(w, q)
		if q.URL.Path != "/" {
			return
		}
		io.WriteString(w, fmt.Sprintf("<script>const CLOSED=%v;</script>", q.URL.Query().Get("closed") == "1"))
		io.WriteString(w, `<script>
const out=(k,v)=>{document.body.dataset[k]=String(v);};
const probe=setInterval(()=>{
 const boxes=[...$('diagram').querySelectorAll('.node rect.box')];
 if(boxes.length!==9||!cam)return;
 clearInterval(probe);
 setTimeout(()=>{
 const rects=boxes.map(b=>b.getBoundingClientRect()),pane=$('canvas').getBoundingClientRect(),zoom=$('zoom').getBoundingClientRect();
 out('columns',new Set(rects.map(x=>Math.round(x.left/10))).size);
 out('inside',rects.every(x=>x.left>=pane.left-1&&x.right<=pane.right+1&&x.top>=pane.top-1&&x.bottom<=pane.bottom+1));
 // The zoom bar covers nothing when it lies outside the drawing element
 // (the strip under the map on a phone) or clear of every box.
 const drawing=$('diagram').getBoundingClientRect();
 out('zoomClear',zoom.top>=drawing.bottom-1||rects.every(x=>x.right<=zoom.left||x.left>=zoom.right||x.bottom<=zoom.top||x.top>=zoom.bottom));
 out('wide',Math.max(...rects.map(x=>x.right))-Math.min(...rects.map(x=>x.left))>pane.width*0.45||innerWidth<500);
 openElement('component','ser');
 setTimeout(()=>{
  const form=$('request-type').getBoundingClientRect(),text=$('request-text').getBoundingClientRect(),ed=$('editor').getBoundingClientRect(),sub=$('submit').getBoundingClientRect();
  out('formVisible',form.top>=ed.top&&text.bottom<=ed.bottom+1&&sub.bottom<=innerHeight&&form.bottom<=innerHeight);
  out('options',[...$('request-type').options].map(o=>o.textContent+'='+o.value).join('|'));
  out('about',$('request-about').textContent);
  // Nothing is named missing before the owner pressed Submit (issue #559).
  out('hintBefore',$('submit-hint').hidden+':'+$('submit-hint').textContent);
  out('count',$('request-count').textContent);
  out('formTop',$('request-form').scrollTop===0&&$('editor-body').scrollTop===0);
  $('request-form').scrollTop=9999;$('submit').click();
  out('hint',$('submit-hint').textContent);
  const sel=$('request-type').getBoundingClientRect(),rf=$('request-form').getBoundingClientRect();
  out('hintScrolls',document.activeElement===$('request-type')&&sel.top>=rf.top-1&&sel.bottom<=rf.bottom+1);
  // Choosing a type removes the hint at once, before any typing or Submit.
  $('request-type').value='comment';$('request-type').dispatchEvent(new Event('change'));
  out('hintAfterType',$('submit-hint').hidden+':'+$('submit-hint').textContent+':'+$('form-error').hidden);
  out('done','yes');
  if(CLOSED){closeEditor();setTimeout(()=>fit(true),50);}
 },100);
 },300);
},50);
</script>`)
	}))
	defer srv.Close()
	self = srv.URL
	shots := os.Getenv("MARSHAL_SHOT_DIR")
	for _, size := range []string{"1440,900", "390,844"} {
		t.Run(size, func(t *testing.T) {
			args := []string{"--headless=new", "--disable-gpu", "--disable-background-networking", "--user-data-dir=" + t.TempDir(), "--force-prefers-reduced-motion", "--window-size=" + size, "--virtual-time-budget=5000"}
			out, err := exec.Command(browser, append(args, "--dump-dom", srv.URL+"/?token="+token+"&layout=classic")...).CombinedOutput()
			if err != nil {
				t.Fatalf("browser failed: %v", err)
			}
			dom := string(out)
			narrow := size == "390,844"
			for _, want := range []string{`data-done="yes"`, `data-inside="true"`, `data-zoom-clear="true"`, `data-form-visible="true"`, `data-form-top="true"`, `data-hint-scrolls="true"`, `data-wide="true"`,
				`data-options="Choose…=|Comment=comment|Change request=change"`, `data-about="Request about: Part ser long name"`, `data-hint="Choose Comment or Change request first."`,
				`data-hint-before="true:"`, `data-hint-after-type="true::true"`, `data-count="0 / 5000 characters"`} {
				if !strings.Contains(dom, want) {
					_, body, _ := strings.Cut(dom, "<body")
					t.Errorf("missing %s in %.600s", want, body)
				}
			}
			if !narrow && strings.Contains(dom, `data-columns="1"`) {
				t.Error("the 1440 map is a single column")
			}
			if shots != "" {
				_ = os.MkdirAll(shots, 0o755)
				name := filepath.Join(shots, "review-"+strings.Replace(size, ",", "x", 1)+".png")
				if out, err := exec.Command(browser, append(args, "--screenshot="+name, srv.URL+"/?token="+token+"&layout=classic")...).CombinedOutput(); err != nil {
					t.Fatalf("screenshot: %v %s", err, out)
				}
				if narrow {
					for _, closed := range []string{"0", "1"} {
						frame := append([]string{}, args...)
						frame[len(frame)-2] = "--window-size=390,844"
						name := filepath.Join(shots, "review-390x844-frame-closed"+closed+".png")
						if out, err := exec.Command(browser, append(frame, "--screenshot="+name, srv.URL+"/frame?closed="+closed)...).CombinedOutput(); err != nil {
							t.Fatalf("screenshot: %v %s", err, out)
						}
					}
				}
				name = strings.Replace(name, ".png", "-map.png", 1)
				if out, err := exec.Command(browser, append(args, "--screenshot="+name, srv.URL+"/?token="+token+"&layout=classic&closed=1")...).CombinedOutput(); err != nil {
					t.Fatalf("screenshot: %v %s", err, out)
				}
			}
		})
	}
}

// A withdrawn revision's page names the withdrawal where the revision is
// shown and has no Accept button, on its first load.
func TestWithdrawnRevisionPageInChromium(t *testing.T) {
	browser := os.Getenv("MARSHAL_BROWSER_CHECK")
	if browser == "" {
		t.Skip("set MARSHAL_BROWSER_CHECK to run the browser check")
	}
	const note = "Revision 2 was withdrawn when its run was closed. The next goal drafts a new one."
	r := builderReview(t, filepath.Join(t.TempDir(), "state"), nil, nil)
	r.config.Withdrawn = func(string, int64, string) string { return note }
	architecture := r.state["architecture"].(map[string]any)
	architecture["source_contract"] = map[string]any{"id": "monitor", "revision": 2, "digest": "d2"}
	token := "fixture-token-with-more-than-sixteen-characters"
	handler := r.Handler(token)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path != "/" {
			handler.ServeHTTP(w, req)
			return
		}
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, req)
		for k, values := range recorder.Header() {
			w.Header()[k] = values
		}
		io.WriteString(w, recorder.Body.String()+`<script>
const check = setInterval(() => {
 const button = document.querySelector('button#approve');
 if (!state || !button || !$('revision-bar').textContent) return;
 clearInterval(check);
 document.body.dataset.acceptHidden = String(button.offsetParent === null && getComputedStyle(button).display === "none");
}, 50);
</script>`)
	}))
	defer srv.Close()
	out, err := exec.Command(browser, "--headless=new", "--disable-gpu", "--virtual-time-budget=4000", "--dump-dom", srv.URL+"/?token="+token).CombinedOutput()
	if err != nil {
		t.Fatalf("browser failed: %v\n%s", err, out)
	}
	dom := string(out)
	if !strings.Contains(dom, note) {
		t.Errorf("the page does not say the revision was withdrawn\n%s", dom)
	}
	if !strings.Contains(dom, `data-accept-hidden="true"`) {
		t.Error("the withdrawn revision's page still offers Accept")
	}
}
