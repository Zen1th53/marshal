package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/statepath"
)

type architectureLink chan string

func (link architectureLink) Write(p []byte) (int, error) {
	link <- strings.TrimSpace(string(p))
	return len(p), nil
}

func TestArchitectureServeFirstProposalWithoutProvider(t *testing.T) {
	for _, language := range []string{"English", "Spanish"} {
		t.Run(language, func(t *testing.T) {
			t.Setenv("MARSHAL_CLOUD_ENDPOINT", "off")
			root := cliRepo(t).Path()
			if _, stderr, code := runCLI(t, root, "init"); code != 0 {
				t.Fatalf("init exited %d: %s", code, stderr)
			}
			git, err := exec.LookPath("git")
			if err != nil {
				t.Fatal(err)
			}
			bin := t.TempDir()
			if err := os.Symlink(git, filepath.Join(bin, "git")); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", bin)
			t.Setenv("MARSHAL_PROVIDER_PATH_ONLY", "1")
			if err := os.WriteFile(statepath.Path(root, "marshal-intake.json"), []byte(`{"language":"`+language+`"}`), 0600); err != nil {
				t.Fatal(err)
			}
			proposal := filepath.Join(root, "proposal.json")
			if err := os.WriteFile(proposal, []byte(`{
				"title":"Inventory","purpose":"Track stock","summary":"Inventory review",
				"components":[{"id":"catalog","name":"Catalog","responsibility":"Track items","technology":"Go","files":[],"evidence":[]}],
				"connections":[],"constraints":[],"assumptions":[],"workers":[]
			}`), 0600); err != nil {
				t.Fatal(err)
			}

			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			link := make(architectureLink, 1)
			done := make(chan struct{})
			var stderr bytes.Buffer
			var code int
			go func() {
				defer close(done)
				code = Execute(ctx, root, []string{"architecture", "serve", "--proposal", proposal, "--no-open"}, nil, link, &stderr)
			}()
			t.Cleanup(func() {
				cancel()
				select {
				case <-done:
					if code != 0 {
						t.Errorf("serve exited %d: %s", code, stderr.String())
					}
				case <-time.After(5 * time.Second):
					t.Error("review server did not shut down")
				}
			})

			var reviewURL string
			select {
			case reviewURL = <-link:
			case <-done:
				t.Fatal("review exited before publishing its URL")
			case <-ctx.Done():
				t.Fatal("review did not publish its URL")
			}
			location, err := url.Parse(reviewURL)
			if err != nil {
				t.Fatal(err)
			}
			token := location.Query().Get("token")
			location.Path, location.RawQuery = "/api/review", ""
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, location.String(), nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Authorization", "Bearer "+token)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			var state struct {
				Language          string `json:"language"`
				TranslationNotice string `json:"translation_notice"`
				Approved          bool   `json:"approved"`
				Architecture      struct {
					Title string `json:"title"`
				} `json:"architecture"`
			}
			if err := json.NewDecoder(resp.Body).Decode(&state); err != nil {
				t.Fatal(err)
			}
			if resp.StatusCode != http.StatusOK || state.Approved || state.Architecture.Title != "Inventory" || state.Language != "English" {
				t.Fatalf("first proposal did not open for review: %d %+v", resp.StatusCode, state)
			}
			if language == "English" && state.TranslationNotice != "" || language == "Spanish" && !strings.Contains(state.TranslationNotice, "could not translate") {
				t.Fatalf("unexpected translation notice for %s: %q", language, state.TranslationNotice)
			}
		})
	}
}
