package install

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"
)

// strict plays the report server with the rules of the real one, written down here
// a second time on purpose: what it takes, the real one takes.
type strict struct {
	bodies  []string
	refused []string
}

func (s *strict) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	rules := map[string]struct {
		most  int64
		check func([]byte) error
	}{
		"/v1/problem-reports": {128 << 10, writtenRules},
		"/v1/crash-reports":   {16 << 10, crashRules},
	}[r.URL.Path]
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	status := http.StatusAccepted
	switch {
	case rules.check == nil:
		status, err = http.StatusNotFound, errors.New(r.URL.Path)
	case r.Method != http.MethodPost:
		status, err = http.StatusMethodNotAllowed, errors.New(r.Method)
	case err != nil || media != "application/json":
		status, err = http.StatusUnsupportedMediaType, errors.New("media type")
	default:
		var body []byte
		body, err = io.ReadAll(http.MaxBytesReader(w, r.Body, rules.most))
		if err != nil {
			status = http.StatusRequestEntityTooLarge
		} else if err = rules.check(body); err != nil {
			status = http.StatusBadRequest
		} else {
			s.bodies = append(s.bodies, string(body))
		}
	}
	if err != nil {
		s.refused = append(s.refused, fmt.Sprint(status, " ", err))
	}
	w.WriteHeader(status)
}

var (
	versionForm = regexp.MustCompile(`^[0-9A-Za-z.+_~()-]{1,32}$`)
	shortForm   = regexp.MustCompile(`^[0-9A-Za-z.+_~()-]{0,16}$`)
	stackForm   = regexp.MustCompile(`^github\.com/Zen1th53/marshal/[A-Za-z0-9_./*()\[\]-]{1,160}$`)
	systems     = []string{"darwin", "linux", "windows", "other"}
	processors  = []string{"amd64", "arm64", "other"}
	editions    = []string{"default", "governed"}
)

// firstWrong names the first rule that is not kept.
func firstWrong(rules []rule) error {
	for _, r := range rules {
		if !r.kept {
			return errors.New(r.name)
		}
	}
	return nil
}

type rule struct {
	name string
	kept bool
}

func form(pattern, value string) bool { return regexp.MustCompile(pattern).MatchString(value) }

func writtenRules(raw []byte) error {
	names := []string{"id", "signature", "kind", "version", "os", "arch", "edition", "summary", "details", "report", "contact", "security"}
	in := json.NewDecoder(bytes.NewReader(raw))
	if open, err := in.Token(); err != nil || open != json.Delim('{') {
		return errors.New("no object")
	}
	var seen []string
	text := map[string]string{}
	for in.More() {
		token, err := in.Token()
		if err != nil {
			return err
		}
		name := token.(string)
		if !slices.Contains(names, name) || slices.Contains(seen, name) {
			return errors.New("unknown or second " + name)
		}
		seen = append(seen, name)
		var value any
		if err := in.Decode(&value); err != nil {
			return err
		}
		if name == "security" {
			if _, is := value.(bool); !is {
				return errors.New("security is no boolean")
			}
		} else if words, is := value.(string); is {
			text[name] = words
		} else {
			return errors.New(name + " is no text")
		}
	}
	if _, err := in.Token(); err != nil {
		return err
	}
	if _, err := in.Token(); !errors.Is(err, io.EOF) {
		return errors.New("something after the object")
	}
	return firstWrong([]rule{
		{"security", slices.Contains(seen, "security")},
		{"id", form(`^MR-[A-Z0-9]{8}$`, text["id"])},
		{"signature", form(`^[0-9a-fA-F]{0,64}$`, text["signature"])},
		{"kind", text["kind"] == "manual"},
		{"version", versionForm.MatchString(text["version"])},
		{"os", slices.Contains(systems, text["os"])},
		{"arch", slices.Contains(processors, text["arch"])},
		{"edition", slices.Contains(editions, text["edition"])},
		{"summary", strings.TrimSpace(text["summary"]) != "" && utf8.RuneCountInString(text["summary"]) <= 200 && oneLine(text["summary"])},
		{"details", len(text["details"]) <= 32<<10 && !hasControl(text["details"])},
		{"report", len(text["report"]) <= 48<<10 && !hasControl(text["report"])},
		{"contact", utf8.RuneCountInString(text["contact"]) <= 200 && oneLine(text["contact"])},
	})
}

func oneLine(text string) bool {
	return !strings.ContainsFunc(text, func(c rune) bool {
		return c != '\t' && (unicode.IsControl(c) || c == '\u2028' || c == '\u2029' || c >= '\u202a' && c <= '\u202e' || c >= '\u2066' && c <= '\u2069')
	})
}

func hasControl(text string) bool {
	return strings.ContainsFunc(text, func(c rune) bool {
		return c != '\t' && c != '\n' && c != '\r' && (c < 0x20 || c == 0x7f)
	})
}

func crashRules(raw []byte) error {
	var c struct {
		Schema        int    `json:"schema"`
		ReportID      string `json:"report_id"`
		Sig           string `json:"sig"`
		Kind          string `json:"kind"`
		ErrorClass    string `json:"error_class"`
		Version       string `json:"version"`
		Commit        string `json:"commit"`
		BuildDate     string `json:"build_date"`
		Edition       string `json:"edition"`
		SchemaVersion string `json:"schema_version"`
		OS            string `json:"os"`
		Arch          string `json:"arch"`
		WSL           bool   `json:"wsl"`
		GoVersion     string `json:"go_version"`
		TmuxVersion   string `json:"tmux_version"`
		TermProgram   string `json:"term_program"`
		Providers     []struct {
			Name    string `json:"name"`
			Version string `json:"version"`
			Login   string `json:"login"`
		} `json:"providers"`
		Stack      []string `json:"stack"`
		OccurredAt string   `json:"occurred_at"`
	}
	in := json.NewDecoder(bytes.NewReader(raw))
	in.DisallowUnknownFields()
	if err := in.Decode(&c); err != nil {
		return err
	}
	if err := in.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return errors.New("something after the object")
	}
	_, builtErr := time.Parse(time.RFC3339, c.BuildDate)
	at, atErr := time.Parse(time.RFC3339, c.OccurredAt)
	sum := sha256.Sum256([]byte(c.Kind + "|" + c.ErrorClass + "|" + strings.Join(c.Stack[:min(len(c.Stack), 8)], "|")))
	return firstWrong([]rule{
		{"schema", c.Schema == 1},
		{"report_id", form(`^MR-[A-Z2-7]{8}$`, c.ReportID)},
		{"kind", slices.Contains([]string{"panic", "tui_exit", "update_failed", "start_failed", "marshal_start_failed"}, c.Kind)},
		{"error_class", form(`^[a-z0-9_.-]{1,48}$`, c.ErrorClass)},
		{"version", versionForm.MatchString(c.Version)},
		{"commit", form(`^[0-9a-f]{0,40}$`, c.Commit)},
		{"build_date", c.BuildDate == "" || len(c.BuildDate) <= 40 && builtErr == nil},
		{"edition", slices.Contains(editions, c.Edition)},
		{"schema_version", shortForm.MatchString(c.SchemaVersion)},
		{"os", slices.Contains(systems, c.OS)},
		{"arch", slices.Contains(processors, c.Arch)},
		{"go_version", shortForm.MatchString(c.GoVersion)},
		{"tmux_version", shortForm.MatchString(c.TmuxVersion)},
		{"term_program", form(`^[A-Za-z0-9._+-]{0,32}$`, c.TermProgram)},
		{"providers", len(c.Providers) == 0}, // this Marshal names none
		{"stack", len(c.Stack) <= 40 && !slices.ContainsFunc(c.Stack, func(f string) bool { return !stackForm.MatchString(f) })},
		{"occurred_at", len(c.OccurredAt) <= 25 && strings.HasSuffix(c.OccurredAt, "Z") && atErr == nil && at.Second() == 0 && at.Nanosecond() == 0},
		{"sig", c.Sig == hex.EncodeToString(sum[:8])},
	})
}

// strictly returns a head whose reports go to the strict server.
func strictly(t *testing.T) (*Head, Needs, *strict) {
	t.Helper()
	h, n, _ := connected(t, new(string))
	s := &strict{}
	server := httptest.NewServer(s)
	t.Cleanup(server.Close)
	n.ReportAddress = server.URL
	h.Connect(n)
	return h, n, s
}

func TestServerTakesWrittenReports(t *testing.T) {
	long := strings.Repeat("v", 33)
	for _, c := range []struct {
		name, version, words, contact string
		lines                         []string
		shown                         string // the version
	}{
		{"plain", "1.1.0", "Cannot open <window> & more", "", []string{"Started", "Stopped"}, "1.1.0"},
		{"nothing but words", "dev", "x", "", nil, "dev"},
		{"quotes", "1.1.0", strings.Repeat(`"`, 40<<10), strings.Repeat("界", 300), []string{strings.Repeat(`\`, 24<<10-1)}, "1.1.0"},
		{"wide signs", "1.1.0", strings.Repeat("界", 20<<10), "a\nb\u2028c\u202e", []string{"\xff\xfe\x00\u0085\v\f"}, "1.1.0"},
		{"hidden signs", "1.1.0", "\x00\n\u2028\u202eIt stops\r\n\x7f\u0085\v\f", "\x07", []string{"\x1b[31mred\x1b[0m"}, "1.1.0"},
		{"long version", long, "It stops", "", nil, "unknown"},
		{"version with a space", "1.1.0 beta", "It stops", "", nil, "unknown"},
		{"no version", "", "It stops", "", nil, "unknown"},
	} {
		t.Run(c.name, func(t *testing.T) {
			h, _, s := strictly(t)
			h.reporter.Version = c.version
			h.reporter.Lines = func() []string { return c.lines }
			d, err := h.PrepareReportWithContact(c.words, c.contact)
			if err != nil {
				t.Fatal(err)
			}
			if o := h.SendBugReport(t.Context(), d.ID); !o.Sent || len(s.bodies) != 1 {
				t.Fatalf("%s: %v", o.Sentence, s.refused)
			}
			var body struct{ Version, OS, Arch, Details, Report string }
			if err := json.Unmarshal([]byte(s.bodies[0]), &body); err != nil {
				t.Fatal(err)
			}
			sent := []Field{{"What happened", body.Details}, {"Marshal", c.shown}, {"System", body.OS + "/" + body.Arch}, {"Last lines of the journal", body.Report}}
			if body.Version != c.shown || !slices.Equal(d.Fields[:4], sent) {
				t.Errorf("version %q is sent, and shown is %.200q", body.Version, fmt.Sprint(d.Fields[:4]))
			}
			if c.name == "quotes" && len(s.bodies[0]) < 96<<10 {
				t.Errorf("only %d bytes", len(s.bodies[0]))
			}
		})
	}
}

func TestServerTakesCrashReports(t *testing.T) {
	deep := "panic: x\n\ngoroutine 1 [running]:\n"
	for i := range 60 {
		deep += fmt.Sprintf("github.com/Zen1th53/marshal/internal/%s.(*Head).run%d[...](0x1)\n\t/a/b.go:1\n", strings.Repeat("a", 120), i)
	}
	for _, c := range []struct{ name, build, trace, shown string }{
		{"no stack", `{"Version":"1.1.0","Commit":"abcdef","Date":"2026-12-26T12:00:00Z","GoVersion":"go1.26.12"}`, "fatal error: all goroutines are asleep - deadlock!\n", "1.1.0 abcdef 2026-12-26T12:00:00Z"},
		{"deep stack", `{"Version":"1.1.0"}`, deep, "1.1.0"},
		{"long date", `{"Version":"1.1.0","Date":"2026-12-26T12:00:00.` + strings.Repeat("1", 40) + `+05:00"}`, deep, "1.1.0 2026-12-26T12:00:00+05:00"},
		{"no date", `{"Version":"1.1.0","Date":"yesterday"}`, deep, "1.1.0"},
		{"odd build", `{"Version":"` + strings.Repeat("1", 33) + `","Commit":"` + strings.Repeat("a", 41) + `","GoVersion":"devel go1.27-abcdef0123"}`, deep, "unknown"},
		{"no build", "", deep, "unknown"},
	} {
		t.Run(c.name, func(t *testing.T) {
			h, n, s := strictly(t)
			trace := c.trace
			if c.build != "" {
				trace = c.build + "\n" + trace
			}
			if err := os.WriteFile(filepath.Join(n.Folder, "crash-1.trace"), []byte(trace), 0o600); err != nil {
				t.Fatal(err)
			}
			q, o := h.Crashed(t.Context())
			if q == nil {
				t.Fatalf("no question, %+v", o)
			}
			if q.Fields[2].Value != c.shown {
				t.Errorf("shown is %q", q.Fields[2].Value)
			}
			if o := h.AnswerCrash(t.Context(), q.ID, "once"); !o.Sent || len(s.bodies) != 1 {
				t.Fatalf("%s: %v", o.Sentence, s.refused)
			}
			var body struct {
				Version, Commit, OS, Arch string
				Date                      string `json:"build_date"`
			}
			if err := json.Unmarshal([]byte(s.bodies[0]), &body); err != nil {
				t.Fatal(err)
			}
			if built := strings.Join(strings.Fields(body.Version+" "+body.Commit+" "+body.Date), " "); built != c.shown || !strings.HasPrefix(q.Fields[3].Value, body.OS+"/"+body.Arch) {
				t.Errorf("sent is %q for %s/%s", built, body.OS, body.Arch)
			}
		})
	}
}

// The strict server has to refuse what the real one refuses, or it proves nothing.
func TestStrictServerRefuses(t *testing.T) {
	h, n, s := strictly(t)
	d, _ := h.PrepareReportWithContact("It stops", "")
	h.SendBugReport(t.Context(), d.ID)
	leaveCrash(t, n.Folder)
	q, _ := h.Crashed(t.Context())
	h.AnswerCrash(t.Context(), q.ID, "once")
	if len(s.bodies) != 2 {
		t.Fatal(s.refused)
	}
	for _, c := range []struct {
		path, old, new string
		body, want     int
	}{
		{"/v1/problem-reports", `"summary":"It stops"`, `"summary":" "`, 0, 400},
		{"/v1/problem-reports", `"version":"dev"`, `"version":"a b"`, 0, 400},
		{"/v1/problem-reports", `"security":false`, `"security":null`, 0, 400},
		{"/v1/problem-reports", `"kind":"manual"`, `"kind":"manual","more":""`, 0, 400},
		{"/v1/problem-reports", `"kind":"manual"`, `"kind":"manual"` + strings.Repeat(" ", 128<<10), 0, 413},
		{"/v1/crash-reports", `"kind":"panic"`, `"kind":"tui_exit"`, 1, 400}, // another signature
		{"/v1/crash-reports", `"build_date":""`, `"build_date":"yesterday"`, 1, 400},
		{"/v1/crash-reports", `"kind":"panic"`, `"kind":"panic","more":""`, 1, 400},
		{"/v1/crash-reports", `"kind":"panic"`, `"kind":"panic"` + strings.Repeat(" ", 16<<10), 1, 413},
	} {
		body := strings.Replace(s.bodies[c.body], c.old, c.new, 1)
		if body == s.bodies[c.body] {
			t.Fatalf("%s is not in the report", c.old)
		}
		r := httptest.NewRequest(http.MethodPost, c.path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != c.want {
			t.Errorf("%.60s: %d", c.new, w.Code)
		}
	}
}
