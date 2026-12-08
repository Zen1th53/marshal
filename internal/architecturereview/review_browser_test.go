package architecturereview

import (
	"context"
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
	for _, want := range []string{`data-id="capture"`, `tabindex="0"`, "✳ claude", "rev 0 → 1 · proposed"} {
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
		{name: "renderer failure", fail: true},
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
			case tc.query != "":
				want = append(want, `data-message-visible="false"`)
				if strings.Contains(dom, `data-roomy-requested="true"`) {
					t.Error("explicit classic requested the roomy drawing")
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
