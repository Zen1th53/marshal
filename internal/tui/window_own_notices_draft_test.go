//go:build !governed

package tui

import (
	"github.com/Zen1th53/marshal/internal/app"
)

func init() {
	ownNotices["the drafted architecture"] = func(w *Workspace) {
		if !w.askMarshalToNameParts(app.StructureDraft{Digest: "sha256:0123456789abcdef", Parts: 1}) {
			panic("the request did not reach the inbox")
		}
	}
}
