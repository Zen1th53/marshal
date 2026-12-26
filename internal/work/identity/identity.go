package identity

import (
	"context"
	"errors"
	"strings"
)

// Git runs git in a folder: what it printed, what it complained about, and its
// exit code, or -1 when it did not run.
type Git func(ctx context.Context, dir string, args ...string) (out, says string, code int)

// Read is what git knows of the user; what it does not know is empty.
func Read(ctx context.Context, git Git, folder string) (name, email string) {
	one := func(key string) string {
		out, _, _ := git(ctx, folder, "config", "--get", key)
		return strings.TrimSpace(out)
	}
	return one("user.name"), one("user.email")
}

// Validate checks both fields before any change to the project.
func Validate(name, email string) error {
	name, email = strings.TrimSpace(name), strings.TrimSpace(email)
	at := strings.IndexByte(email, '@')
	if name == "" || at < 1 || at == len(email)-1 || strings.ContainsAny(name+email, "<>\n\r") || strings.ContainsAny(email, " \t") {
		return errors.New("Git needs a name and an email address, such as name@example.org.")
	}
	return nil
}

// Write keeps a name and an email for this repository only.
func Write(ctx context.Context, git Git, folder, name, email string) error {
	if err := Validate(name, email); err != nil {
		return err
	}
	name, email = strings.TrimSpace(name), strings.TrimSpace(email)
	for _, pair := range [][2]string{{"user.name", name}, {"user.email", email}} {
		if _, _, code := git(ctx, folder, "config", "--local", pair[0], pair[1]); code != 0 {
			return errors.New("Git could not keep the name for this project.")
		}
	}
	return nil
}
