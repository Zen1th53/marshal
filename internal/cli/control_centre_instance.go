package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/Zen1th53/marshal/internal/centreproc"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/google/uuid"
)

const centreInstanceEnv = "MARSHAL_TUI_INSTANCE"

func newCentreInstance(root string) (string, error) {
	instance, err := uuid.NewRandom()
	if err != nil {
		return "", err
	}
	id := instance.String()
	path := statepath.Path(root, "runtime", "control-centre-instance")
	temp, err := os.CreateTemp(filepath.Dir(path), ".control-centre-instance-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(temp.Name())
	_, err = fmt.Fprintln(temp, id)
	if err := errors.Join(err, temp.Close()); err != nil {
		return "", err
	}
	return id, os.Rename(temp.Name(), path)
}

func reapCentreInstance(ctx context.Context, root string, report io.Writer) error {
	return centreproc.Reap(ctx, root, report)
}
