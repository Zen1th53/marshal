package web_test

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/web"
)

func TestOldWindow(t *testing.T) {
	needs := newOutside().needs()
	dir := t.TempDir()
	needs.Conversation.Uploads = func() (string, []string, error) { return dir, []string{}, nil }
	needs.Map.Point = func(context.Context, web.Selection, string) (web.Pointed, error) {
		return web.Pointed{Text: "Here"}, nil
	}
	_, p := openWith(t, needs)
	chat := p.until("the box", func(f frame) bool { return f.Conversation.ID != "" }).Conversation.ID
	upload := "/api/conversation/file?conversation=" + chat + "&request=one&name=test"
	_, a := p.ask("POST", upload, "", "one", nil)
	_, b := p.ask("POST", upload, "", "one", nil)
	if a.File == "" || a.File != b.File {
		t.Error("upload repeated")
	}
	_, bad := p.ask("POST", upload, "", "two", nil)
	if bad.Status != "refused" {
		t.Error("accepted different data for the same upload")
	}
	p.talk("/api/conversation", fields{"action": "resume", "target": "kept-2"})
	next := p.until("the second box", func(f frame) bool { return f.Conversation.ID != chat }).Conversation.ID
	_, late := p.ask("POST", strings.Replace(upload, "one", "later", 1), "", "late", nil)
	if late.Status != "refused" {
		t.Error("stale upload accepted")
	}
	for _, action := range []string{"point", "talk"} {
		if p.do("map", action, fields{"kind": "part", "id": "a", "words": "wait", "conversation": chat})["status"] != "refused" {
			t.Error("stale map", action)
		}
	}
	p.says(p.json("POST", "/api/conversation/provider", fields{"action": "send", "text": "wait", "conversation": next, "files": []string{a.File}}), "refused")
}

func TestLateBoardOnPhone(t *testing.T) {
	_, p := openWith(t, newOutside().needs())
	b := newBrowser(t)
	b.run(`innerWidth=320; matchMedia=q=>({matches:/max-width|reduce/.test(q),addEventListener(){},removeEventListener(){}})`)
	feed := b.whole(p)
	b.turns(feed)
	b.run(`const old=ask("GET","/api/board","").text`)
	p.talk("/api/conversation", fields{"action": "resume", "target": "kept-2"})
	b.turns(feed)
	b.says(`document.body.textContent`, "Old words")
	b.run(`{const real=ask; globalThis.ask=()=>({text:old});feed();globalThis.ask=real;}`)
	b.run(`void 0`)
	b.says(`document.body.textContent`, "Old words")
}

func TestDamagedDrafts(t *testing.T) {
	b := newBrowser(t)
	b.module("drafts", "console-drafts.js")
	b.run(`let stored="", words="O‘zbekcha Ўзбекча Русский 🙂\u0001", note="";
 localStorage.getItem=()=>stored;localStorage.setItem=(_,s)=>stored=s;localStorage.removeItem=()=>stored="";
 const d=drafts.createConsoleDrafts("work",{text:()=>words,fill:v=>words=v,say:s=>note=s,focus(){}})`)
	for _, bad := range []string{"[", "{}", `[{"id":"b"}]`, `[{"id":"a","text":"1"},{"id":"a","text":"2"}]`} {
		data, _ := json.Marshal(bad)
		b.run(`stored=` + string(data) + `; note=""; d.buttons[0].click()`)
		if b.says("stored") != bad || b.says("words") == "" || !strings.Contains(b.says("note"), "could not") {
			t.Fatal("saving replaced unreadable drafts or lost the message")
		}
	}
	b.run(`stored="[]";localStorage.setItem=()=>{throw Error("disk")};d.buttons[0].click()`)
	b.says("note", "could not")
	b.says("words", "Ўзбекча")
}

func TestActionNeedsAWholeDocument(t *testing.T) {
	_, p := openWith(t, newOutside().needs())
	f := p.until("the box", func(f frame) bool { return f.Act.Tokens["say"] != "" })
	data, _ := json.Marshal(fields{"action": "say", "card": f.Act.Card, "token": f.Act.Tokens["say"], "text": "wait"})
	for _, suffix := range []string{"]", "}", "{}"} {
		if code, _ := p.ask("POST", "/api/act", "application/json", string(data)+suffix, nil); code != 400 {
			t.Errorf("accepted broken message ending in %s: %d", suffix, code)
		}
	}
}

func TestTwoServersAndTwoTabs(t *testing.T) {
	needs := newOutside().needs()
	_, p := openWith(t, needs)
	_, other := openWith(t, newOutside().needs())
	foreign := &page{t: t, base: other.base, bearer: p.bearer}
	for _, path := range []string{"/api/act", "/api/conversation", "/api/conversation/provider", "/api/do", "/api/link", "/api/conversation/file", "/api/copies", "/api/again"} {
		if code, out := foreign.ask("POST", path, "application/json", "{}", nil); code != 401 || out.Text == "" {
			t.Errorf("%s: %d", path, code)
		}
	}
	for _, path := range []string{"/api/board", "/api/events", "/api/architecture", "/api/conversation/output", "/api/places/work"} {
		if code, _ := foreign.raw("GET", path, ""); code != 401 {
			t.Errorf("%s: %d", path, code)
		}
	}
	for _, place := range strings.Fields("work map tree settings team memory copies limits computer logs install") {
		path := "/api/places/" + place
		if code, _ := p.raw("GET", path, ""); code != 200 && code != 204 && !(place == "tree" && code == 404) {
			t.Errorf("%s: %d", place, code)
		}
		p.says(p.do(place, "unknown", nil), "refused")
	}
	f := p.until("models", func(f frame) bool { return len(f.Conversation.Facts.Model.Options) > 0 })
	const words = "O‘zbekcha Ўзбекча Русский 🙂\x01"
	p.act(f, "say", fields{"action": "say", "text": words})
	f = p.until("question", func(f frame) bool { return f.Decision != nil })
	if f.Thread.Turns[0].Prompt != words {
		t.Error("message changed")
	}
	press := func(i int) int {
		choice := f.Decision.Choices[i]
		code, _ := p.act(f, "choice:"+choice.ID+"/"+choice.Value, fields{"action": "decide", "choice": choice.ID, "value": choice.Value})
		return code
	}
	results := make(chan int, 2)
	for i := range 2 {
		go func() { results <- press(i) }()
	}
	a, b := <-results, <-results
	if !(a == 200 && b == 409 || a == 409 && b == 200) || press(0) != 409 {
		t.Fatal(a, b)
	}
}

func TestLateDeliveryWithIdenticalDraft(t *testing.T) {
	b := newBrowser(t)
	b.module("consoleNames", "console-engines.js")
	b.script("console-marks.js", "console-ask.js", "console-particles.js", "console-living.js", "console-level.js", "console-thread-turn.js", "console-reading.js", "console-thread.js", "console-composer.js", "console-provider.js", "console-conversation.js")
	b.run(talkPage)
	b.run(`const show=id=>{const f=frame([]);f.conversation.id=f.conversation.kept=id;talk.update(f)};
 const box=()=>at.dock.querySelector("textarea");
 const writeSame=()=>{box().value="Same";box().dispatchEvent(new Event("input",{bubbles:true}))};
 let finish;board.provider.post=body=>body.action==="send"?new Promise(done=>{finish=()=>done({status:"done"})}):Promise.resolve({status:"done"});
 show("one");writeSame();at.dock.querySelector(".cc-submit").click()`)
	b.run(`show("two");writeSame();finish()`)
	b.says("box().value", "Same")
}

func TestFilesKeptByProject(t *testing.T) {
	b := newBrowser(t)
	b.script("console-provider.js")
	b.run(`const keys=[];
 const done=result=>{
   const request={result};
   Promise.resolve().then(()=>request.onsuccess());
   return request;
 };
 const store={put(_,key){keys.push(key);return done()}};
 const db={close(){},transaction(){return {objectStore:()=>store}}};
 globalThis.indexedDB={open:()=>done(db)};
 sessionStorage.getItem=()=>"tab";
 for (const project of ["one","two"])createConsoleProvider.fileStore(project).save([{}],"")`)
	b.says("new Set(keys).size", "2")
}

func TestSentFilesLeaveRoomForMore(t *testing.T) {
	needs := newOutside().needs()
	dir := t.TempDir()
	needs.Conversation.Uploads = func() (string, []string, error) { return dir, nil, nil }
	_, p := openWith(t, needs)
	chat := p.until("the box", func(f frame) bool { return f.Conversation.ID != "" }).Conversation.ID
	upload := func(i int) string {
		_, file := p.ask("POST", "/api/conversation/file?conversation="+chat+"&name=file&request="+strconv.Itoa(i), "", "data", nil)
		if file.File == "" {
			t.Fatalf("file %d: %+v", i, file)
		}
		return file.File
	}
	p.talk("/api/conversation/provider", fields{"conversation": chat, "action": "send", "text": "bad button", "files": []string{upload(0)}})
	for i := 1; i <= 256; i++ {
		upload(i)
	}
	p.talk("/api/conversation", fields{"action": "resume", "target": "kept-2"})
	chat = p.until("another box", func(f frame) bool { return f.Conversation.ID != chat }).Conversation.ID
	upload(257)
}
