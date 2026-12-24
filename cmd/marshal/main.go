// Command marshal starts the root of the tree.
package main

import (
	"os"

	"github.com/Zen1th53/marshal/internal/marshal"
)

func main() {
	os.Exit(marshal.Run(os.Args[1:], os.Stdout, os.Stderr))
}
