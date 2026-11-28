//go:build !governed

package tui

import (
	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/store"
)

func explainProjectContractSubmission(sub store.ProjectContractSubmission, err error) error {
	return app.ExplainProjectContractSubmission(sub, err)
}
