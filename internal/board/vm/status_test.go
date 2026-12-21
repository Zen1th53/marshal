package vm

import (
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
		{"default", "Default", "mode engine path branch plan task limits host", "ctx tokens time", false},
		{"lean", "Lean", "engine branch ctx", "mode path plan task tokens limits host time", true},
		{"repo", "Repository", "path branch engine ctx tokens", "mode plan task limits host time", true},
		{"full", "Everything", "mode engine path branch plan task ctx tokens limits host time", "", false},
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
	if !preview.CompactMode || preview.PresetID != "" || strings.Join(preview.Enabled, " ") != "time host limits tokens ctx task plan branch path engine" {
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
	if got := strings.Join(StatusDropOrder(), " "); got != "time tokens plan path branch ctx task limits engine host" {
		t.Fatalf("drop order: %s", got)
	}
}
