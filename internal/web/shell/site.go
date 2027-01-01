package shell

import (
	"context"
	"embed"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"path"
	"strings"
)

//go:embed *.html *.js *.css *.svg
var own embed.FS

// Site is what the shell serves. The shell knows the frame around the pages and
// who may ask; what is on them comes from here.
type Site struct {
	TrustOnly       bool
	PreviousSession string
	// Files are the page files of the other nodes. All names are flat.
	Files []fs.FS
	// Frame is everything the page draws. sign makes the one-use token of a
	// button that belongs to card.
	Frame func(sign func(card, action string) string) map[string]any
	// Card names what the buttons of the present frame belong to.
	Card func() string
	// Act carries out a pressed button: "say" with a text, or "decide" with the
	// value of a choice on card.
	Act func(action, card, value, text string) Reply
	// Talk answers the conversation's own requests: part "conversation" or
	// "provider", and the request as the page sent it.
	Talk func(ctx context.Context, part string, body []byte) any
	// Attach keeps a file for the next message.
	Attach func(conversation, request, kind, name string, body []byte) any
	// Take adds a saved copy that the page sends as a file.
	Take func(from io.Reader) any
	// Read answers the pages that are read on their own. A nil value means
	// that there is nothing yet; found is false for an unknown path. A Download
	// is given to the browser as it is.
	Read func(path string, query url.Values) (value any, found bool)
	// Do carries out one press in a section: the request as the page sent it.
	Do func(body []byte) any
	// Door lets a page open again after Marshal was started anew.
	Door Door
}

// Reply is the answer to a pressed button.
type Reply struct {
	Status string `json:"status"` // "done" or "refused"
	Text   string `json:"text"`
}

// Download is a file for the browser. The shell closes it.
type Download struct {
	Name string
	io.ReadCloser
}

type file struct {
	kind string
	data []byte
}

var kinds = map[string]string{
	".html": "text/html; charset=utf-8",
	".js":   "text/javascript; charset=utf-8",
	".css":  "text/css; charset=utf-8",
	".svg":  "image/svg+xml",
}

// pageFiles gathers the files of every node under their addresses.
func pageFiles(from []fs.FS) (map[string]file, error) {
	all := map[string]file{}
	for _, dir := range from {
		names, err := fs.ReadDir(dir, ".")
		if err != nil {
			return nil, err
		}
		for _, entry := range names {
			name := entry.Name()
			kind, page := kinds[path.Ext(name)]
			if !page {
				continue
			}
			data, err := fs.ReadFile(dir, name)
			if err != nil {
				return nil, err
			}
			at := "/" + strings.TrimSuffix(name, "index.html")
			if _, twice := all[at]; twice {
				return nil, fmt.Errorf("two page files are named %s", name)
			}
			all[at] = file{kind: kind, data: data}
		}
	}
	return all, nil
}
