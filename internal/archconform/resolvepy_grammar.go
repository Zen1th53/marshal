package archconform

import (
	"strings"
	"sync"

	"github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/grammars/python"
	"github.com/tamnd/gopapy/v2/parser2"
)

var pyGrammarParsers = sync.Pool{New: func() any { return gotreesitter.NewParser(python.Language()) }}

func pyGrammarProblem(src string, tokens []pyToken) string {
	// The Tree-sitter external scanner expects LF as the line terminator.
	if strings.IndexByte(src, '\r') >= 0 {
		src = strings.ReplaceAll(strings.ReplaceAll(src, "\r\n", "\n"), "\r", "\n")
	}
	parser := pyGrammarParsers.Get().(*gotreesitter.Parser)
	defer pyGrammarParsers.Put(parser)
	tree, err := parser.Parse([]byte(src))
	if err != nil {
		return "the Python grammar could not be read"
	}
	defer tree.Release()
	if !tree.ParseStoppedEarly() && !tree.RootNode().HasErrorOrMissing() {
		return ""
	}
	// Tree-sitter's type-parameter rule predates PEP 696. Check the whole
	// module with a grammar that recognizes defaults before returning sites.
	if pyTypeDefaults(src, tokens) {
		if _, err := parser2.ParseFile("", src); err == nil {
			return ""
		}
	}
	return "the Python grammar did not parse"
}

func pyTypeDefaults(src string, tokens []pyToken) bool {
	for i := 2; i < len(tokens); i++ {
		if tokens[i].kind != '[' || tokens[i-1].kind != pyWord || tokens[i-2].kind != pyWord {
			continue
		}
		switch tokens[i-2].text(src) {
		case "class", "def", "type":
		default:
			continue
		}
		// The '=' can only introduce a default at the declaration's own
		// bracket depth. Nested expressions can be skipped by their pairs.
		for j := i + 1; j < tokens[i].match; j++ {
			if tokens[j].kind == '=' {
				return true
			}
			if tokens[j].match != 0 {
				j = tokens[j].match
			}
		}
		i = tokens[i].match
	}
	return false
}
