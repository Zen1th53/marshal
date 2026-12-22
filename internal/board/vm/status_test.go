package vm

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/settingscatalog"
)

func TestStatusPresetPreviews(t *testing.T) {
	want := []struct {
		id, name, enabled, disabled string
		compact                     bool
	}{
		{"default", "Default", "mode engine path branch plan task limits rate host", "ctx tokens resets turn time", false},
		{"lean", "Lean", "engine branch ctx", "mode path plan task tokens limits rate resets turn host time", true},
		{"repo", "Repository", "path branch engine ctx tokens", "mode plan task limits rate resets turn host time", true},
		{"full", "Everything", "mode engine path branch plan task ctx tokens limits rate resets turn host time", "", false},
	}
	presets := StatusPresets()
	if len(presets) != len(want) {
		t.Fatalf("got %d presets", len(presets))
	}
	for i, p := range presets {
		w := want[i]
		if p.ID != w.id || p.Name != w.name || p.Suggested != (i == 0) {
			t.Errorf("preset %d: %+v", i, p)
		}
		preview := PreviewStatus(p.Layout)
		if preview.PresetID != w.id || preview.CompactMode != w.compact || strings.Join(preview.Enabled, " ") != w.enabled {
			t.Errorf("%s preview: %+v", p.ID, preview)
		}
		order := strings.Fields(w.enabled + " " + w.disabled)
		if len(p.Layout) != len(order) {
			t.Fatalf("%s: %d segments", p.ID, len(p.Layout))
		}
		for j, segment := range p.Layout {
			if segment.ID != order[j] || segment.Enabled != (j < len(preview.Enabled)) {
				t.Errorf("%s segment %d: %+v", p.ID, j, segment)
			}
		}
	}
}

func TestStatusCustomPreview(t *testing.T) {
	layout := StatusPresets()[3].Layout
	slices.Reverse(layout)
	layout[len(layout)-1].Enabled = false
	before := slices.Clone(layout)
	preview := PreviewStatus(layout)
	if !preview.CompactMode || preview.PresetID != "" || strings.Join(preview.Enabled, " ") != "time host turn resets rate limits tokens ctx task plan branch path engine" {
		t.Fatalf("custom preview: %+v", preview)
	}
	if !slices.Equal(before, layout) || !slices.Equal(PreviewStatus(StatusPresets()[3].Layout).Enabled, settingscatalog.StatusIDs()) {
		t.Fatal("preview or edit changed the source layout or presets")
	}
	for i := range layout {
		layout[i].Enabled = false
	}
	if got := PreviewStatus(layout); !got.CompactMode || len(got.Enabled) != 0 || got.PresetID != "" {
		t.Fatalf("all disabled: %+v", got)
	}
}

func TestStatusSegmentMetadata(t *testing.T) {
	labels := StatusLabels()
	if len(labels) != len(settingscatalog.StatusIDs()) {
		t.Fatalf("unexpected labels: %v", labels)
	}
	for _, id := range settingscatalog.StatusIDs() {
		if labels[id] == "" {
			t.Errorf("no label for %q", id)
		}
	}
	for id, want := range map[string]string{"rate": "Model speed (t/s)", "resets": "Who resets next", "tokens": "Tokens in context", "turn": "Turn time"} {
		if labels[id] != want {
			t.Errorf("%s label: %q", id, labels[id])
		}
	}
	if got := strings.Join(StatusDropOrder(), " "); got != "rate time turn tokens plan path branch ctx task resets limits engine host" {
		t.Fatalf("drop order: %s", got)
	}
}

func TestTerminalStatusDropOrder(t *testing.T) {
	layout := settingscatalog.StatusLayout("mode", "host")
	before := slices.Clone(layout)
	preview := PreviewStatus(layout)
	order := TerminalStatusDropOrder(preview.CompactMode)
	if got := strings.Join(order, " "); got != "rate time turn tokens plan path branch ctx task resets limits engine mode" {
		t.Fatalf("terminal drop order: %s", got)
	}
	// Only one segment fits alongside the focus indicator.
	line := slices.Clone(preview.Enabled)
	for _, id := range order {
		if len(line) <= 1 {
			break
		}
		if i := slices.Index(line, id); i >= 0 {
			line = slices.Delete(line, i, i+1)
		}
	}
	if !slices.Equal(line, []string{"host"}) || !slices.Equal(layout, before) {
		t.Fatalf("lost host warning or changed layout: %v, %v", line, layout)
	}
	layout[0].Enabled = false
	preview = PreviewStatus(layout)
	if !preview.CompactMode || !slices.Equal(TerminalStatusDropOrder(preview.CompactMode), order[:len(order)-1]) {
		t.Fatal("compact mode and host warning must both stay pinned")
	}
}

// The page keeps its own copy of the order, so a reordering on one side only
// would make the two clients hide different things. An element that the page
// does not draw yet may be missing there, and then it has no label either.
func TestStatusDropOrderMatchesPage(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "webboard", "page", "console-status.js"))
	if err != nil {
		t.Fatal(err)
	}
	page := string(raw)
	match := regexp.MustCompile(`(?m)^const dropOrder = (\[[^\]]*\]);$`).FindStringSubmatch(page)
	var got []string
	if match == nil || json.Unmarshal([]byte(match[1]), &got) != nil {
		t.Fatal("no drop order in the page")
	}
	labels := regexp.MustCompile(`(?s)const labels = \{(.*?)\};`).FindString(page)
	if labels == "" {
		t.Fatal("no labels in the page")
	}
	var want []string
	for _, id := range StatusDropOrder() {
		if (id == "rate" || id == "resets") && !slices.Contains(got, id) && !strings.Contains(labels, id+":") {
			continue
		}
		want = append(want, id)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("page drops %v, want %v", got, want)
	}
}
