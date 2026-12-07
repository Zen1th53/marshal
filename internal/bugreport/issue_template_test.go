package bugreport

import (
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"go.yaml.in/yaml/v3"
)

// TestIssueURLFieldsExistInTheIssueTemplate keeps the prefilled link and
// .github/ISSUE_TEMPLATE/bug_report.yml in step: GitHub drops a query key
// that names no field, so a renamed field would silently empty the form.
func TestIssueURLFieldsExistInTheIssueTemplate(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", ".github", "ISSUE_TEMPLATE", "bug_report.yml"))
	if err != nil {
		t.Fatal(err)
	}
	var form struct {
		Body []struct {
			Type        string `yaml:"type"`
			ID          string `yaml:"id"`
			Validations struct {
				Required bool `yaml:"required"`
			} `yaml:"validations"`
			Attributes struct {
				Options []any `yaml:"options"`
			} `yaml:"attributes"`
		} `yaml:"body"`
	}
	if err := yaml.Unmarshal(raw, &form); err != nil {
		t.Fatal(err)
	}
	fields := map[string]string{}
	for _, f := range form.Body {
		if f.ID != "" {
			fields[f.ID] = f.Type
		}
	}
	// The form asks for the report first and keeps it optional, and asks
	// for the OS as macOS, Linux or WSL2.
	if len(form.Body) < 2 || form.Body[1].ID != "report" || form.Body[1].Validations.Required {
		t.Fatal("the first field is not the optional problem report")
	}
	for _, f := range form.Body {
		if f.ID == "os" {
			if f.Type != "dropdown" || len(f.Attributes.Options) != 3 || f.Attributes.Options[0] != "macOS" || f.Attributes.Options[1] != "Linux" || f.Attributes.Options[2] != "WSL2" {
				t.Fatalf("os field: %+v", f)
			}
		}
	}
	if fields["os"] == "" {
		t.Fatal("the form has no OS dropdown")
	}

	if !PublicSharing {
		return
	}
	in, _ := plantedSetup(t)
	link, err := IssueURL(Collect(t.Context(), in))
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(link)
	if err != nil {
		t.Fatal(err)
	}
	if u.Query().Get("template") != "bug_report.yml" {
		t.Fatalf("template %q", u.Query().Get("template"))
	}
	for key := range u.Query() {
		switch key {
		case "template", "labels", "title":
			continue
		}
		if typ, ok := fields[key]; !ok || (typ != "input" && typ != "textarea") {
			t.Errorf("the link prefills %q, which is not a text field of bug_report.yml", key)
		}
	}
}
