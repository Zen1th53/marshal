//go:build governed

package app

import "context"

func (*MarshalCLI) finalRenderer(context.Context) (finalRender, error) {
	return func(s string) (string, error) { return s, nil }, nil
}
