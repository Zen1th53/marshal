package memory

import (
	"encoding/json"
	"errors"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A Forget leaves no word of the memory in any file, also not its title. The list still says
// that one was forgotten, when, of which kind, who had proposed it, and why.
func TestForgottenTitleLeavesTheDisk(t *testing.T) {
	dir := t.TempDir()
	h := openMemory(diskStore(dir, nil))
	m := kept(t, h, "Quokkavault", "Behind the mill")
	if err := h.EditSeen(m.ID, Text{"Zephyrhinge", "Under the bridge", Decision}, m.Changed); err != nil {
		t.Fatal(err)
	}
	before := time.Now()
	if err := h.Forget(m.ID, "It moved.", one(t, h).Changed); err != nil {
		t.Fatal(err)
	}
	checkFiles(t, dir, "Quokkavault", "quokkavault", "Zephyrhinge", "zephyrhinge", "bridge", "mill")

	h = openMemory(diskStore(dir, nil))
	gone := must[[]Gone](t)(h.Gone())
	if len(gone) != 1 || gone[0].At.Before(before) {
		t.Fatal(gone)
	}
	gone[0].At = time.Time{}
	if want := (Gone{Kind: Decision, By: User, Kept: true, Forgotten: true, Why: "It moved."}); gone[0] != want {
		t.Fatalf("%+v", gone[0])
	}
	// It still says nothing to engines of what it was.
	other := kept(t, h, "Way", "First quokkavault, then left")
	if shownNow(t, h, other.ID).Withheld {
		t.Error("what was kept after the Forget is withheld")
	}
	if must[Replay](t)(h.Replay()).Allow([]string{"new"}, time.Now().Add(time.Second), "Is Zephyrhinge open?") {
		t.Error("an engine is told the forgotten title")
	}
}

// What versions 1.1.0 and 1.1.2 wrote: forgotten while kept, forgotten while it waited, and
// dropped. The last one of the first three is from before a Forget was told from a Drop.
var earlierGone = map[string][]string{
	"1.1.0": {
		`{"excluded":{"789f0df12b15dca38c0822cf689dc58338ac8f5f31e31ec8c17cb6f50a4d0813":true,"83f4bd631c04b659fba313dd21303a5e3fd97c35cc68a6acd382ea2cc88756cd":true,"df399f8907156dff361d30975a79c6f7e523cf0c65fe00e425eab8469cbb5e8d":true,"f81feac0a0e4774df184a64eec00293dd9c2d44157a18afa8c9c54f4048df190":true},"id":"2e742e1ee6c9ffca936ebc85","title":"Zephyrhinge","kind":"fact","by":"user","forgotten":true,"kept":true,"why":"It moved.","at":"2026-12-29T12:47:14.963415Z"}`,
		`{"excluded":{"36bef8c6794d73ca5fd728848c2cbf97ba83c4bf4a4561daa0a41a7175257bc0":true,"789f0df12b15dca38c0822cf689dc58338ac8f5f31e31ec8c17cb6f50a4d0813":true,"83f4bd631c04b659fba313dd21303a5e3fd97c35cc68a6acd382ea2cc88756cd":true,"f81feac0a0e4774df184a64eec00293dd9c2d44157a18afa8c9c54f4048df190":true},"id":"9448839498e190b0ff0d2911","title":"Quokkavault","kind":"warning","by":"agent","conversation":"c1","forgotten":true,"kept":false,"at":"2026-12-29T12:47:14.963539Z"}`,
		`{"id":"4dad170bdddf26f199d397f8","title":"Drophose","kind":"fact","by":"agent","conversation":"c1","kept":false,"at":"2026-12-29T12:47:14.963596Z"}`,
	},
	"1.1.2": {
		`{"excluded":{"789f0df12b15dca38c0822cf689dc58338ac8f5f31e31ec8c17cb6f50a4d0813":true,"83f4bd631c04b659fba313dd21303a5e3fd97c35cc68a6acd382ea2cc88756cd":true,"df399f8907156dff361d30975a79c6f7e523cf0c65fe00e425eab8469cbb5e8d":true,"f81feac0a0e4774df184a64eec00293dd9c2d44157a18afa8c9c54f4048df190":true,"quote:83f4bd631c04b659fba313dd21303a5e3fd97c35cc68a6acd382ea2cc88756cd":true,"quote:df399f8907156dff361d30975a79c6f7e523cf0c65fe00e425eab8469cbb5e8d":true},"id":"5b5820110eeccfc7e1da9887","title":"Zephyrhinge","kind":"fact","by":"user","forgotten":true,"kept":true,"why":"It moved.","at":"2026-12-29T12:47:15.83062Z","sum":"03f8253e180266ec00f8ca73676013288d3139f98ffd8916b528a5c4dffa88d2"}`,
		`{"excluded":{"36bef8c6794d73ca5fd728848c2cbf97ba83c4bf4a4561daa0a41a7175257bc0":true,"789f0df12b15dca38c0822cf689dc58338ac8f5f31e31ec8c17cb6f50a4d0813":true,"83f4bd631c04b659fba313dd21303a5e3fd97c35cc68a6acd382ea2cc88756cd":true,"f81feac0a0e4774df184a64eec00293dd9c2d44157a18afa8c9c54f4048df190":true,"quote:36bef8c6794d73ca5fd728848c2cbf97ba83c4bf4a4561daa0a41a7175257bc0":true,"quote:83f4bd631c04b659fba313dd21303a5e3fd97c35cc68a6acd382ea2cc88756cd":true},"id":"5b9e6cd69e1e798385180401","title":"Quokkavault","kind":"warning","by":"agent","conversation":"c1","forgotten":true,"kept":false,"at":"2026-12-29T12:47:15.830708Z","sum":"e1f96c82ccf2c32e7e0818280dc901a4404f7ca9887666633b8322f5aeb2d6a9"}`,
		`{"id":"e7f7b657e6e058e6cfee1158","title":"Drophose","kind":"fact","by":"agent","conversation":"c1","kept":false,"at":"2026-12-29T12:47:15.830753Z","sum":"1828df8849580d449ae0d97f2151da5271df8ccad9a83e4a5ae6584a0ad2ae1a"}`,
	},
	"without the action": {
		`{"id":"one","title":"Zephyrhinge","kind":"fact","by":"user","kept":true,"why":"It moved.","at":"2025-02-03T00:00:00Z"}`,
		`{"id":"two","title":"Quokkavault","kind":"warning","by":"agent","kept":false,"why":"Wrong.","at":"2025-02-03T00:00:00Z"}`,
		`{"id":"three","title":"Drophose","kind":"fact","by":"agent","kept":false,"at":"2025-02-03T00:00:00Z"}`,
	},
}

func putEarlier(t *testing.T, s Store, records []string) {
	t.Helper()
	for _, one := range records {
		var r struct {
			ID string
			At time.Time
		}
		if err := json.Unmarshal([]byte(one), &r); err != nil {
			t.Fatal(err)
		}
		if err := s.Put(Record{Kind: "memory-gone", Key: r.ID, Bytes: []byte(one), Time: r.At}); err != nil {
			t.Fatal(err)
		}
	}
}

// Opening the memory takes the titles out that earlier versions kept, and nothing else.
func TestOpeningTakesEarlierTitlesOut(t *testing.T) {
	for version, records := range earlierGone {
		t.Run(version, func(t *testing.T) {
			dir := t.TempDir()
			s := diskStore(dir, nil)
			putEarlier(t, s, records)
			// It was kept before the Forget and repeats the title.
			quotes := `{"id":"way","title":"Way","body":"Zephyrhinge","kind":"fact","by":"user","conversation":"","kept":true,"made":"2025-01-02T00:00:00Z","changed":"2025-01-02T00:00:00Z"}`
			if err := s.Put(Record{Kind: "memory", Key: "way", Bytes: []byte(quotes)}); err != nil {
				t.Fatal(err)
			}

			h := openMemory(s)
			checkFiles(t, dir+"/memory-gone", "Zephyrhinge", "Quokkavault")
			said := map[string]int{}
			for _, g := range must[[]Gone](t)(h.Gone()) {
				if g.At.IsZero() {
					t.Error("no time", g)
				}
				g.At = time.Time{}
				said[strings.Join([]string{g.Title, string(g.Kind), string(g.By), g.Why}, "|")]++
				if g.Forgotten != (g.Title == "") {
					t.Errorf("%+v", g)
				}
			}
			why := ""
			if version == "without the action" {
				why = "Wrong."
			}
			if len(said) != 3 || said["|fact|user|It moved."] != 1 || said["|warning|agent|"+why] != 1 || said["Drophose|fact|agent|"] != 1 {
				t.Error(said)
			}
			if !shownNow(t, h, "way").Withheld {
				t.Error("an engine is told the forgotten title from another note")
			}
			if must[Replay](t)(h.Replay()).Allow([]string{"new"}, time.Now(), "Is Quokkavault open?") {
				t.Error("an engine is told the forgotten title")
			}

			// Once is enough.
			s.Put = func(r Record) error { t.Error("written again:", r.Kind); return nil }
			openMemory(s)
		})
	}
}

// Where the disk takes nothing the titles stay, the list says so without them, and the next
// opening takes them out. One that was cut off anywhere is finished in the same way.
func TestTitlesThatCouldNotBeTakenOut(t *testing.T) {
	dir := t.TempDir()
	s := diskStore(dir, nil)
	putEarlier(t, s, earlierGone["1.1.2"])
	full, puts := s, 0
	full.Put = func(r Record) error {
		if puts++; puts > 1 {
			return syscall.ENOSPC
		}
		return s.Put(r)
	}
	h := openMemory(full)
	gone, err := h.Gone()
	if err == nil || len(gone) != 3 {
		t.Fatal(gone, err)
	}
	for _, g := range gone {
		if g.Forgotten && g.Title != "" {
			t.Error("shown:", g.Title)
		}
	}
	if policy, err := h.Replay(); err != nil || policy.Allow([]string{"new"}, time.Now(), "Quokkavault") {
		t.Error("the rules changed", err)
	}

	for stops := 1; ; stops++ {
		cut := t.TempDir()
		putEarlier(t, diskStore(cut, nil), earlierGone["1.1.2"])
		left := stops
		stopping := diskStore(cut, func() {
			if left--; left == 0 {
				panic("cut off")
			}
		})
		whole := func() (whole bool) {
			defer func() { whole = recover() == nil }()
			openMemory(stopping)
			return
		}()
		again := openMemory(diskStore(cut, nil))
		if n := len(must[[]Gone](t)(again.Gone())); n != 3 {
			t.Errorf("%d after %d steps", n, stops)
		}
		checkFiles(t, cut, "Zephyrhinge", "Quokkavault")
		if whole {
			break
		}
	}
	openMemory(s)
	checkFiles(t, dir, "Zephyrhinge", "Quokkavault")
}

// What the saved copies are asked with: whether a record of theirs still has such a title.
func TestTellsForgottenTitle(t *testing.T) {
	for version, records := range earlierGone {
		for _, one := range records {
			if got, want := TellsForgottenTitle([]byte(one)), !strings.Contains(one, "Drophose"); got != want {
				t.Errorf("%s: %v for %.300s", version, got, one)
			}
		}
	}
	s := inMemory()
	putEarlier(t, s, earlierGone["1.1.0"])
	h := openMemory(s)
	m := kept(t, h, "Gate", "By the river")
	forget(t, h, m)
	all := must[[]Record](t)(s.List("memory-gone"))
	if len(all) != 4 {
		t.Fatal(all)
	}
	for _, r := range all {
		if TellsForgottenTitle(r.Bytes) {
			t.Errorf("%s", r.Bytes)
		}
	}
	broken := strings.Replace(earlierGone["1.1.2"][0], "It moved.", "It moVed.", 1)
	if !TellsForgottenTitle([]byte(broken)) {
		t.Error("a title is there also when the checksum is wrong")
	}
	if TellsForgottenTitle([]byte("{")) || TellsForgottenTitle(nil) {
		t.Error("found a title in what cannot be read")
	}
}

func TestTitlesStayWhileTheLockIsNotHad(t *testing.T) {
	s := inMemory()
	putEarlier(t, s, earlierGone["1.1.0"])
	h := New()
	h.Connect(Needs{Store: s, Lock: func() (func(), error) { return nil, errors.New("busy") }})
	if _, err := h.Gone(); err == nil {
		t.Error("nobody hears that the titles are still there")
	}
}
