package app

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Zen1th53/marshal/internal/statepath"
)

// SaveMarshalIntake persists a validated language preference for future launches.
// Preferences grant no permission or planning authority.
func (r *Runtime) SaveMarshalIntake(language string) error {
	if strings.TrimSpace(language) == "" || len(language) > 100 || !utf8.ValidString(language) || strings.ContainsFunc(language, unicode.IsControl) {
		return errors.New("invalid intake language")
	}
	data, err := json.Marshal(struct {
		Language string `json:"language"`
	}{language})
	if err != nil {
		return err
	}
	dir := statepath.Path(r.ProjectRoot())
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".intake-")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, err = file.Write(data)
	if err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(file.Name(), filepath.Join(dir, "marshal-intake.json"))
	}
	return err
}
