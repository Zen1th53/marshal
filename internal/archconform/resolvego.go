package archconform

import (
	"go/ast"
	"go/token"
)

// goConstraint is the build constraint a Go file carries, "" when it is
// built everywhere.
func goConstraint(file, text string) string { return "" }

// goUsedNames are the exported names a file uses from each import.
func goUsedNames(file, text string, imports []*ast.ImportSpec, fset *token.FileSet) map[string][]string {
	return nil
}
