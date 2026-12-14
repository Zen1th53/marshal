package reportbuild

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/bugreport"
	"github.com/Zen1th53/marshal/internal/tmux"
)

// isolate gives the test a temporary HOME, no tmux and fixed settings, so
// a build touches nothing outside its temp folders and never the network.
func isolate(t *testing.T) (stateDir string, o Options) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("MARSHAL_CLOUD_ENDPOINT", "off")
	tmux.SetBinaryMissing(true)
	t.Cleanup(tmux.ResetBinaryPath)
	stateDir = t.TempDir()
	settings := bugreport.Settings{Telemetry: "off", UpdateCheck: "off", CloudEndpoint: "off"}
	clock := time.Date(2026, 12, 7, 10, 30, 0, 0, time.UTC)
	return stateDir, Options{
		Root:     home,
		Dir:      func() (string, error) { return stateDir, nil },
		Environ:  []string{},
		Settings: &settings,
		Now:      func() time.Time { return clock },
	}
}

func TestBuildWithoutSaveWritesNothing(t *testing.T) {
	stateDir, o := isolate(t)
	built, err := Build(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	if built.Path != "" {
		t.Fatalf("unsaved report has path %q", built.Path)
	}
	if !bugreport.ValidReportID(built.Report.ID) {
		t.Fatalf("report id %q", built.Report.ID)
	}
	if _, err := os.Stat(filepath.Join(stateDir, "reports")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("reports folder exists after an unsaved build: %v", err)
	}
	parsed, err := bugreport.ParseReport(built.Data)
	if err != nil {
		t.Fatalf("rendered report does not parse: %v", err)
	}
	if parsed.ID != built.Report.ID {
		t.Fatalf("parsed id %s, built %s", parsed.ID, built.Report.ID)
	}
}

func TestBuildSavesToDefaultAndRelativePaths(t *testing.T) {
	stateDir, o := isolate(t)
	o.Save = true
	built, err := Build(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	if want := DefaultPath(stateDir, built.Report.ID); built.Path != want {
		t.Fatalf("path %q, want %q", built.Path, want)
	}
	if filepath.Base(built.Path) != FileName(built.Report.ID) {
		t.Fatalf("file name %q", filepath.Base(built.Path))
	}
	onDisk, err := os.ReadFile(built.Path)
	if err != nil || !bytes.Equal(onDisk, built.Data) {
		t.Fatalf("saved bytes differ: %v", err)
	}

	o.Output = "my-report.md"
	built, err = Build(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	if built.Path != filepath.Join(o.Root, "my-report.md") {
		t.Fatalf("relative output went to %q", built.Path)
	}
}

func TestBuildWithoutStateFolderStillBuilds(t *testing.T) {
	_, o := isolate(t)
	o.Dir = func() (string, error) { return "", errors.New("no home") }
	built, err := Build(context.Background(), o)
	if err != nil {
		t.Fatalf("unsaved build failed: %v", err)
	}
	if !strings.Contains(string(built.Data), "failure records: no state folder") {
		t.Fatal("the missing state folder is not reported as a collector problem")
	}
	o.Save = true
	built, err = Build(context.Background(), o)
	if err == nil || !strings.Contains(err.Error(), "--output PATH") {
		t.Fatalf("save without a state folder: %v", err)
	}
	if built.Report.ID == "" || len(built.Data) == 0 {
		t.Fatal("a report that could not be saved is not returned")
	}
}

func TestBuildIncludesTheNewestFailure(t *testing.T) {
	stateDir, o := isolate(t)
	ring := &bugreport.Ring{Dir: stateDir, Now: o.Now}
	rec, err := ring.Record(bugreport.Failure{Kind: "panic", ErrorClass: "runtime.nil_deref", Command: "tui", Source: "recover",
		Stack: []string{"github.com/Zen1th53/marshal/internal/cli.Execute"}})
	if err != nil {
		t.Fatal(err)
	}
	built, err := Build(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	if built.Report.Failure == nil || built.Report.Failure.ID != rec.ID {
		t.Fatalf("failure not in the report: %+v", built.Report.Failure)
	}
	summary := Summary(built.Report)
	var failure string
	for _, f := range summary {
		if f.Name == "Failure" {
			failure = f.Value
		}
	}
	if !strings.Contains(failure, "panic runtime.nil_deref") || !strings.Contains(failure, rec.ID) {
		t.Fatalf("summary failure line %q", failure)
	}
}

func TestSummaryHasNoFreeText(t *testing.T) {
	_, o := isolate(t)
	built, err := Build(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, f := range Summary(built.Report) {
		names = append(names, f.Name)
		if strings.Contains(f.Value, o.Root) {
			t.Fatalf("summary field %s holds the folder path: %q", f.Name, f.Value)
		}
	}
	want := "Report id,Marshal,Platform,tmux,Failure,Signature,Scrubbing"
	if got := strings.Join(names, ","); !strings.HasPrefix(got, want) {
		t.Fatalf("summary fields %s, want prefix %s", got, want)
	}
}

func TestIssueLinkUsesReportBytes(t *testing.T) {
	_, o := isolate(t)
	o.Save = true
	built, err := Build(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	link, parsed, err := IssueLinkFromBytes(built.Data)
	if !bugreport.PublicSharing {
		if err == nil || link != "" || parsed.ID != built.Report.ID {
			t.Fatalf("governed build: link %q, err %v", link, err)
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	if parsed.ID != built.Report.ID || !strings.HasPrefix(link, "https://github.com/") || !strings.Contains(link, built.Report.ID) {
		t.Fatalf("link %q for %s", link, parsed.ID)
	}
	if _, _, err := IssueLinkFromBytes([]byte("# edited away\n")); !errors.Is(err, ErrDamaged) {
		t.Fatalf("damaged block: %v", err)
	}
}

func TestRecheckScrubsAnEdit(t *testing.T) {
	_, o := isolate(t)
	o.Save = true
	built, err := Build(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	edited := strings.Replace(string(built.Data), "<!-- Write what you were doing",
		"I ran it with ghp_abcdefghijklmnopqrstuvwxyz0123456789 set.\n<!-- Write what you were doing", 1)
	if err := os.WriteFile(built.Path, []byte(edited), 0o600); err != nil {
		t.Fatal(err)
	}
	data, r, parsed, said, err := Recheck(built.Path, o.Root, built.Report)
	if err != nil {
		t.Fatal(err)
	}
	if !parsed || r.ID != built.Report.ID {
		t.Fatalf("parsed %v id %s", parsed, r.ID)
	}
	if strings.Contains(string(data), "ghp_abcdefghijklmnopqrstuvwxyz0123456789") {
		t.Fatal("the pasted token survived the recheck")
	}
	if !strings.Contains(said, "changed the file") {
		t.Fatalf("said %q", said)
	}
	onDisk, _ := os.ReadFile(built.Path)
	if !bytes.Equal(onDisk, data) {
		t.Fatal("the checked bytes were not saved")
	}
	_, _, _, said, err = Recheck(built.Path, o.Root, built.Report)
	if err != nil || !strings.Contains(said, "nothing needed removing") {
		t.Fatalf("second recheck: %q %v", said, err)
	}
}

func TestPreviewShowsExactBytesAndEditHint(t *testing.T) {
	_, o := isolate(t)
	built, err := Build(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	Preview(&out, "/x/"+FileName(built.Report.ID), built.Data, built.Report, "Edit, then /report e.")
	text := out.String()
	if !strings.Contains(text, string(built.Data)) {
		t.Fatal("preview does not hold the exact bytes")
	}
	if !strings.Contains(text, "----- begin "+FileName(built.Report.ID)) || !strings.HasSuffix(strings.TrimSpace(text), "Edit, then /report e.") {
		t.Fatalf("preview frame or hint missing:\n%s", text[len(text)-300:])
	}
}

func TestSettingsReadsCloudEndpointOff(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("MARSHAL_CLOUD_ENDPOINT", "off")
	if got := Settings().CloudEndpoint; got != "off" {
		t.Fatalf("cloud endpoint %q with MARSHAL_CLOUD_ENDPOINT=off", got)
	}
}

func TestDeliveryNoticeOnlyConsumedBySuccessfulSave(t *testing.T) {
	dir, o := isolate(t)
	id := bugreport.NewReportID()
	if err := os.WriteFile(filepath.Join(dir, "crash-send.json"), []byte(`{"report_drops":["`+id+`","invalid text"]}`), 0600); err != nil {
		t.Fatal(err)
	}
	o.Save = true
	o.Output = dir
	if _, err := Build(t.Context(), o); err == nil {
		t.Fatal("saved to directory")
	}
	o.Output = ""
	for _, want := range []int{1, 0} {
		b, err := Build(t.Context(), o)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Count(b.Data, []byte(id+" was not delivered")) != want || bytes.Contains(b.Data, []byte("invalid text")) {
			t.Fatalf("notices %v", b.Report.NotDelivered)
		}
	}
}
