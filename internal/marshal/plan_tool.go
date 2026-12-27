package marshal

import (
	"bufio"
	"cmp"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/project"
)

// The tool with which the engine of a conversation asks for the plan of a first tree. Like the
// other tools it runs in a program of its own, which the engine starts. It only writes down the
// wish; Marshal plans when the reply is over, see wishedPlan.

const (
	planServer = "marshal-plan"
	planWord   = "plan-tools"
)

const planAbout = "Shows the user a card with the first folders of this new project as a tree of branches, before anything is written. " +
	"Call it once when the user asks for software to be built here that needs more than one part, and then end your reply with one short sentence: the card comes by itself, and the user starts it or changes it. " +
	"Do not call it for a question, a small script or anything that you can simply do yourself."

const planAnswer = "Marshal plans it as soon as your reply is over, and shows the card with the buttons Start this tree and Change the plan. End your reply now. Write no files for this order before the user has chosen."

// treeCanBePlanned says whether a first tree fits here: the project is no tree and has nothing in
// it but notes and documents. The architecture branch looks again, and more closely, before it
// plans and before it writes.
func (r *root) treeCanBePlanned() (bool, error) {
	if r.mapped == nil {
		return false, nil
	}
	state, err := r.mapped.Tree()
	if err != nil || state.Held || state.Empty {
		return err == nil && state.Empty, err
	}
	return onlyDocuments(r.files()), nil
}

func (r *root) files() fs.FS { return os.DirFS(r.opened.Folder) }

var documents = []string{"", ".md", ".txt", ".rst", ".adoc", ".pdf", ".doc", ".docx", ".odt", ".rtf", ".pages", ".xls", ".xlsx", ".ods", ".csv", ".ppt", ".pptx",
	".png", ".jpg", ".jpeg", ".gif", ".webp", ".heic", ".fig", ".sketch", ".drawio"}

var noDocuments = []string{"makefile", "dockerfile", "gemfile", "rakefile", "procfile", "justfile", "vagrantfile", "jenkinsfile"}

// onlyDocuments stops at the first other file, and gives up on a folder with very many.
func onlyDocuments(folder fs.FS) bool {
	seen := 0
	return fs.WalkDir(folder, ".", func(name string, d fs.DirEntry, err error) error {
		if seen++; err != nil || seen > 2000 {
			return cmp.Or(err, errors.New("too many files"))
		}
		if name != "." && strings.HasPrefix(d.Name(), ".") {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		lower := strings.ToLower(d.Name())
		if !d.IsDir() && (!d.Type().IsRegular() || !slices.Contains(documents, path.Ext(lower)) || slices.Contains(noDocuments, lower)) {
			return errors.New("not a document")
		}
		return nil
	}) == nil
}

// servePlan answers the engine until in ends. One message of the protocol stands in each line.
func servePlan(opened *project.Project, conversation string, in io.Reader, out io.Writer) error {
	type object = map[string]any
	lines := bufio.NewScanner(in)
	lines.Buffer(make([]byte, 64<<10), 4<<20)
	for lines.Scan() {
		var asked struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params struct {
				Version   string `json:"protocolVersion"`
				Name      string `json:"name"`
				Arguments struct {
					Order string `json:"order"`
				} `json:"arguments"`
			} `json:"params"`
		}
		if json.Unmarshal(lines.Bytes(), &asked) != nil || len(asked.ID) == 0 {
			continue // nothing that waits for an answer
		}
		answer := object{"jsonrpc": "2.0", "id": asked.ID}
		switch asked.Method {
		case "initialize":
			version := asked.Params.Version
			if version == "" {
				version = "2025-06-18"
			}
			answer["result"] = object{"protocolVersion": version, "capabilities": object{"tools": object{}}, "serverInfo": object{"name": planServer, "version": "1"}, "instructions": planAbout}
		case "ping":
			answer["result"] = object{}
		case "tools/list":
			answer["result"] = object{"tools": []object{{"name": "plan_tree", "title": "Plan the first tree", "description": planAbout,
				"inputSchema": object{"type": "object", "required": []string{"order"}, "properties": object{
					"order": object{"type": "string", "description": "What is to be built, whole, in the user's own words and language."}}},
				"annotations": object{"readOnlyHint": true}}}}
		case "tools/call":
			text, failed := planAnswer, false
			if err := wishPlan(opened, conversation, asked.Params.Name, asked.Params.Arguments.Order); err != nil {
				text, failed = err.Error(), true
			}
			answer["result"] = object{"content": []object{{"type": "text", "text": text}}, "isError": failed}
		default:
			answer["error"] = object{"code": -32601, "message": "unknown method"}
		}
		data, err := json.Marshal(answer)
		if err == nil {
			_, err = out.Write(append(data, '\n'))
		}
		if err != nil {
			return err
		}
	}
	return lines.Err()
}

func wishPlan(opened *project.Project, conversation, tool, order string) error {
	if tool != "plan_tree" {
		return errors.New("There is no such tool.")
	}
	if strings.TrimSpace(order) == "" {
		return errors.New("Give the whole order of the user as order.")
	}
	data, err := json.Marshal(planWish{Conversation: conversation, Order: order})
	if err == nil {
		err = opened.Put(project.Record{Kind: treeKind, Key: treeWish, Bytes: data, Time: time.Now()})
	}
	if err != nil {
		return errors.New("Marshal could not write this down. Tell the user to press Plan this as a tree.")
	}
	return nil
}
