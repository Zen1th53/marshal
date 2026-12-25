package web_test

import (
	"regexp"
	"testing"
)

// Documentation is a page of Marshal's own: every section has its words and its press,
// it opens from the menu and from its address, and it teaches no command.
func TestDocumentation(t *testing.T) {
	t.Parallel()
	_, p := openWith(t, newOutside().needs())
	p.shows("places.memory.ready", false)
	b := newBrowser(t)
	feed := b.whole(p)
	b.turns(feed)
	b.run(`press(document.getElementById("console-menu"), "Documentation")`)
	b.turns(feed)
	says := b.says(`location.hash + document.getElementById("console-section").textContent`, "#console/guide", "Documentation", "What each part of this window is for")
	if found := regexp.MustCompile(`curl|/marshal|https?:|\$ `).FindString(says); found != "" {
		t.Errorf("the page teaches %q", found)
	}
	b.module("nav", "console-nav.js")
	b.says(`nav.sections.filter(s => { const part = document.querySelector('[data-part="' + s.id + '"]'); return !part || part.querySelector("p").textContent.length < 20 || part.querySelector("p").textContent === s.says; }).map(s => s.name).join() + "."`, ".")
	if missing := b.says(`nav.sections.filter(s => !document.querySelector('[data-part="' + s.id + '"] p')).length`); missing != "0" {
		t.Errorf("%s sections are missing", missing)
	}
	b.says(`document.querySelector('[data-part="security"] button').hidden`, "true")
	b.says(`document.querySelector(".cn-opener").getAttribute("aria-label") + document.querySelector(".cn-opener").textContent`, "Documentation")
	b.run(`press(document.getElementById("console-section"), "Open Memory")`)
	b.turns(feed)
	b.says(`location.hash`, "#console/memory")
	b.calm()

	b = newBrowser(t)
	feed = b.whole(p)
	b.run(`location.hash = "#console/guide"; dispatchEvent(new Event("hashchange"))`)
	b.turns(feed)
	b.says(`document.getElementById("console-section").textContent`, "What each part of this window is for")
	b.calm()
}

// A report without the user's words says beside its buttons what is missing, and one that
// was only kept here is not called sent.
func TestAReportWithoutWords(t *testing.T) {
	t.Parallel()
	b := newBrowser(t)
	b.section("report", "console-report.js")
	b.run(`globalThis.install = {version: "1", checked: true, checks: [], can: {report: true, keep: true}, sent: [{at: "2026-01-02T09:00:00Z", about: "It stopped", state: "Nothing was sent.", file: true}]}; show({install});
	  replies.prepare = {status: "done", report: {id: "p", fields: [{name: "Lines", value: "many"}], button: "Send it"}}; replies.keep = {status: "done", outcome: {sentence: "Write what happened first.", sent: false}};
	  press(slot, "Show the report")`)
	b.says(`slot.textContent`, "Reports kept on this computer")
	b.run(`press(slot, "Keep it on this computer")`)
	b.says(`slot.textContent`, "Your own words are missing.")
	b.run(`press(slot, "Write it")`)
	b.says(`document.activeElement.getAttribute("aria-label")`, "What went wrong")
	b.run(`replies.keep = {status: "done", outcome: {sentence: "It was written to a file.", sent: false}}; const area = slot.querySelector("textarea"); area.value = "It stopped"; press(slot, "Show the report")`)
	b.run(`press(slot, "Keep it on this computer")`)
	// It stands behind the button that was pressed, not above the long report.
	b.says(`String(slot.textContent.indexOf("It was written") > slot.textContent.indexOf("Keep it on this computer"))`, "true")
	b.run(`show({install: {...install, sent: [...install.sent, {at: "2026-01-01T09:00:00Z", about: "Other", state: "It arrived.", sent: true, file: true}]}})`)
	b.says(`slot.textContent`, "Your reports")
	// One that arrived was sent, whether or not a file of it is here.
	b.run(`show({install: {...install, sent: [{at: "2026-01-01T09:00:00Z", about: "Other", state: "It arrived.", sent: true, file: true}]}})`)
	b.says(`slot.textContent`, "What you sent")
	b.calm()
}
