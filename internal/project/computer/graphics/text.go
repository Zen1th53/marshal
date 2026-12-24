package graphics

import (
	"os"
	"strings"
)

func text(file string) string {
	data, _ := os.ReadFile(file)
	return strings.TrimSpace(string(data))
}
