//go:build unix

package work

import (
	"strings"
	"testing"
)

const (
	report      = "\"\"\"Prints one price list.\"\"\"\nfrom tools import names\n\n\ndef lines(prices):\n    return [names.nice(n) + \" \" + str(c) for n, c in prices.items()]\n"
	starsReport = "\"\"\"Prints one price list.\"\"\"\nfrom tools import names\nfrom tools import stars\n\n\ndef lines(prices):\n    return [stars.stars(names.nice(n)) + \" \" + str(c) for n, c in prices.items()]\n"
)

// starsBranch is the branch of the walk. Its worker had written the import and the call itself, so
// only the card was missing.
var starsBranch = attempt{
	folder: "tools/stars",
	order:  "Grow the branch tools/stars: a Python function stars(name) that puts \"* \" before a name that is longer than ten letters.",
	project: map[string]string{
		"tools/__init__.py": "", "tools/report.py": report,
		"tools/names.py":          "\"\"\"Names as people read them.\"\"\"\n\n\ndef nice(name):\n    return name.strip().title()\n",
		"tools/stars/__init__.py": "# Grow the branch tools/stars: a Python function stars(name) that puts \"*…\n",
		"tools/stars/node.json":   `{"address":"tools/stars","does":"Grow the branch tools/stars","children":[],"imports":[]}`,
		"tools/shout/__init__.py": "# Grow the branch tools/shout: a Python function shout(line) that puts \"!…\n",
		"tools/shout/node.json":   `{"address":"tools/shout","does":"Grow the branch tools/shout","children":[],"imports":[]}`,
	},
	worker: map[string]string{
		"tools/report.py":         starsReport,
		"tools/stars/__init__.py": "\"\"\"Marks long names with a star.\"\"\"\n\n\ndef stars(name):\n    \"\"\"Return the name with \"* \" in front when it is longer than ten letters.\"\"\"\n    if len(name) > 10:\n        return \"* \" + name\n    return name\n",
		"tools/stars/node.json":   `{"address":"tools/stars","does":"Function stars(name): puts \"* \" before a name longer than ten letters.","children":[],"imports":[]}`,
	},
	join:  []string{`tools/node.json create the card with address "tools", does "Lists the report and the star and shout helpers", and children ["stars", "shout"]. The tools folder has no card yet, so the person connecting the branch needs to create it.`},
	turns: []map[string]string{{"tools/node.json": `{"address":"tools","does":"Lists the report and the star and shout helpers","children":["stars","shout"]}`}},
}

// The branch was in use, and Connect said twice that its parent still needed a call.
func TestAPythonBranchInUseIsConnectedByItsCard(t *testing.T) {
	t.Run("as the worker wrote it", func(t *testing.T) { starsBranch.acceptedAfterConnect(t) })
	t.Run("but not by an import alone", func(t *testing.T) {
		c := starsBranch
		c.worker = with(c.worker, map[string]string{"tools/report.py": strings.Replace(report, "names\n", "names\nfrom tools import stars\n", 1)})
		if _, _, _, last := c.connect(t); last.Kind != Failed || !strings.Contains(last.Text, "still needs a call") {
			t.Error("connected, and nothing uses the branch: ", last)
		}
	})
}
