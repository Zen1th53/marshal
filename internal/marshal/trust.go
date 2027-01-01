package marshal

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/Zen1th53/marshal/internal/settings"
)

var errDeclined = errors.New("The folder was not opened.")

// Only the project lock and the browser record are needed for this page.
// The same browser can follow the restart in either direction.
func askTrust(port int, stdout io.Writer) func(context.Context, *root, bool) (bool, error) {
	return func(ctx context.Context, r *root, again bool) (bool, error) {
		answers := make(chan bool, 1)
		w, err := r.web.AskTrust(port, r.opened.Folder, r.previous, browsersOf(r.opened), answers)
		if err != nil {
			return false, err
		}
		defer w.Close()
		link, err := w.Link()
		if err != nil {
			return false, err
		}
		r.askedTrust = true
		_ = tellLink(stdout, link)
		if !again && os.Getenv("MARSHAL_WEB_OPEN") != "0" {
			r.settings.Connect(settings.Needs{User: r.needsOfSettings().User})
			if now, _ := r.settings.Values(); now.OpenWeb {
				if other, err := w.Link(); err == nil {
					_ = openBrowser(other)
				}
			}
		}
		select {
		case <-ctx.Done():
			return false, nil
		case yes := <-answers:
			if !yes && !again {
				w.Closing()
			} else {
				r.previous = w.Restarting()
			}
			r.answerFirst(ctx)
			return yes, nil
		}
	}
}

func tellLink(stdout io.Writer, link string) error {
	_, err := fmt.Fprintf(stdout, "Marshal is open at %s\nThis link opens one page, within five minutes.\nClosing Marshal stops the work that is running.\n", link)
	return err
}
