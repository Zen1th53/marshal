package tui

import "context"

func (w *Workspace) signInHere(ctx context.Context, provider string) (string, error) { return "", nil }
func (w *Workspace) signInEnv(ctx context.Context, provider string) ([]string, error) {
	return nil, nil
}
func (w *Workspace) runInThisTerminal(ctx context.Context, argv, env []string, dir, intro string) (bool, error) {
	return false, nil
}
