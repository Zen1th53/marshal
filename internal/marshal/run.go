package marshal

import (
	"fmt"
	"io"
)

// Run carries out one command line and returns the exit code.
func Run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || len(args) > 2 || args[0] != "tree" {
		fmt.Fprintln(stderr, "usage: marshal tree [address]")
		return 2
	}
	nodes, err := loadTree(heads())
	if err != nil {
		fmt.Fprintln(stderr, "marshal tree:", err)
		return 1
	}
	if len(args) == 1 {
		printTree(stdout, nodes)
		return 0
	}
	if !printNode(stdout, nodes, args[1]) {
		fmt.Fprintf(stderr, "marshal tree: no node has the address %q\n", args[1])
		return 1
	}
	return 0
}
