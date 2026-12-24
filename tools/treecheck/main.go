// Command treecheck refuses a source tree that is no longer a tree.
//
// Usage: go run ./tools/treecheck [module folder]
//
// The rules are in TREE.md. Each problem is printed as file:line: reason.
package main

import (
	"fmt"
	"os"
)

func main() {
	dir := "."
	if len(os.Args) > 1 {
		dir = os.Args[1]
	}
	problems, err := check(dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "treecheck:", err)
		os.Exit(2)
	}
	for _, p := range problems {
		fmt.Println(p)
	}
	if len(problems) > 0 {
		fmt.Fprintf(os.Stderr, "treecheck: %d problem(s)\n", len(problems))
		os.Exit(1)
	}
	fmt.Println("treecheck: ok")
}
