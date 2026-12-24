package webboard

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync/atomic"
	"testing"

	"github.com/Zen1th53/marshal/internal/projectcontext"
)

// GET /api/architecture/review lists the rules of the architecture the live
// review shows, read from that review: a rule the review names as confirmed is
// "confirmed", a rule that carries the suggested label is "suggested", and any
// other rule is "binding", never "confirmed". A review that cannot be read
// lists nothing and has no state, and the body keeps its three keys.
func TestReviewRulesEndpoint(t *testing.T) {
	const token = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	const own, confirmed, suggested = "Owner accepts in the browser", "Every public function has a docstring", "All money is integer cents"
	var state atomic.Value
	review := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if q.Method != http.MethodGet || q.URL.Path != "/api/review" || q.Header.Get("Authorization") != "Bearer "+token {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, state.Load().(string))
	}))
	defer review.Close()
	address := review.URL + "/?token=" + token
	if !reviewAddress.MatchString(address) {
		t.Fatalf("the test review does not listen on a loopback address the Board may read: %s", review.URL)
	}

	s := &Server{addr: "127.0.0.1:12345", port: "12345", token: "secret"}
	live := address
	s.ConfigureArchitectureReview(func() (string, bool, bool) { return live, false, true }, nil)
	get := func() map[string]json.RawMessage {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:12345/api/architecture/review", nil)
		req.Header.Set("Authorization", "Bearer secret")
		response := httptest.NewRecorder()
		s.Handler().ServeHTTP(response, req)
		if response.Code != http.StatusOK {
			t.Fatalf("status %d: %s", response.Code, response.Body)
		}
		var body map[string]json.RawMessage
		if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		return body
	}
	rules := func(body map[string]json.RawMessage) []ReviewRule {
		t.Helper()
		var list []ReviewRule
		if raw, ok := body["rules"]; ok {
			if err := json.Unmarshal(raw, &list); err != nil {
				t.Fatal(err)
			}
		}
		return list
	}
	marshal := func(architecture map[string]any) string {
		t.Helper()
		raw, err := json.Marshal(map[string]any{"architecture": architecture})
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	constraints := []string{own, confirmed, projectcontext.SuggestedPrefix + suggested, " "}

	// The review names its confirmed rule: three marks, the blank rule dropped.
	state.Store(marshal(map[string]any{"constraints": constraints, projectcontext.ConfirmedRulesKey: []string{confirmed}}))
	body := get()
	want := []ReviewRule{{Text: own, Status: projectcontext.RuleBinding}, {Text: confirmed, Status: projectcontext.RuleConfirmed}, {Text: suggested, Status: projectcontext.RuleSuggested}}
	if got := rules(body); !reflect.DeepEqual(got, want) {
		t.Fatalf("rules %+v, want %+v", got, want)
	}
	var shown string
	if err := json.Unmarshal(body["url"], &shown); err != nil || shown != address || len(body) != 5 {
		t.Fatalf("body %v %v", body, err)
	}
	// The state is the review's own, so the map draws the draft itself.
	if string(body["state"]) != state.Load().(string) {
		t.Fatalf("state %s, want %s", body["state"], state.Load())
	}

	// No rule is named as confirmed: a rule that restates no confirmed record
	// is binding, not confirmed.
	state.Store(marshal(map[string]any{"constraints": constraints}))
	want = []ReviewRule{{Text: own, Status: projectcontext.RuleBinding}, {Text: confirmed, Status: projectcontext.RuleBinding}, {Text: suggested, Status: projectcontext.RuleSuggested}}
	if got := rules(get()); !reflect.DeepEqual(got, want) {
		t.Fatalf("rules %+v, want %+v", got, want)
	}

	// A rule named as confirmed that the review still labels as suggested is
	// suggested: the label on the rule itself decides.
	state.Store(marshal(map[string]any{"constraints": constraints, projectcontext.ConfirmedRulesKey: []string{suggested, projectcontext.SuggestedPrefix + suggested}}))
	if got := rules(get()); !reflect.DeepEqual(got, want) {
		t.Fatalf("rules %+v, want %+v", got, want)
	}

	// An architecture without rules, and a review that refuses the read, list
	// nothing.
	state.Store(marshal(map[string]any{"constraints": []string{}}))
	if body := get(); len(body) != 4 || len(rules(body)) != 0 {
		t.Fatalf("no rules: body %v", body)
	}
	state.Store(marshal(map[string]any{"constraints": constraints}))
	live = review.URL + "/?token=" + "f" + token[1:]
	if body := get(); len(body) != 3 || len(rules(body)) != 0 {
		t.Fatalf("unreadable review: body %v", body)
	}

	// The same marks without a review to read.
	if got := ReviewRules([]string{own, projectcontext.SuggestedPrefix + suggested}); !reflect.DeepEqual(got, []ReviewRule{{Text: own, Status: projectcontext.RuleBinding}, {Text: suggested, Status: projectcontext.RuleSuggested}}) {
		t.Fatalf("ReviewRules without confirmed rules: %+v", got)
	}
}
