package background

import "github.com/Zen1th53/marshal/internal/project/background/start"

// Begun is a program that was started.
type Begun = start.Started

// Begin starts a program that goes on when the terminal closes. What it prints
// goes into the file log.
func Begin(program string, args []string, folder, log string) (*Begun, error) {
	return start.Start(start.Order{Program: program, Args: args, Folder: folder, Log: log})
}
